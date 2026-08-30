package service

import (
	"fmt"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

type batchSpySubLinkProvider struct {
	batchCalls      int
	individualCalls int
	itemCount       int
}

func (p *batchSpySubLinkProvider) SubLinksForSubId(string, string) ([]string, error) {
	p.individualCalls++
	return nil, nil
}

func (p *batchSpySubLinkProvider) SubLinksForClients(_ string, items []SubLinkBatchItem) map[string]SubLinkBatchResult {
	p.batchCalls++
	p.itemCount += len(items)
	results := make(map[string]SubLinkBatchResult)
	for _, item := range items {
		result := results[item.Key]
		result.Links = append(result.Links, fmt.Sprintf("vless://%s/%d", item.Email, item.Inbound.Id))
		results[item.Key] = result
	}
	return results
}

func (*batchSpySubLinkProvider) LinksForClient(string, *model.Inbound, string) []string {
	return nil
}

func (*batchSpySubLinkProvider) LinksForInbounds(string, []*model.Inbound) []string {
	return nil
}

func TestGetTestConfigBatchUsesOneBatchLinkGenerationCall(t *testing.T) {
	setupMultiIdentityDB(t)
	db := database.GetDB()

	const (
		batchID      = "large-test-batch"
		clientCount  = 90
		inboundCount = 11
	)

	inbounds := make([]model.Inbound, inboundCount)
	for i := range inbounds {
		inbounds[i] = model.Inbound{
			UserId:   1,
			Tag:      fmt.Sprintf("bulk-inbound-%d", i+1),
			Remark:   fmt.Sprintf("server-%d", i+1),
			Enable:   true,
			Port:     20000 + i,
			Protocol: model.VLESS,
			Settings: `{"clients":[]}`,
		}
	}
	if err := db.Create(&inbounds).Error; err != nil {
		t.Fatal(err)
	}

	records := make([]model.ClientRecord, 0, clientCount*inboundCount)
	for sequence := 11; sequence <= 100; sequence++ {
		subID := fmt.Sprintf("sub-%d", sequence)
		for inboundIndex := 0; inboundIndex < inboundCount; inboundIndex++ {
			email := fmt.Sprintf("test-%d", sequence)
			if inboundIndex > 0 {
				email = fmt.Sprintf("_hid_%d_%d", sequence, inboundIndex)
			}
			records = append(records, model.ClientRecord{
				Email:        email,
				SubID:        subID,
				Enable:       true,
				IsTest:       true,
				TestBatchID:  batchID,
				TestSequence: sequence,
				Hidden:       inboundIndex > 0,
			})
		}
	}
	if err := db.CreateInBatches(&records, 200).Error; err != nil {
		t.Fatal(err)
	}

	attachments := make([]model.ClientInbound, 0, len(records))
	for i := range records {
		attachments = append(attachments, model.ClientInbound{
			ClientId:  records[i].Id,
			InboundId: inbounds[i%inboundCount].Id,
		})
	}
	if err := db.CreateInBatches(&attachments, 200).Error; err != nil {
		t.Fatal(err)
	}

	previousProvider := registeredSubLinkProvider
	spy := &batchSpySubLinkProvider{}
	RegisterSubLinkProvider(spy)
	t.Cleanup(func() { registeredSubLinkProvider = previousProvider })

	result, err := (&ClientService{}).GetTestConfigBatch(&InboundService{}, batchID, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if spy.batchCalls != 1 || spy.individualCalls != 0 {
		t.Fatalf("batch calls=%d individual calls=%d, want 1 and 0", spy.batchCalls, spy.individualCalls)
	}
	if spy.itemCount != clientCount*inboundCount {
		t.Fatalf("batch received %d link items, want %d", spy.itemCount, clientCount*inboundCount)
	}
	if result.Requested != clientCount || len(result.Created) != clientCount {
		t.Fatalf("unexpected batch size: requested=%d created=%d", result.Requested, len(result.Created))
	}
	for _, item := range result.Created {
		if len(item.Links) != inboundCount {
			t.Fatalf("%s has %d links, want %d", item.Email, len(item.Links), inboundCount)
		}
		if item.Warning != "" {
			t.Fatalf("%s warning = %q", item.Email, item.Warning)
		}
	}
}
