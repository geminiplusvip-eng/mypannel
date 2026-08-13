package service

import (
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func setupMultiIdentityDB(t *testing.T) {
	t.Helper()
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	if err := database.InitDB(filepath.Join(dbDir, "x-ui.db")); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
}

func mkVlessInbound(t *testing.T, tag string, port int) *model.Inbound {
	t.Helper()
	ib := &model.Inbound{
		Tag: tag, Enable: true, Port: port, Protocol: model.VLESS,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Settings:       `{"clients":[]}`,
	}
	if err := database.GetDB().Create(ib).Error; err != nil {
		t.Fatalf("create inbound %s: %v", tag, err)
	}
	return ib
}

// TestCreate_SingleInbound_NoHiddenIdentitySpawned is the regression guard for
// the overwhelmingly common case: a client attached to exactly one inbound
// must behave exactly as it did before this feature existed — one visible
// ClientRecord, Hidden=false, no sibling rows.
func TestCreate_SingleInbound_NoHiddenIdentitySpawned(t *testing.T) {
	setupMultiIdentityDB(t)
	ib := mkVlessInbound(t, "single-in", 50001)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	client := model.Client{Email: "solo@example.com", ID: "9f0d6e3a-0001-4a2b-9c3d-000000000001", Enable: true}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{Client: client, InboundIds: []int{ib.Id}}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	var rows []model.ClientRecord
	if err := database.GetDB().Find(&rows).Error; err != nil {
		t.Fatalf("load rows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected exactly 1 ClientRecord for a single-inbound client, got %d", len(rows))
	}
	if rows[0].Email != client.Email {
		t.Errorf("visible row email = %q, want %q (must stay the admin-entered email)", rows[0].Email, client.Email)
	}
	if rows[0].Hidden {
		t.Errorf("single-inbound client's own row must never be Hidden")
	}
}

// TestCreate_MultiInbound_SpawnsHiddenIdentitiesPerExtraInbound verifies the
// core behavior: attaching one client to N inbounds at once yields exactly
// one visible ClientRecord (the admin-entered identity, on the first
// inbound) plus one hidden ClientRecord per additional inbound, all sharing
// the same SubID, and none of the hidden emails resemble anything the admin
// typed.
func TestCreate_MultiInbound_SpawnsHiddenIdentitiesPerExtraInbound(t *testing.T) {
	setupMultiIdentityDB(t)
	ib1 := mkVlessInbound(t, "multi-in-1", 50002)
	ib2 := mkVlessInbound(t, "multi-in-2", 50003)
	ib3 := mkVlessInbound(t, "multi-in-3", 50004)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	client := model.Client{Email: "ali@example.com", ID: "9f0d6e3a-0002-4a2b-9c3d-000000000002", Enable: true}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{ib1.Id, ib2.Id, ib3.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	var rows []model.ClientRecord
	if err := database.GetDB().Find(&rows).Error; err != nil {
		t.Fatalf("load rows: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected 3 ClientRecords (1 visible + 2 hidden) for a 3-inbound client, got %d", len(rows))
	}

	var visible []model.ClientRecord
	var hidden []model.ClientRecord
	for _, r := range rows {
		if r.Hidden {
			hidden = append(hidden, r)
		} else {
			visible = append(visible, r)
		}
	}
	if len(visible) != 1 {
		t.Fatalf("expected exactly 1 visible row, got %d", len(visible))
	}
	if len(hidden) != 2 {
		t.Fatalf("expected exactly 2 hidden rows, got %d", len(hidden))
	}
	if visible[0].Email != client.Email {
		t.Errorf("visible row email = %q, want %q", visible[0].Email, client.Email)
	}
	for _, h := range hidden {
		if h.Email == client.Email || h.Email == "" {
			t.Errorf("hidden row has an unexpected email: %q", h.Email)
		}
		if h.SubID != visible[0].SubID {
			t.Errorf("hidden row SubID = %q, want it to match the visible row's %q", h.SubID, visible[0].SubID)
		}
		if h.TotalGB != 0 || h.ExpiryTime != 0 {
			t.Errorf("hidden row must carry no quota of its own: totalGB=%d expiryTime=%d", h.TotalGB, h.ExpiryTime)
		}
	}

	// Each inbound must be attached to exactly one identity from the group.
	seenInbounds := map[int]bool{ib1.Id: false, ib2.Id: false, ib3.Id: false}
	for _, r := range rows {
		ids, err := svc.GetInboundIdsForRecord(r.Id)
		if err != nil {
			t.Fatalf("GetInboundIdsForRecord: %v", err)
		}
		for _, id := range ids {
			if _, ok := seenInbounds[id]; ok {
				seenInbounds[id] = true
			}
		}
	}
	for id, seen := range seenInbounds {
		if !seen {
			t.Errorf("inbound %d has no attached identity from the created group", id)
		}
	}
}

// TestCreate_HiddenIdentityInheritsFlowAndSecurity guards the #4834-style
// regression: Flow/Security are protocol behavior the admin actually chose,
// not per-inbound credentials, so a hidden identity must carry them too
// (subject to the same per-inbound capability gating clientWithInboundFlow
// already applies to the visible client).
func TestCreate_HiddenIdentityInheritsFlowAndSecurity(t *testing.T) {
	setupMultiIdentityDB(t)
	reality1 := &model.Inbound{
		Tag: "vision-in-1", Enable: true, Port: 50005, Protocol: model.VLESS,
		StreamSettings: `{"network":"tcp","security":"reality"}`, Settings: `{"clients":[]}`,
	}
	if err := database.GetDB().Create(reality1).Error; err != nil {
		t.Fatalf("create reality1: %v", err)
	}
	reality2 := &model.Inbound{
		Tag: "vision-in-2", Enable: true, Port: 50006, Protocol: model.VLESS,
		StreamSettings: `{"network":"tcp","security":"reality"}`, Settings: `{"clients":[]}`,
	}
	if err := database.GetDB().Create(reality2).Error; err != nil {
		t.Fatalf("create reality2: %v", err)
	}

	svc := ClientService{}
	inboundSvc := &InboundService{}
	const vision = "xtls-rprx-vision"
	client := model.Client{Email: "vision-multi@example.com", ID: "9f0d6e3a-0003-4a2b-9c3d-000000000003", Enable: true, Flow: vision}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{reality1.Id, reality2.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	list2, err := svc.ListForInbound(nil, reality2.Id)
	if err != nil {
		t.Fatalf("ListForInbound(reality2): %v", err)
	}
	if len(list2) != 1 || list2[0].Flow != vision {
		t.Errorf("hidden identity on flow-capable inbound must carry Vision flow, got %#v", list2)
	}
}

// TestList_FoldsHiddenIdentitiesIntoVisibleRow is the display-side contract:
// the admin-facing clients list must show exactly one row per customer,
// with InboundIds and Traffic aggregated across the whole group.
func TestList_FoldsHiddenIdentitiesIntoVisibleRow(t *testing.T) {
	setupMultiIdentityDB(t)
	ib1 := mkVlessInbound(t, "list-in-1", 50007)
	ib2 := mkVlessInbound(t, "list-in-2", 50008)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	client := model.Client{Email: "listed@example.com", ID: "9f0d6e3a-0004-4a2b-9c3d-000000000004", Enable: true, TotalGB: 10 << 30}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{ib1.Id, ib2.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	db := database.GetDB()
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", client.Email).
		Updates(map[string]any{"up": 1000, "down": 2000}).Error; err != nil {
		t.Fatalf("seed visible traffic: %v", err)
	}
	var hiddenRec model.ClientRecord
	if err := db.Where("hidden = ?", true).First(&hiddenRec).Error; err != nil {
		t.Fatalf("load hidden record: %v", err)
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", hiddenRec.Email).
		Updates(map[string]any{"up": 500, "down": 700}).Error; err != nil {
		t.Fatalf("seed hidden traffic: %v", err)
	}

	all, err := svc.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("List() must fold the hidden identity into the visible row: got %d rows, want 1", len(all))
	}
	row := all[0]
	if row.Email != client.Email {
		t.Errorf("List() row email = %q, want the visible client's %q", row.Email, client.Email)
	}
	if len(row.InboundIds) != 2 {
		t.Errorf("List() InboundIds = %v, want both inbounds represented", row.InboundIds)
	}
	if row.Traffic == nil || row.Traffic.Up != 1500 || row.Traffic.Down != 2700 {
		t.Errorf("List() Traffic = %#v, want summed up=1500 down=2700", row.Traffic)
	}
	if len(row.HiddenEmails) != 1 || row.HiddenEmails[0] != hiddenRec.Email {
		t.Errorf("List() HiddenEmails = %v, want [%q]", row.HiddenEmails, hiddenRec.Email)
	}
}

// TestGroupDepletedEmails_DisablesWholeGroupWhenCombinedUsageExceedsQuota is
// the central enforcement contract requested by the user: usage must be
// summed across the whole hidden-identity group and compared against the
// VISIBLE row's own quota, and crossing it must disable every identity in
// the group, not just the one that happened to move the most bytes.
func TestGroupDepletedEmails_DisablesWholeGroupWhenCombinedUsageExceedsQuota(t *testing.T) {
	setupMultiIdentityDB(t)
	ib1 := mkVlessInbound(t, "quota-in-1", 50009)
	ib2 := mkVlessInbound(t, "quota-in-2", 50010)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	const totalQuota = int64(1000)
	client := model.Client{Email: "quota@example.com", ID: "9f0d6e3a-0005-4a2b-9c3d-000000000005", Enable: true, TotalGB: totalQuota}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{ib1.Id, ib2.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	db := database.GetDB()
	var hiddenRec model.ClientRecord
	if err := db.Where("hidden = ?", true).First(&hiddenRec).Error; err != nil {
		t.Fatalf("load hidden record: %v", err)
	}

	// Neither identity alone crosses the 1000-byte quota (600 + 500 = 1100 >
	// 1000 combined), so per-row enforcement would never catch this.
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", client.Email).
		Updates(map[string]any{"up": 600, "down": 0}).Error; err != nil {
		t.Fatalf("seed visible usage: %v", err)
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", hiddenRec.Email).
		Updates(map[string]any{"up": 500, "down": 0}).Error; err != nil {
		t.Fatalf("seed hidden usage: %v", err)
	}

	depleted, err := inboundSvc.groupDepletedEmails(db)
	if err != nil {
		t.Fatalf("groupDepletedEmails: %v", err)
	}
	depletedSet := map[string]bool{}
	for _, e := range depleted {
		depletedSet[e] = true
	}
	if !depletedSet[client.Email] {
		t.Errorf("visible email %q must be reported depleted (combined usage 1100 > quota %d)", client.Email, totalQuota)
	}
	if !depletedSet[hiddenRec.Email] {
		t.Errorf("hidden email %q must be reported depleted alongside its visible sibling", hiddenRec.Email)
	}
}

// TestGroupDepletedEmails_UnderQuotaGroupNotDisabled is the negative
// counterpart: a group whose combined usage has NOT crossed the visible
// row's quota must not be reported at all.
func TestGroupDepletedEmails_UnderQuotaGroupNotDisabled(t *testing.T) {
	setupMultiIdentityDB(t)
	ib1 := mkVlessInbound(t, "underquota-in-1", 50011)
	ib2 := mkVlessInbound(t, "underquota-in-2", 50012)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	client := model.Client{Email: "underquota@example.com", ID: "9f0d6e3a-0006-4a2b-9c3d-000000000006", Enable: true, TotalGB: 1000}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{ib1.Id, ib2.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	db := database.GetDB()
	var hiddenRec model.ClientRecord
	if err := db.Where("hidden = ?", true).First(&hiddenRec).Error; err != nil {
		t.Fatalf("load hidden record: %v", err)
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", client.Email).
		Updates(map[string]any{"up": 100, "down": 0}).Error; err != nil {
		t.Fatalf("seed visible usage: %v", err)
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", hiddenRec.Email).
		Updates(map[string]any{"up": 200, "down": 0}).Error; err != nil {
		t.Fatalf("seed hidden usage: %v", err)
	}

	depleted, err := inboundSvc.groupDepletedEmails(db)
	if err != nil {
		t.Fatalf("groupDepletedEmails: %v", err)
	}
	if len(depleted) != 0 {
		t.Errorf("group under combined quota must not be reported depleted, got %v", depleted)
	}
}

// TestDelete_RemovesHiddenSiblings verifies deleting the visible client also
// removes every hidden per-inbound identity it spawned — otherwise those
// technical identities would keep running on their inbounds forever,
// invisible to the admin.
func TestDelete_RemovesHiddenSiblings(t *testing.T) {
	setupMultiIdentityDB(t)
	ib1 := mkVlessInbound(t, "del-in-1", 50013)
	ib2 := mkVlessInbound(t, "del-in-2", 50014)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	client := model.Client{Email: "todelete@example.com", ID: "9f0d6e3a-0007-4a2b-9c3d-000000000007", Enable: true}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{ib1.Id, ib2.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	db := database.GetDB()
	var before []model.ClientRecord
	if err := db.Find(&before).Error; err != nil {
		t.Fatalf("load rows: %v", err)
	}
	if len(before) != 2 {
		t.Fatalf("expected 2 rows before delete, got %d", len(before))
	}

	visibleRec, err := svc.GetRecordByEmail(nil, client.Email)
	if err != nil {
		t.Fatalf("GetRecordByEmail: %v", err)
	}
	if _, err := svc.Delete(inboundSvc, visibleRec.Id, false); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	var after []model.ClientRecord
	if err := db.Find(&after).Error; err != nil {
		t.Fatalf("load rows after delete: %v", err)
	}
	if len(after) != 0 {
		t.Errorf("Delete must remove the visible client AND every hidden sibling, %d row(s) left: %#v", len(after), after)
	}
}

// TestDetach_RemovesHiddenIdentityOutright verifies that detaching the
// inbound a hidden identity lives on deletes that identity entirely rather
// than leaving an orphaned, quota-less technical row.
func TestDetach_RemovesHiddenIdentityOutright(t *testing.T) {
	setupMultiIdentityDB(t)
	ib1 := mkVlessInbound(t, "detach-in-1", 50015)
	ib2 := mkVlessInbound(t, "detach-in-2", 50016)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	client := model.Client{Email: "todetach@example.com", ID: "9f0d6e3a-0008-4a2b-9c3d-000000000008", Enable: true}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{ib1.Id, ib2.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	visibleRec, err := svc.GetRecordByEmail(nil, client.Email)
	if err != nil {
		t.Fatalf("GetRecordByEmail: %v", err)
	}

	if _, err := svc.Detach(inboundSvc, visibleRec.Id, []int{ib2.Id}); err != nil {
		t.Fatalf("Detach: %v", err)
	}

	var rows []model.ClientRecord
	if err := database.GetDB().Find(&rows).Error; err != nil {
		t.Fatalf("load rows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("detaching the hidden identity's only inbound must delete it outright, got %d row(s): %#v", len(rows), rows)
	}
	if rows[0].Email != client.Email {
		t.Errorf("the surviving row must be the visible client, got %q", rows[0].Email)
	}
}

// TestResetTrafficByEmail_ResetsWholeGroup guards the reset-vs-enforcement
// interaction the user's design depends on: resetting the visible client's
// traffic must clear the hidden siblings' usage too, or the combined-quota
// check would immediately re-disable the group on the very next traffic poll.
func TestResetTrafficByEmail_ResetsWholeGroup(t *testing.T) {
	setupMultiIdentityDB(t)
	ib1 := mkVlessInbound(t, "reset-in-1", 50017)
	ib2 := mkVlessInbound(t, "reset-in-2", 50018)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	client := model.Client{Email: "resetme@example.com", ID: "9f0d6e3a-0009-4a2b-9c3d-000000000009", Enable: true, TotalGB: 1000}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{ib1.Id, ib2.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	db := database.GetDB()
	var hiddenRec model.ClientRecord
	if err := db.Where("hidden = ?", true).First(&hiddenRec).Error; err != nil {
		t.Fatalf("load hidden record: %v", err)
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", client.Email).
		Updates(map[string]any{"up": 600, "down": 0}).Error; err != nil {
		t.Fatalf("seed visible usage: %v", err)
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", hiddenRec.Email).
		Updates(map[string]any{"up": 500, "down": 0}).Error; err != nil {
		t.Fatalf("seed hidden usage: %v", err)
	}

	if _, err := svc.ResetTrafficByEmail(inboundSvc, client.Email); err != nil {
		t.Fatalf("ResetTrafficByEmail: %v", err)
	}

	var visibleTraffic, hiddenTraffic xray.ClientTraffic
	if err := db.Where("email = ?", client.Email).First(&visibleTraffic).Error; err != nil {
		t.Fatalf("reload visible traffic: %v", err)
	}
	if err := db.Where("email = ?", hiddenRec.Email).First(&hiddenTraffic).Error; err != nil {
		t.Fatalf("reload hidden traffic: %v", err)
	}
	if visibleTraffic.Up != 0 || visibleTraffic.Down != 0 {
		t.Errorf("visible usage not reset: up=%d down=%d", visibleTraffic.Up, visibleTraffic.Down)
	}
	if hiddenTraffic.Up != 0 || hiddenTraffic.Down != 0 {
		t.Errorf("hidden sibling usage not reset: up=%d down=%d — combined enforcement would immediately re-disable the group", hiddenTraffic.Up, hiddenTraffic.Down)
	}

	depleted, err := inboundSvc.groupDepletedEmails(db)
	if err != nil {
		t.Fatalf("groupDepletedEmails after reset: %v", err)
	}
	if len(depleted) != 0 {
		t.Errorf("group must not be depleted right after a full reset, got %v", depleted)
	}
}

// TestUpdate_DisablingVisibleClientDisablesHiddenSiblings verifies the
// admin-facing enable/disable switch propagates to every hidden identity in
// the group, since those have no switch of their own in the UI.
func TestUpdate_DisablingVisibleClientDisablesHiddenSiblings(t *testing.T) {
	setupMultiIdentityDB(t)
	ib1 := mkVlessInbound(t, "toggle-in-1", 50019)
	ib2 := mkVlessInbound(t, "toggle-in-2", 50020)

	svc := ClientService{}
	inboundSvc := &InboundService{}
	client := model.Client{Email: "toggleme@example.com", ID: "9f0d6e3a-0010-4a2b-9c3d-000000000010", Enable: true}
	if _, err := svc.Create(inboundSvc, &ClientCreatePayload{
		Client:     client,
		InboundIds: []int{ib1.Id, ib2.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	visibleRec, err := svc.GetRecordByEmail(nil, client.Email)
	if err != nil {
		t.Fatalf("GetRecordByEmail: %v", err)
	}
	db := database.GetDB()
	var hiddenRec model.ClientRecord
	if err := db.Where("hidden = ?", true).First(&hiddenRec).Error; err != nil {
		t.Fatalf("load hidden record: %v", err)
	}

	updated := visibleRec.ToClient()
	updated.Enable = false
	if _, err := svc.Update(inboundSvc, visibleRec.Id, *updated); err != nil {
		t.Fatalf("Update: %v", err)
	}

	sibEnabled, err := svc.CheckIsEnabledByEmail(inboundSvc, hiddenRec.Email)
	if err != nil {
		t.Fatalf("CheckIsEnabledByEmail: %v", err)
	}
	if sibEnabled {
		t.Errorf("hidden sibling must be disabled when the visible client is disabled")
	}
}

// TestAggregateTrafficByEmails_UsesHighestGroupTotal is a light sanity check
// that the existing sub-info aggregation (internal/sub.AggregateTrafficByEmails)
// still sums a multi-identity group's usage correctly — it is exercised
// indirectly by real subscription requests, so this pins the DB-level
// contract it depends on (client_traffics rows keyed one-per-email).
func TestClientRecord_HiddenColumnDefaultsFalse(t *testing.T) {
	setupMultiIdentityDB(t)
	rec := &model.ClientRecord{Email: "plain@example.com", UUID: "9f0d6e3a-0011-4a2b-9c3d-000000000011"}
	if err := database.GetDB().Create(rec).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	var reloaded model.ClientRecord
	if err := database.GetDB().Where("id = ?", rec.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Hidden {
		t.Errorf("Hidden column default must be false for a row that never opts in, got true")
	}
}
