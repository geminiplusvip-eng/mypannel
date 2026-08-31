package service

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func makeInboundWithSubSortIndex(tag string, port int, subSortIndex int) *model.Inbound {
	return &model.Inbound{
		UserId:         1,
		Tag:            tag,
		Enable:         true,
		Listen:         "0.0.0.0",
		Port:           port,
		Protocol:       model.VLESS,
		StreamSettings: `{"network":"tcp"}`,
		Settings:       `{"clients":[]}`,
		SubSortIndex:   subSortIndex,
	}
}

// TestUpdateInbound_PersistsSubSortIndex verifies that UpdateInbound copies
// SubSortIndex from the incoming update payload to the persisted row.
func TestUpdateInbound_PersistsSubSortIndex(t *testing.T) {
	setupConflictDB(t)

	ib := makeInboundWithSubSortIndex("in-7001-tcp", 7001, 1)
	if err := database.GetDB().Create(ib).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	update := *ib
	update.SubSortIndex = 7

	svc := &InboundService{}
	got, _, err := svc.UpdateInbound(&update)
	if err != nil {
		t.Fatalf("UpdateInbound: %v", err)
	}
	if got.SubSortIndex != 7 {
		t.Fatalf("returned SubSortIndex = %d, want 7", got.SubSortIndex)
	}

	var reloaded model.Inbound
	if err := database.GetDB().First(&reloaded, ib.Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.SubSortIndex != 7 {
		t.Fatalf("persisted SubSortIndex = %d, want 7", reloaded.SubSortIndex)
	}
}

// TestUpdateInbound_SubSortIndexClampedToMinimum verifies that values below
// the 1-based minimum (0 from clients that predate the field, or negatives)
// are clamped to 1 instead of being stored.
func TestUpdateInbound_SubSortIndexClampedToMinimum(t *testing.T) {
	setupConflictDB(t)

	ib := makeInboundWithSubSortIndex("in-7002-tcp", 7002, 5)
	if err := database.GetDB().Create(ib).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	svc := &InboundService{}
	for _, below := range []int{0, -3} {
		update := *ib
		update.SubSortIndex = below

		got, _, err := svc.UpdateInbound(&update)
		if err != nil {
			t.Fatalf("UpdateInbound(%d): %v", below, err)
		}
		if got.SubSortIndex != 1 {
			t.Fatalf("returned SubSortIndex = %d for input %d, want 1", got.SubSortIndex, below)
		}

		var reloaded model.Inbound
		if err := database.GetDB().First(&reloaded, ib.Id).Error; err != nil {
			t.Fatalf("reload: %v", err)
		}
		if reloaded.SubSortIndex != 1 {
			t.Fatalf("persisted SubSortIndex = %d for input %d, want 1", reloaded.SubSortIndex, below)
		}
	}
}

// TestAddInbound_SubSortIndexClampedToMinimum verifies the same clamping on
// the create path (an omitted form field binds to 0).
func TestAddInbound_SubSortIndexClampedToMinimum(t *testing.T) {
	setupConflictDB(t)

	svc := &InboundService{}
	ib := makeInboundWithSubSortIndex("in-7003-tcp", 7003, 0)
	got, _, err := svc.AddInbound(ib)
	if err != nil {
		t.Fatalf("AddInbound: %v", err)
	}
	if got.SubSortIndex != 1 {
		t.Fatalf("returned SubSortIndex = %d, want 1", got.SubSortIndex)
	}

	var reloaded model.Inbound
	if err := database.GetDB().First(&reloaded, got.Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.SubSortIndex != 1 {
		t.Fatalf("persisted SubSortIndex = %d, want 1", reloaded.SubSortIndex)
	}
}

func TestReorderInboundsPersistsUserScopedOrderAcrossLists(t *testing.T) {
	setupConflictDB(t)

	first := makeInboundWithSubSortIndex("order-first", 7101, 3)
	second := makeInboundWithSubSortIndex("order-second", 7102, 1)
	third := makeInboundWithSubSortIndex("order-third", 7103, 2)
	otherUser := makeInboundWithSubSortIndex("order-other-user", 7104, 1)
	otherUser.UserId = 2
	for _, inbound := range []*model.Inbound{first, second, third, otherUser} {
		if err := database.GetDB().Create(inbound).Error; err != nil {
			t.Fatalf("create %s: %v", inbound.Tag, err)
		}
	}

	svc := &InboundService{}
	wantIDs := []int{third.Id, first.Id, second.Id}
	if err := svc.ReorderInbounds(1, wantIDs); err != nil {
		t.Fatalf("ReorderInbounds: %v", err)
	}

	assertIDs := func(name string, got []int) {
		t.Helper()
		if len(got) != len(wantIDs) {
			t.Fatalf("%s length = %d, want %d (%v)", name, len(got), len(wantIDs), got)
		}
		for i := range wantIDs {
			if got[i] != wantIDs[i] {
				t.Fatalf("%s order = %v, want %v", name, got, wantIDs)
			}
		}
	}

	full, err := svc.GetInbounds(1)
	if err != nil {
		t.Fatalf("GetInbounds: %v", err)
	}
	fullIDs := make([]int, 0, len(full))
	for index, inbound := range full {
		fullIDs = append(fullIDs, inbound.Id)
		if inbound.DisplayOrder != index+1 || inbound.SubSortIndex != index+1 {
			t.Fatalf("inbound %d ranks display=%d sub=%d, want %d", inbound.Id, inbound.DisplayOrder, inbound.SubSortIndex, index+1)
		}
	}
	assertIDs("full", fullIDs)

	slim, err := svc.GetInboundsSlim(1)
	if err != nil {
		t.Fatalf("GetInboundsSlim: %v", err)
	}
	slimIDs := make([]int, 0, len(slim))
	for _, inbound := range slim {
		slimIDs = append(slimIDs, inbound.Id)
	}
	assertIDs("slim", slimIDs)

	options, err := svc.GetInboundOptions(1)
	if err != nil {
		t.Fatalf("GetInboundOptions: %v", err)
	}
	optionIDs := make([]int, 0, len(options))
	for _, option := range options {
		optionIDs = append(optionIDs, option.Id)
	}
	assertIDs("options", optionIDs)

	var untouched model.Inbound
	if err := database.GetDB().First(&untouched, otherUser.Id).Error; err != nil {
		t.Fatalf("reload other user: %v", err)
	}
	if untouched.DisplayOrder != 0 || untouched.SubSortIndex != 1 {
		t.Fatalf("other user's order changed: display=%d sub=%d", untouched.DisplayOrder, untouched.SubSortIndex)
	}
}

func TestReorderInboundsRejectsIncompleteDuplicateAndForeignIDsAtomically(t *testing.T) {
	setupConflictDB(t)

	first := makeInboundWithSubSortIndex("order-safe-first", 7201, 1)
	second := makeInboundWithSubSortIndex("order-safe-second", 7202, 2)
	foreign := makeInboundWithSubSortIndex("order-safe-foreign", 7203, 1)
	foreign.UserId = 2
	for _, inbound := range []*model.Inbound{first, second, foreign} {
		if err := database.GetDB().Create(inbound).Error; err != nil {
			t.Fatalf("create %s: %v", inbound.Tag, err)
		}
	}

	svc := &InboundService{}
	badOrders := [][]int{
		{first.Id},
		{first.Id, first.Id},
		{first.Id, foreign.Id},
	}
	for _, ids := range badOrders {
		if err := svc.ReorderInbounds(1, ids); err == nil {
			t.Fatalf("ReorderInbounds(%v) succeeded, want validation error", ids)
		}
	}

	for _, inbound := range []*model.Inbound{first, second} {
		var reloaded model.Inbound
		if err := database.GetDB().First(&reloaded, inbound.Id).Error; err != nil {
			t.Fatalf("reload %d: %v", inbound.Id, err)
		}
		if reloaded.DisplayOrder != 0 || reloaded.SubSortIndex != inbound.SubSortIndex {
			t.Fatalf("invalid reorder partially changed inbound %d: display=%d sub=%d", reloaded.Id, reloaded.DisplayOrder, reloaded.SubSortIndex)
		}
	}
}
