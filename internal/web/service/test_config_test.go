package service

import (
	"strconv"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestNormalizeInboundIDs(t *testing.T) {
	got := normalizeInboundIDs([]int{4, 0, 4, -1, 9, 9, 2})
	want := []int{4, 9, 2}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestTestConfigPrefix(t *testing.T) {
	cases := []struct {
		email    string
		sequence int
		want     string
	}{
		{email: "test-10", sequence: 10, want: "test-"},
		{email: "campaign2-2", sequence: 2, want: "campaign2-"},
		{email: "unexpected", sequence: 7, want: "unexpected"},
	}
	for _, tc := range cases {
		if got := testConfigPrefix(tc.email, tc.sequence); got != tc.want {
			t.Fatalf("testConfigPrefix(%q, %d) = %q, want %q", tc.email, tc.sequence, got, tc.want)
		}
	}
}

func TestBuildTestConfigPayloads(t *testing.T) {
	req := TestConfigCreateRequest{
		Start:      8,
		End:        10,
		Prefix:     " test- ",
		InboundIds: []int{3, 3, 5},
		Client: model.Client{
			Email:        "overwritten",
			ID:           "overwritten",
			SubID:        "overwritten",
			Password:     "overwritten",
			Auth:         "overwritten",
			PrivateKey:   "overwritten",
			PublicKey:    "overwritten",
			AllowedIPs:   []string{"10.0.0.1/32"},
			PreSharedKey: "overwritten",
		},
	}

	payloads, err := buildTestConfigPayloads(req, "batch-id")
	if err != nil {
		t.Fatal(err)
	}
	if len(payloads) != 3 {
		t.Fatalf("got %d payloads, want 3", len(payloads))
	}

	seenIDs := map[string]bool{}
	seenSubIDs := map[string]bool{}
	for i, payload := range payloads {
		sequence := 8 + i
		if payload.Client.Email != "test-"+strconv.Itoa(sequence) {
			t.Fatalf("unexpected email %q", payload.Client.Email)
		}
		if payload.TestSequence != sequence || payload.TestBatchID != "batch-id" || !payload.IsTest {
			t.Fatalf("unexpected test metadata: %+v", payload)
		}
		if len(payload.InboundIds) != 2 || payload.InboundIds[0] != 3 || payload.InboundIds[1] != 5 {
			t.Fatalf("unexpected inbound ids: %v", payload.InboundIds)
		}
		if payload.Client.ID == "" || payload.Client.Password == "" || payload.Client.Auth == "" || payload.Client.SubID == "" {
			t.Fatal("generated credentials must not be empty")
		}
		if seenIDs[payload.Client.ID] || seenSubIDs[payload.Client.SubID] {
			t.Fatal("generated identities must be unique")
		}
		seenIDs[payload.Client.ID] = true
		seenSubIDs[payload.Client.SubID] = true
		if payload.Client.PrivateKey != "" || payload.Client.PublicKey != "" || payload.Client.PreSharedKey != "" || payload.Client.AllowedIPs != nil {
			t.Fatal("wireguard credentials must be generated per inbound")
		}
		if !payload.Client.Enable {
			t.Fatal("test configs must be enabled")
		}
	}
}

func TestBuildTestConfigPayloadsRejectsInvalidRequests(t *testing.T) {
	cases := []TestConfigCreateRequest{
		{Start: 2, End: 1, Prefix: "test-", InboundIds: []int{1}},
		{Start: 1, End: 1001, Prefix: "test-", InboundIds: []int{1}},
		{Start: 1, End: 1, Prefix: " ", InboundIds: []int{1}},
		{Start: 1, End: 1, Prefix: "test-", InboundIds: []int{0, -1}},
	}
	for _, req := range cases {
		if _, err := buildTestConfigPayloads(req, "batch-id"); err == nil {
			t.Fatalf("expected error for request %+v", req)
		}
	}
}

func TestCreateAndDeleteTestConfigBatch(t *testing.T) {
	setupMultiIdentityDB(t)
	first := mkVlessInbound(t, "test-batch-1", 50101)
	second := mkVlessInbound(t, "test-batch-2", 50102)
	svc := &ClientService{}
	inboundSvc := &InboundService{}

	result, _, err := svc.CreateTestConfigs(inboundSvc, TestConfigCreateRequest{
		Start:      1,
		End:        2,
		Prefix:     "trial-",
		InboundIds: []int{first.Id, second.Id},
		Client:     model.Client{TotalGB: 1 << 30, ExpiryTime: -86400000},
	}, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if result.Requested != 2 || len(result.Created) != 2 || len(result.Skipped) != 0 {
		t.Fatalf("unexpected create result: %+v", result)
	}

	var rows []model.ClientRecord
	if err := database.GetDB().Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("got %d records, want two visible and two hidden", len(rows))
	}
	for _, row := range rows {
		if !row.IsTest || row.TestBatchID != result.BatchID {
			t.Fatalf("record is missing test metadata: %+v", row)
		}
	}

	regular, err := svc.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(regular) != 0 {
		t.Fatalf("normal client list must exclude test configs, got %d", len(regular))
	}
	tests, err := svc.ListTestConfigs()
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 2 || len(tests[0].InboundIds) != 2 || len(tests[1].InboundIds) != 2 {
		t.Fatalf("unexpected test config list: %+v", tests)
	}

	batches, err := svc.ListTestConfigBatches()
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 1 || batches[0].BatchID != result.BatchID || batches[0].Prefix != "trial-" || batches[0].Count != 2 || batches[0].Start != 1 || batches[0].End != 2 || batches[0].TotalGB != 1<<30 || batches[0].ExpiryTime != -86400000 {
		t.Fatalf("unexpected batch history: %+v", batches)
	}
	reloaded, err := svc.GetTestConfigBatch(inboundSvc, result.BatchID, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.BatchID != result.BatchID || reloaded.Requested != 2 || len(reloaded.Created) != 2 {
		t.Fatalf("unexpected reloaded batch: %+v", reloaded)
	}
	for i, item := range reloaded.Created {
		if item.Sequence != i+1 || item.Email != "trial-"+strconv.Itoa(i+1) || item.SubID == "" {
			t.Fatalf("unexpected reloaded item %d: %+v", i, item)
		}
		if len(item.Links) == 0 && item.Warning == "" {
			t.Fatalf("reloaded item %d returned neither links nor an explicit warning: %+v", i, item)
		}
	}

	deleted, _, err := svc.DeleteTestConfigBatch(inboundSvc, result.BatchID)
	if err != nil {
		t.Fatal(err)
	}
	if deleted.Deleted != 2 {
		t.Fatalf("deleted %d logical configs, want 2", deleted.Deleted)
	}
	var remaining int64
	if err := database.GetDB().Model(&model.ClientRecord{}).Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("%d test records remained after deleting the batch", remaining)
	}
}
