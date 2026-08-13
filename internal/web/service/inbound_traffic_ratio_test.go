package service

import (
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func setupTrafficRatioDB(t *testing.T) {
	t.Helper()
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	if err := database.InitDB(filepath.Join(dbDir, "x-ui.db")); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
}

// TestScaleTrafficDelta covers the pure multiplier math in isolation: the
// default ratio must be a no-op, zero deltas must stay zero regardless of
// ratio, and fractional ratios must round rather than truncate so small
// per-tick deltas don't systematically undercount.
func TestScaleTrafficDelta(t *testing.T) {
	cases := []struct {
		name  string
		delta int64
		ratio float64
		want  int64
	}{
		{"ratio one is identity", 12345, 1, 12345},
		{"zero delta stays zero at any ratio", 0, 5, 0},
		{"double", 1000, 2, 2000},
		{"half rounds up", 5, 0.5, 3},
		{"half rounds down", 3, 0.5, 2},
		{"fractional ratio rounds nearest", 7, 1.5, 11},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := scaleTrafficDelta(c.delta, c.ratio)
			if got != c.want {
				t.Errorf("scaleTrafficDelta(%d, %v) = %d, want %d", c.delta, c.ratio, got, c.want)
			}
		})
	}
}

// TestNormalizeInboundTrafficRatio guards the exact failure mode the roadmap
// called out as most dangerous: a zero or negative ratio must never persist,
// since it would zero out or invert every client's recorded usage on that
// inbound.
func TestNormalizeInboundTrafficRatio(t *testing.T) {
	cases := []struct {
		name  string
		input float64
		want  float64
	}{
		{"default one unchanged", 1, 1},
		{"positive unchanged", 2.5, 2.5},
		{"zero becomes one", 0, 1},
		{"negative becomes one", -3, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := normalizeInboundTrafficRatio(c.input)
			if got != c.want {
				t.Errorf("normalizeInboundTrafficRatio(%v) = %v, want %v", c.input, got, c.want)
			}
		})
	}
}

// TestAddInboundTraffic_AppliesRatioToDeltaOnly is the central regression test
// for the whole feature: it reproduces the exact scenario from the roadmap's
// manual test plan. An inbound with ratio 1 accrues traffic normally; raising
// the ratio to 2 must NOT touch the already-persisted total, and the next
// delta must be counted at the new ratio.
func TestAddInboundTraffic_AppliesRatioToDeltaOnly(t *testing.T) {
	setupTrafficRatioDB(t)
	db := database.GetDB()

	inbound := &model.Inbound{UserId: 1, Tag: "ratio-in", Enable: true, Port: 41001, Protocol: model.VLESS, TrafficRatio: 1}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	svc := InboundService{}

	// Step 1: 200MB at ratio 1 -> recorded as-is.
	if err := svc.addInboundTraffic(db, []*xray.Traffic{
		{IsInbound: true, Tag: "ratio-in", Up: 100 << 20, Down: 100 << 20},
	}); err != nil {
		t.Fatalf("addInboundTraffic (ratio 1): %v", err)
	}
	var reloaded model.Inbound
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	wantAfterStep1 := int64(200 << 20)
	if got := reloaded.Up + reloaded.Down; got != wantAfterStep1 {
		t.Fatalf("after ratio=1 traffic: up+down = %d, want %d", got, wantAfterStep1)
	}

	// Step 2: admin raises the ratio from the panel. This must NOT touch the
	// already-persisted up/down — only future deltas are affected.
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("traffic_ratio", 2).Error; err != nil {
		t.Fatalf("bump ratio: %v", err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload after ratio bump: %v", err)
	}
	if got := reloaded.Up + reloaded.Down; got != wantAfterStep1 {
		t.Fatalf("changing ratio alone must not touch persisted usage: up+down = %d, want unchanged %d", got, wantAfterStep1)
	}

	// Step 3: 100MB more real usage, now at ratio 2 -> must add 200MB, landing
	// on 400MB total (200 previous + 200 newly-scaled), matching the roadmap's
	// documented expectation exactly.
	if err := svc.addInboundTraffic(db, []*xray.Traffic{
		{IsInbound: true, Tag: "ratio-in", Up: 50 << 20, Down: 50 << 20},
	}); err != nil {
		t.Fatalf("addInboundTraffic (ratio 2): %v", err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload after second tick: %v", err)
	}
	wantFinal := int64(400 << 20)
	if got := reloaded.Up + reloaded.Down; got != wantFinal {
		t.Fatalf("after ratio=2 traffic: up+down = %d, want %d", got, wantFinal)
	}
}

// TestAddInboundTraffic_DefaultRatioIsNoOp verifies that an inbound created
// before this feature existed (or one an admin never touched) behaves
// identically to the pre-feature code path: SQLite/GORM's column default of 1
// must apply, and traffic must accrue byte-for-byte.
func TestAddInboundTraffic_DefaultRatioIsNoOp(t *testing.T) {
	setupTrafficRatioDB(t)
	db := database.GetDB()

	// Deliberately omit TrafficRatio to simulate a row written by the DB
	// column default (GORM only applies gorm:"default:" on INSERT when the Go
	// zero value is used, mirroring a pre-migration row backfilled to 1).
	inbound := &model.Inbound{UserId: 1, Tag: "default-ratio-in", Enable: true, Port: 41002, Protocol: model.VLESS}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	var reloaded model.Inbound
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.TrafficRatio != 1 {
		t.Fatalf("column default did not apply: TrafficRatio = %v, want 1", reloaded.TrafficRatio)
	}

	svc := InboundService{}
	if err := svc.addInboundTraffic(db, []*xray.Traffic{
		{IsInbound: true, Tag: "default-ratio-in", Up: 12345, Down: 6789},
	}); err != nil {
		t.Fatalf("addInboundTraffic: %v", err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload after traffic: %v", err)
	}
	if reloaded.Up != 12345 || reloaded.Down != 6789 {
		t.Errorf("default-ratio inbound scaled traffic unexpectedly: up=%d down=%d, want 12345/6789", reloaded.Up, reloaded.Down)
	}
}

// TestAddInboundTraffic_ZeroOrNegativeRatioTreatedAsOne guards against a
// corrupt/manually-edited row (traffic_ratio <= 0) silently erasing or
// inverting usage instead of falling back to the safe default.
func TestAddInboundTraffic_ZeroOrNegativeRatioTreatedAsOne(t *testing.T) {
	setupTrafficRatioDB(t)
	db := database.GetDB()

	inbound := &model.Inbound{UserId: 1, Tag: "bad-ratio-in", Enable: true, Port: 41003, Protocol: model.VLESS, TrafficRatio: 1}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	// Simulate a corrupted/imported row bypassing normalizeInboundTrafficRatio.
	if err := db.Exec("UPDATE inbounds SET traffic_ratio = -5 WHERE id = ?", inbound.Id).Error; err != nil {
		t.Fatalf("force negative ratio: %v", err)
	}

	svc := InboundService{}
	if err := svc.addInboundTraffic(db, []*xray.Traffic{
		{IsInbound: true, Tag: "bad-ratio-in", Up: 1000, Down: 2000},
	}); err != nil {
		t.Fatalf("addInboundTraffic: %v", err)
	}

	var reloaded model.Inbound
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Up != 1000 || reloaded.Down != 2000 {
		t.Errorf("negative ratio was not clamped to 1: up=%d down=%d, want 1000/2000", reloaded.Up, reloaded.Down)
	}
}

// TestAddInboundTraffic_OnlyTargetedInboundScaled proves the ratio is
// per-inbound: an inbound with ratio 3 sitting next to an untouched
// (ratio 1) inbound must not leak its multiplier onto the other one. This is
// exactly the "I don't want it applied to every inbound" requirement.
func TestAddInboundTraffic_OnlyTargetedInboundScaled(t *testing.T) {
	setupTrafficRatioDB(t)
	db := database.GetDB()

	ratioed := &model.Inbound{UserId: 1, Tag: "tripled-in", Enable: true, Port: 41004, Protocol: model.VLESS, TrafficRatio: 3}
	if err := db.Create(ratioed).Error; err != nil {
		t.Fatalf("create ratioed inbound: %v", err)
	}
	plain := &model.Inbound{UserId: 1, Tag: "plain-in", Enable: true, Port: 41005, Protocol: model.VLESS, TrafficRatio: 1}
	if err := db.Create(plain).Error; err != nil {
		t.Fatalf("create plain inbound: %v", err)
	}

	svc := InboundService{}
	if err := svc.addInboundTraffic(db, []*xray.Traffic{
		{IsInbound: true, Tag: "tripled-in", Up: 100, Down: 100},
		{IsInbound: true, Tag: "plain-in", Up: 100, Down: 100},
	}); err != nil {
		t.Fatalf("addInboundTraffic: %v", err)
	}

	var reloadedRatioed, reloadedPlain model.Inbound
	if err := db.Model(&model.Inbound{}).Where("id = ?", ratioed.Id).First(&reloadedRatioed).Error; err != nil {
		t.Fatalf("reload ratioed: %v", err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", plain.Id).First(&reloadedPlain).Error; err != nil {
		t.Fatalf("reload plain: %v", err)
	}
	if got := reloadedRatioed.Up + reloadedRatioed.Down; got != 600 {
		t.Errorf("ratio=3 inbound: up+down = %d, want 600", got)
	}
	if got := reloadedPlain.Up + reloadedPlain.Down; got != 200 {
		t.Errorf("untouched ratio=1 inbound was affected: up+down = %d, want 200", got)
	}
}

// TestAddClientTraffic_AppliesInboundRatioToClientUsage exercises the
// client-level accounting path: Xray only reports traffic per email (no
// inbound tag), so the ratio must be resolved through the client_inbounds
// link. A client attached to a single ratio=2 inbound must see double usage.
func TestAddClientTraffic_AppliesInboundRatioToClientUsage(t *testing.T) {
	setupTrafficRatioDB(t)
	db := database.GetDB()

	const email = "ratio-client@example.com"
	client := model.Client{Email: email, ID: "9f0d6e3a-1111-4a2b-9c3d-000000000001", Enable: true}
	inbound := &model.Inbound{
		Tag: "client-ratio-in", Enable: true, Port: 41006, Protocol: model.VLESS,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Settings:       clientsSettings(t, []model.Client{client}),
		TrafficRatio:   2,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	svc := InboundService{}
	if err := svc.clientService.SyncInbound(db, inbound.Id, []model.Client{client}); err != nil {
		t.Fatalf("SyncInbound: %v", err)
	}
	if err := svc.AddClientStat(db, inbound.Id, &client); err != nil {
		t.Fatalf("AddClientStat: %v", err)
	}

	if err := svc.addClientTraffic(db, []*xray.ClientTraffic{
		{Email: email, Up: 1000, Down: 2000},
	}); err != nil {
		t.Fatalf("addClientTraffic: %v", err)
	}

	var traffic xray.ClientTraffic
	if err := db.Model(xray.ClientTraffic{}).Where("email = ?", email).First(&traffic).Error; err != nil {
		t.Fatalf("reload client traffic: %v", err)
	}
	if traffic.Up != 2000 || traffic.Down != 4000 {
		t.Errorf("client usage not scaled by inbound ratio: up=%d down=%d, want 2000/4000", traffic.Up, traffic.Down)
	}
}

// TestAddClientTraffic_MultiInboundClientUsesHighestRatio covers the
// documented tie-breaking rule for a client shared across several local
// inbounds with different ratios: since Xray's per-email stat cannot say
// which inbound carried which byte, the highest ratio wins so usage is never
// under-counted against the client's quota.
func TestAddClientTraffic_MultiInboundClientUsesHighestRatio(t *testing.T) {
	setupTrafficRatioDB(t)
	db := database.GetDB()

	const email = "shared-client@example.com"
	client := model.Client{Email: email, ID: "9f0d6e3a-2222-4a2b-9c3d-000000000002", Enable: true}

	lowRatio := &model.Inbound{
		Tag: "low-ratio-in", Enable: true, Port: 41007, Protocol: model.VLESS,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Settings:       clientsSettings(t, []model.Client{client}),
		TrafficRatio:   1,
	}
	if err := db.Create(lowRatio).Error; err != nil {
		t.Fatalf("create low-ratio inbound: %v", err)
	}
	highRatio := &model.Inbound{
		Tag: "high-ratio-in", Enable: true, Port: 41008, Protocol: model.VLESS,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Settings:       clientsSettings(t, []model.Client{client}),
		TrafficRatio:   4,
	}
	if err := db.Create(highRatio).Error; err != nil {
		t.Fatalf("create high-ratio inbound: %v", err)
	}

	svc := InboundService{}
	if err := svc.clientService.SyncInbound(db, lowRatio.Id, []model.Client{client}); err != nil {
		t.Fatalf("SyncInbound low: %v", err)
	}
	if err := svc.clientService.SyncInbound(db, highRatio.Id, []model.Client{client}); err != nil {
		t.Fatalf("SyncInbound high: %v", err)
	}
	if err := svc.AddClientStat(db, lowRatio.Id, &client); err != nil {
		t.Fatalf("AddClientStat: %v", err)
	}

	if err := svc.addClientTraffic(db, []*xray.ClientTraffic{
		{Email: email, Up: 100, Down: 100},
	}); err != nil {
		t.Fatalf("addClientTraffic: %v", err)
	}

	var traffic xray.ClientTraffic
	if err := db.Model(xray.ClientTraffic{}).Where("email = ?", email).First(&traffic).Error; err != nil {
		t.Fatalf("reload client traffic: %v", err)
	}
	if traffic.Up != 400 || traffic.Down != 400 {
		t.Errorf("shared client did not use the highest attached ratio: up=%d down=%d, want 400/400", traffic.Up, traffic.Down)
	}
}

// TestResetInboundTraffic_DoesNotResetRatio guards the exact concern raised in
// the regression roadmap: resetting usage (up/down) must never touch the
// accounting ratio — they are independent concepts (usage vs. multiplier).
func TestResetInboundTraffic_DoesNotResetRatio(t *testing.T) {
	setupTrafficRatioDB(t)
	db := database.GetDB()

	inbound := &model.Inbound{UserId: 1, Tag: "reset-ratio-in", Enable: true, Port: 41009, Protocol: model.VLESS, TrafficRatio: 2}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	svc := InboundService{}
	if err := svc.addInboundTraffic(db, []*xray.Traffic{
		{IsInbound: true, Tag: "reset-ratio-in", Up: 500, Down: 500},
	}); err != nil {
		t.Fatalf("addInboundTraffic: %v", err)
	}

	if err := svc.ResetInboundTraffic(inbound.Id); err != nil {
		t.Fatalf("ResetInboundTraffic: %v", err)
	}

	var reloaded model.Inbound
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Up != 0 || reloaded.Down != 0 {
		t.Errorf("reset did not clear usage: up=%d down=%d", reloaded.Up, reloaded.Down)
	}
	if reloaded.TrafficRatio != 2 {
		t.Errorf("reset touched the traffic ratio: got %v, want unchanged 2", reloaded.TrafficRatio)
	}

	// Usage recorded after the reset must still honor the (untouched) ratio.
	if err := svc.addInboundTraffic(db, []*xray.Traffic{
		{IsInbound: true, Tag: "reset-ratio-in", Up: 100, Down: 100},
	}); err != nil {
		t.Fatalf("addInboundTraffic after reset: %v", err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload after post-reset traffic: %v", err)
	}
	if got := reloaded.Up + reloaded.Down; got != 400 {
		t.Errorf("post-reset traffic not scaled by preserved ratio: up+down = %d, want 400", got)
	}
}
