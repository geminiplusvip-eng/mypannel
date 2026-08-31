package database

import (
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"gorm.io/gorm"
)

// OrderInbounds applies the one canonical order used by panel lists, inbound
// pickers and subscription output. Once the user saves a custom order, ranked
// rows come first in that exact order. Unranked/new rows stay at the end and
// retain the legacy subscription-order/id behavior until the next reorder.
func OrderInbounds(query *gorm.DB) *gorm.DB {
	return query.
		Order("CASE WHEN display_order > 0 THEN 0 ELSE 1 END ASC").
		Order("display_order ASC").
		Order("sub_sort_index ASC").
		Order("id ASC")
}

// InboundOrderLess is the in-memory equivalent of OrderInbounds.
func InboundOrderLess(left, right *model.Inbound) bool {
	leftRanked := left.DisplayOrder > 0
	rightRanked := right.DisplayOrder > 0
	if leftRanked != rightRanked {
		return leftRanked
	}
	if leftRanked && left.DisplayOrder != right.DisplayOrder {
		return left.DisplayOrder < right.DisplayOrder
	}
	leftSub := left.SubSortIndex
	rightSub := right.SubSortIndex
	if leftSub != rightSub {
		return leftSub < rightSub
	}
	return left.Id < right.Id
}
