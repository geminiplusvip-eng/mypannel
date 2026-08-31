package service

import (
	"fmt"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"gorm.io/gorm"
)

// ReorderInbounds persists a complete, user-scoped permutation. It updates the
// independent display order and mirrors it to the legacy subscription order so
// older consumers remain consistent. No Xray runtime field is changed, so the
// operation never restarts Xray or disconnects clients.
func (s *InboundService) ReorderInbounds(userID int, ids []int) error {
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var current []int
		if err := database.OrderInbounds(
			tx.Model(&model.Inbound{}).Where("user_id = ?", userID),
		).Pluck("id", &current).Error; err != nil {
			return err
		}
		if len(ids) != len(current) {
			return fmt.Errorf("inbound order must contain all %d inbound ids", len(current))
		}

		allowed := make(map[int]struct{}, len(current))
		for _, id := range current {
			allowed[id] = struct{}{}
		}
		seen := make(map[int]struct{}, len(ids))
		for _, id := range ids {
			if _, ok := allowed[id]; !ok {
				return fmt.Errorf("inbound %d does not belong to the current user", id)
			}
			if _, duplicate := seen[id]; duplicate {
				return fmt.Errorf("inbound %d appears more than once", id)
			}
			seen[id] = struct{}{}
		}

		for index, id := range ids {
			position := index + 1
			result := tx.Model(&model.Inbound{}).
				Where("user_id = ? AND id = ?", userID, id).
				Updates(map[string]any{
					"display_order":  position,
					"sub_sort_index": position,
				})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("inbound %d changed while reordering", id)
			}
		}
		return nil
	})
}
