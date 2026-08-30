package service

import (
	"encoding/json"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"

	"gorm.io/gorm"
)

func (s *ClientService) GetRecordByEmail(tx *gorm.DB, email string) (*model.ClientRecord, error) {
	if tx == nil {
		tx = database.GetDB()
	}
	row := &model.ClientRecord{}
	err := tx.Where("email = ?", email).First(row).Error
	if err != nil {
		return nil, err
	}
	return row, nil
}

// EffectiveFlow returns the client's flow from the first flow-capable inbound
// it is attached to (lowest inbound_id with a non-empty flow_override). The
// canonical clients.Flow column is unreliable for multi-inbound clients: a
// non-flow inbound (Hysteria, WS, gRPC, …) carries an empty flow and, when its
// SyncInbound runs last, overwrites the column to "" even though a VLESS Reality
// inbound stored a real flow. The per-inbound flow_override is always correct,
// so derive the display flow from it (order-independent). See issue #4792.
func (s *ClientService) EffectiveFlow(tx *gorm.DB, recordId int) (string, error) {
	if tx == nil {
		tx = database.GetDB()
	}
	var flows []string
	err := tx.Model(&model.ClientInbound{}).
		Where("client_id = ? AND flow_override <> ?", recordId, "").
		Order("inbound_id ASC").
		Limit(1).
		Pluck("flow_override", &flows).Error
	if err != nil {
		return "", err
	}
	if len(flows) == 0 {
		return "", nil
	}
	return flows[0], nil
}

// EffectiveFlowsByEmails resolves the intended flow (non-empty flow_override,
// lowest inbound_id first — same rule as EffectiveFlow) for many clients in one
// query, keyed by email. Emails absent from the result carry no flow anywhere.
// Batched so flow restoration on an inbound with many clients is O(1) queries
// instead of O(clients). Used to restore a stripped flow onto an inbound that
// has just become flow-eligible.
func (s *ClientService) EffectiveFlowsByEmails(tx *gorm.DB, emails []string) (map[string]string, error) {
	if tx == nil {
		tx = database.GetDB()
	}
	out := make(map[string]string, len(emails))
	if len(emails) == 0 {
		return out, nil
	}
	type row struct {
		Email string
		Flow  string `gorm:"column:flow_override"`
	}
	for _, batch := range chunkStrings(emails, sqlInChunk) {
		var rows []row
		err := tx.Table("client_inbounds").
			Select("clients.email AS email, client_inbounds.flow_override AS flow_override").
			Joins("JOIN clients ON clients.id = client_inbounds.client_id").
			Where("clients.email IN ? AND client_inbounds.flow_override <> ?", batch, "").
			Order("client_inbounds.inbound_id ASC").
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if _, seen := out[r.Email]; !seen { // ordered by inbound_id ASC → first = lowest
				out[r.Email] = r.Flow
			}
		}
	}
	return out, nil
}

func (s *ClientService) GetInboundIdsForEmail(tx *gorm.DB, email string) ([]int, error) {
	if tx == nil {
		tx = database.GetDB()
	}
	var ids []int
	err := tx.Table("client_inbounds").
		Select("client_inbounds.inbound_id").
		Joins("JOIN clients ON clients.id = client_inbounds.client_id").
		Where("clients.email = ?", email).
		Scan(&ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *ClientService) GetByID(id int) (*model.ClientRecord, error) {
	row := &model.ClientRecord{}
	if err := database.GetDB().Where("id = ?", id).First(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func (s *ClientService) GetInboundIdsForRecord(id int) ([]int, error) {
	var ids []int
	err := database.GetDB().Table("client_inbounds").
		Where("client_id = ?", id).
		Order("inbound_id ASC").
		Pluck("inbound_id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// GetGroupedInboundIdsForRecord returns every inbound the given client record
// is attached to, INCLUDING the inbounds its hidden per-inbound siblings own
// (see model.ClientRecord.Hidden / ClientService.Create). GetInboundIdsForRecord
// alone only sees the visible record's own single direct attachment, which is
// wrong for the client edit form: a client attached to 3 inbounds has 1 visible
// row plus 2 hidden siblings sharing its SubID, each owning one of the other
// inbounds. Without folding those in, the edit form only shows the first
// inbound, and re-checking a "missing" one gets treated as a brand-new attach
// (spawning yet another hidden identity) instead of recognizing the inbound is
// already part of the group.
func (s *ClientService) GetGroupedInboundIdsForRecord(rec *model.ClientRecord) ([]int, error) {
	ids, err := s.GetInboundIdsForRecord(rec.Id)
	if err != nil {
		return nil, err
	}
	siblingEmails, sErr := s.hiddenSiblingEmails(rec)
	if sErr != nil {
		return nil, sErr
	}
	for _, sibEmail := range siblingEmails {
		sibRec, gErr := s.GetRecordByEmail(nil, sibEmail)
		if gErr != nil {
			continue
		}
		sibIds, iErr := s.GetInboundIdsForRecord(sibRec.Id)
		if iErr != nil {
			return nil, iErr
		}
		ids = append(ids, sibIds...)
	}
	return ids, nil
}

// List returns one row per customer-facing client. A client attached to
// several inbounds is stored as one visible ClientRecord (Hidden=false) plus
// one hidden ClientRecord per additional inbound (Hidden=true, same SubID,
// see ClientService.Create) — hidden rows are folded into their visible
// sibling here so the clients page, counts, online/expired buckets, etc.
// never see the internal split. InboundIds and Traffic on the returned row
// are the UNION of inbounds and the SUM of usage across the whole group;
// TotalGB/ExpiryTime/Comment/etc. always come from the visible row, since
// hidden rows carry no quota of their own.
func (s *ClientService) List() ([]ClientWithAttachments, error) {
	return s.listByTestKind(false)
}

func (s *ClientService) ListTestConfigs() ([]ClientWithAttachments, error) {
	return s.listByTestKind(true)
}

func (s *ClientService) listByTestKind(isTest bool) ([]ClientWithAttachments, error) {
	db := database.GetDB()
	var rows []model.ClientRecord
	if err := db.Where("is_test = ?", isTest).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []ClientWithAttachments{}, nil
	}

	clientIds := make([]int, 0, len(rows))
	emails := make([]string, 0, len(rows))
	for i := range rows {
		clientIds = append(clientIds, rows[i].Id)
		if rows[i].Email != "" {
			emails = append(emails, rows[i].Email)
		}
	}

	attachments := make(map[int][]int, len(rows))
	for _, batch := range chunkInts(clientIds, sqlInChunk) {
		var links []model.ClientInbound
		if err := db.Where("client_id IN ?", batch).Find(&links).Error; err != nil {
			return nil, err
		}
		for _, l := range links {
			attachments[l.ClientId] = append(attachments[l.ClientId], l.InboundId)
		}
	}

	trafficByEmail := make(map[string]*xray.ClientTraffic, len(emails))
	if len(emails) > 0 {
		var stats []xray.ClientTraffic
		for _, batch := range chunkStrings(emails, sqlInChunk) {
			var batchStats []xray.ClientTraffic
			if err := db.Where("email IN ?", batch).Find(&batchStats).Error; err != nil {
				return nil, err
			}
			stats = append(stats, batchStats...)
		}
		overlayGlobalTrafficValues(db, stats)
		for i := range stats {
			trafficByEmail[stats[i].Email] = &stats[i]
		}
	}

	// Group rows by SubID so a visible client's hidden siblings (extra
	// inbounds beyond its first, see ClientService.Create) can be folded
	// into it. A row with no SubID or a SubID no other row shares is its
	// own group of one — the overwhelmingly common case — and passes
	// through with zero extra work.
	bySubID := make(map[string][]int, len(rows))
	for i := range rows {
		if rows[i].SubID == "" {
			continue
		}
		bySubID[rows[i].SubID] = append(bySubID[rows[i].SubID], i)
	}

	out := make([]ClientWithAttachments, 0, len(rows))
	for i := range rows {
		if rows[i].Hidden {
			continue
		}
		inboundIds := attachments[rows[i].Id]
		traffic := cloneClientTraffic(trafficByEmail[rows[i].Email])
		var hiddenEmails []string
		if group, ok := bySubID[rows[i].SubID]; ok && len(group) > 1 {
			for _, j := range group {
				if j == i || !rows[j].Hidden {
					continue
				}
				inboundIds = append(inboundIds, attachments[rows[j].Id]...)
				traffic = addClientTraffic(traffic, trafficByEmail[rows[j].Email])
				hiddenEmails = append(hiddenEmails, rows[j].Email)
			}
		}
		out = append(out, ClientWithAttachments{
			ClientRecord: rows[i],
			InboundIds:   inboundIds,
			Traffic:      traffic,
			HiddenEmails: hiddenEmails,
		})
	}
	return out, nil
}

// cloneClientTraffic returns a shallow copy of t so per-group accumulation
// in List() never mutates the shared trafficByEmail map entries.
func cloneClientTraffic(t *xray.ClientTraffic) *xray.ClientTraffic {
	if t == nil {
		return nil
	}
	c := *t
	return &c
}

// addClientTraffic folds b's Up/Down/LastOnline into a (allocating a fresh
// result when a is nil), leaving Enable/Total/ExpiryTime untouched — those
// stay owned by the visible row's own client_traffics/ClientRecord fields,
// never summed across a group.
func addClientTraffic(a, b *xray.ClientTraffic) *xray.ClientTraffic {
	if b == nil {
		return a
	}
	if a == nil {
		c := *b
		c.Up, c.Down = b.Up, b.Down
		return &c
	}
	a.Up += b.Up
	a.Down += b.Down
	if b.LastOnline > a.LastOnline {
		a.LastOnline = b.LastOnline
	}
	return a
}

func (s *ClientService) HasPendingNode(inboundSvc *InboundService, email string) bool {
	if strings.TrimSpace(email) == "" {
		return false
	}
	ids, err := s.GetInboundIdsForEmail(nil, email)
	if err != nil {
		return false
	}
	return inboundSvc.AnyNodePending(ids)
}

// findInboundIdsByClientEmail returns every inbound whose settings.clients[]
// JSON contains an entry with the given email. Driver-portable (no JSON
// operators) by parsing in Go — fine for the rare fallback path.
func (s *ClientService) findInboundIdsByClientEmail(email string) ([]int, error) {
	var inbounds []model.Inbound
	if err := database.GetDB().
		Select("id, settings").
		Where("settings LIKE ?", "%"+email+"%").
		Find(&inbounds).Error; err != nil {
		return nil, err
	}
	out := make([]int, 0, len(inbounds))
	for _, ib := range inbounds {
		var settings map[string]any
		if err := json.Unmarshal([]byte(ib.Settings), &settings); err != nil {
			continue
		}
		clients, ok := settings["clients"].([]any)
		if !ok {
			continue
		}
		for _, c := range clients {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			if cEmail, _ := cm["email"].(string); cEmail == email {
				out = append(out, ib.Id)
				break
			}
		}
	}
	return out, nil
}
