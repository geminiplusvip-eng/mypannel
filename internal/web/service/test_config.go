package service

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/util/random"
)

const maxTestConfigCount = 1000

type TestConfigCreateRequest struct {
	Start         int          `json:"start" example:"1"`
	End           int          `json:"end" example:"100"`
	Prefix        string       `json:"prefix" example:"test-"`
	Client        model.Client `json:"client"`
	InboundIds    []int        `json:"inboundIds"`
	IncludeDirect bool         `json:"includeDirect" example:"true"`
}

type TestConfigCreatedItem struct {
	Sequence int      `json:"sequence" example:"1"`
	Email    string   `json:"email" example:"test-1"`
	SubID    string   `json:"subId" example:"c8wjr2p9k4m6x1qa"`
	Links    []string `json:"links"`
	Warning  string   `json:"warning,omitempty"`
}

type TestConfigCreateResult struct {
	BatchID   string                  `json:"batchId" example:"f1f5a3f2-eedf-43d2-86ce-993ae7134d88"`
	Requested int                     `json:"requested" example:"100"`
	Created   []TestConfigCreatedItem `json:"created"`
	Skipped   []BulkCreateReport      `json:"skipped,omitempty"`
}

type TestConfigDeleteResult struct {
	Deleted int `json:"deleted" example:"100"`
}

type TestConfigBatchSummary struct {
	BatchID    string `json:"batchId" example:"f1f5a3f2-eedf-43d2-86ce-993ae7134d88"`
	Prefix     string `json:"prefix" example:"test-"`
	Count      int    `json:"count" example:"100"`
	Start      int    `json:"start" example:"1"`
	End        int    `json:"end" example:"100"`
	TotalGB    int64  `json:"totalGB" example:"1073741824"`
	ExpiryTime int64  `json:"expiryTime" example:"-86400000"`
	CreatedAt  int64  `json:"createdAt" example:"1756296000000"`
}

func testConfigPrefix(email string, sequence int) string {
	suffix := strconv.Itoa(sequence)
	if strings.HasSuffix(email, suffix) {
		return strings.TrimSuffix(email, suffix)
	}
	return email
}

func normalizeInboundIDs(ids []int) []int {
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func buildTestConfigPayloads(req TestConfigCreateRequest, batchID string) ([]ClientCreatePayload, error) {
	if req.Start < 1 || req.End < req.Start {
		return nil, common.NewError("invalid test config number range")
	}
	count := req.End - req.Start + 1
	if count > maxTestConfigCount {
		return nil, common.NewError("test config count exceeds limit:", maxTestConfigCount)
	}
	prefix := strings.TrimSpace(req.Prefix)
	if prefix == "" {
		return nil, common.NewError("test config prefix is required")
	}
	inboundIDs := normalizeInboundIDs(req.InboundIds)
	if len(inboundIDs) == 0 {
		return nil, common.NewError("at least one inbound is required")
	}

	payloads := make([]ClientCreatePayload, 0, count)
	for sequence := req.Start; sequence <= req.End; sequence++ {
		client := req.Client
		client.Email = fmt.Sprintf("%s%d", prefix, sequence)
		if err := validateClientEmail(client.Email); err != nil {
			return nil, err
		}
		client.SubID = random.NumLower(16)
		client.ID = uuid.NewString()
		client.Password = strings.ReplaceAll(uuid.NewString(), "-", "")
		client.Auth = strings.ReplaceAll(uuid.NewString(), "-", "")
		client.PrivateKey = ""
		client.PublicKey = ""
		client.AllowedIPs = nil
		client.PreSharedKey = ""
		client.Enable = true
		payloads = append(payloads, ClientCreatePayload{
			Client:       client,
			InboundIds:   inboundIDs,
			IsTest:       true,
			TestBatchID:  batchID,
			TestSequence: sequence,
		})
	}
	return payloads, nil
}

func (s *ClientService) CreateTestConfigs(inboundSvc *InboundService, req TestConfigCreateRequest, host string) (TestConfigCreateResult, bool, error) {
	batchID := uuid.NewString()
	payloads, err := buildTestConfigPayloads(req, batchID)
	if err != nil {
		return TestConfigCreateResult{}, false, err
	}

	bulkResult, needRestart, err := s.BulkCreate(inboundSvc, payloads)
	if err != nil {
		return TestConfigCreateResult{}, needRestart, err
	}
	skipped := make(map[string]struct{}, len(bulkResult.Skipped))
	for _, row := range bulkResult.Skipped {
		skipped[row.Email] = struct{}{}
	}

	created := make([]TestConfigCreatedItem, 0, bulkResult.Created)
	for _, payload := range payloads {
		if _, failed := skipped[payload.Client.Email]; failed {
			continue
		}
		item := TestConfigCreatedItem{
			Sequence: payload.TestSequence,
			Email:    payload.Client.Email,
			SubID:    payload.Client.SubID,
			Links:    []string{},
		}
		if req.IncludeDirect {
			links, linkErr := inboundSvc.GetSubLinks(host, payload.Client.SubID)
			if linkErr != nil {
				item.Warning = linkErr.Error()
			} else {
				item.Links = links
			}
		}
		created = append(created, item)
	}

	return TestConfigCreateResult{
		BatchID:   batchID,
		Requested: len(payloads),
		Created:   created,
		Skipped:   bulkResult.Skipped,
	}, needRestart, nil
}

func (s *ClientService) ListTestConfigBatches() ([]TestConfigBatchSummary, error) {
	var rows []model.ClientRecord
	if err := database.GetDB().
		Where("is_test = ? AND hidden = ?", true, false).
		Order("created_at DESC, id DESC").
		Find(&rows).Error; err != nil {
		return nil, err
	}

	byID := make(map[string]int, len(rows))
	batches := make([]TestConfigBatchSummary, 0)
	for _, row := range rows {
		if row.TestBatchID == "" {
			continue
		}
		index, exists := byID[row.TestBatchID]
		if !exists {
			byID[row.TestBatchID] = len(batches)
			batches = append(batches, TestConfigBatchSummary{
				BatchID:    row.TestBatchID,
				Prefix:     testConfigPrefix(row.Email, row.TestSequence),
				Start:      row.TestSequence,
				End:        row.TestSequence,
				TotalGB:    row.TotalGB,
				ExpiryTime: row.ExpiryTime,
				CreatedAt:  row.CreatedAt,
			})
			index = len(batches) - 1
		}
		batches[index].Count++
		batches[index].Start = min(batches[index].Start, row.TestSequence)
		batches[index].End = max(batches[index].End, row.TestSequence)
	}
	return batches, nil
}

func (s *ClientService) GetTestConfigBatch(inboundSvc *InboundService, batchID, host string) (TestConfigCreateResult, error) {
	batchID = strings.TrimSpace(batchID)
	if batchID == "" {
		return TestConfigCreateResult{}, common.NewError("test batch id is required")
	}
	var rows []model.ClientRecord
	if err := database.GetDB().
		Where("is_test = ? AND test_batch_id = ? AND hidden = ?", true, batchID, false).
		Order("test_sequence ASC, id ASC").
		Find(&rows).Error; err != nil {
		return TestConfigCreateResult{}, err
	}
	if len(rows) == 0 {
		return TestConfigCreateResult{BatchID: batchID, Created: []TestConfigCreatedItem{}}, nil
	}

	db := database.GetDB()
	var allRows []model.ClientRecord
	if err := db.
		Where("is_test = ? AND test_batch_id = ?", true, batchID).
		Order("test_sequence ASC, id ASC").
		Find(&allRows).Error; err != nil {
		return TestConfigCreateResult{}, err
	}

	recordIDs := make([]int, 0, len(allRows))
	rowsBySubID := make(map[string][]model.ClientRecord, len(rows))
	for _, row := range allRows {
		recordIDs = append(recordIDs, row.Id)
		rowsBySubID[row.SubID] = append(rowsBySubID[row.SubID], row)
	}

	var attachments []model.ClientInbound
	if err := db.
		Where("client_id IN ?", recordIDs).
		Order("created_at ASC, inbound_id ASC").
		Find(&attachments).Error; err != nil {
		return TestConfigCreateResult{}, err
	}
	attachmentsByClient := make(map[int][]model.ClientInbound, len(allRows))
	inboundIDSet := make(map[int]struct{})
	for _, attachment := range attachments {
		attachmentsByClient[attachment.ClientId] = append(attachmentsByClient[attachment.ClientId], attachment)
		inboundIDSet[attachment.InboundId] = struct{}{}
	}

	inboundIDs := make([]int, 0, len(inboundIDSet))
	for inboundID := range inboundIDSet {
		inboundIDs = append(inboundIDs, inboundID)
	}
	var inbounds []model.Inbound
	if len(inboundIDs) > 0 {
		if err := database.OrderInbounds(db.Where("id IN ?", inboundIDs)).Find(&inbounds).Error; err != nil {
			return TestConfigCreateResult{}, err
		}
	}
	inboundsByID := make(map[int]*model.Inbound, len(inbounds))
	inboundRank := make(map[int]int, len(inbounds))
	for i := range inbounds {
		inboundsByID[inbounds[i].Id] = &inbounds[i]
		inboundRank[inbounds[i].Id] = i
	}
	for clientID := range attachmentsByClient {
		sort.SliceStable(attachmentsByClient[clientID], func(left, right int) bool {
			return inboundRank[attachmentsByClient[clientID][left].InboundId] <
				inboundRank[attachmentsByClient[clientID][right].InboundId]
		})
	}

	batchItems := make([]SubLinkBatchItem, 0, len(attachments))
	for _, visible := range rows {
		seenInbound := make(map[int]struct{})
		for _, groupRow := range rowsBySubID[visible.SubID] {
			for _, attachment := range attachmentsByClient[groupRow.Id] {
				if _, duplicate := seenInbound[attachment.InboundId]; duplicate {
					continue
				}
				inbound := inboundsByID[attachment.InboundId]
				if inbound == nil {
					continue
				}
				seenInbound[attachment.InboundId] = struct{}{}
				batchItems = append(batchItems, SubLinkBatchItem{
					Key:          visible.SubID,
					Email:        groupRow.Email,
					DisplayEmail: visible.Email,
					Inbound:      inbound,
				})
			}
		}
	}

	linkResults, linkErr := inboundSvc.GetSubLinksForClients(host, batchItems)
	created := make([]TestConfigCreatedItem, 0, len(rows))
	for _, row := range rows {
		item := TestConfigCreatedItem{
			Sequence: row.TestSequence,
			Email:    row.Email,
			SubID:    row.SubID,
			Links:    []string{},
		}
		if linkErr != nil {
			item.Warning = linkErr.Error()
		} else if result, ok := linkResults[row.SubID]; ok {
			item.Links = result.Links
			item.Warning = result.Warning
		} else {
			item.Warning = "no attached inbound links found"
		}
		created = append(created, item)
	}
	return TestConfigCreateResult{
		BatchID:   batchID,
		Requested: len(rows),
		Created:   created,
	}, nil
}

func (s *ClientService) DeleteTestConfigBatch(inboundSvc *InboundService, batchID string) (TestConfigDeleteResult, bool, error) {
	batchID = strings.TrimSpace(batchID)
	if batchID == "" {
		return TestConfigDeleteResult{}, false, common.NewError("test batch id is required")
	}

	var visibleCount int64
	if err := database.GetDB().Model(&model.ClientRecord{}).
		Where("is_test = ? AND test_batch_id = ? AND hidden = ?", true, batchID, false).
		Count(&visibleCount).Error; err != nil {
		return TestConfigDeleteResult{}, false, err
	}
	var emails []string
	if err := database.GetDB().Model(&model.ClientRecord{}).
		Where("is_test = ? AND test_batch_id = ?", true, batchID).
		Pluck("email", &emails).Error; err != nil {
		return TestConfigDeleteResult{}, false, err
	}
	if len(emails) == 0 {
		return TestConfigDeleteResult{}, false, nil
	}

	_, needRestart, err := s.BulkDelete(inboundSvc, emails, false)
	if err != nil {
		return TestConfigDeleteResult{}, needRestart, err
	}
	var remaining int64
	if err := database.GetDB().Model(&model.ClientRecord{}).
		Where("is_test = ? AND test_batch_id = ? AND hidden = ?", true, batchID, false).
		Count(&remaining).Error; err != nil {
		return TestConfigDeleteResult{}, needRestart, err
	}
	return TestConfigDeleteResult{Deleted: int(visibleCount - remaining)}, needRestart, nil
}
