package service

import (
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"

	"gorm.io/gorm"
)

// ResetTrafficByEmail resets usage for the given email AND, when it is a
// visible client with hidden per-inbound siblings (see
// ClientService.Create), for every hidden identity sharing its SubID. The
// combined-quota enforcement in disableInvalidClients sums the WHOLE group's
// usage against the visible row's limit — resetting only the visible row's
// own email would leave the hidden siblings' usage in place, so the group
// would still read as depleted and get disabled again on the very next
// traffic poll.
func (s *ClientService) ResetTrafficByEmail(inboundSvc *InboundService, email string) (bool, error) {
	if email == "" {
		return false, common.NewError("client email is required")
	}
	rec, err := s.GetRecordByEmail(nil, email)
	if err != nil {
		return false, err
	}

	needRestart := false
	if !rec.Enable {
		updated := rec.ToClient()
		updated.Enable = true
		nr, uErr := s.Update(inboundSvc, rec.Id, *updated)
		if uErr != nil {
			logger.Warning("Failed to auto-enable client during traffic reset:", uErr)
		}
		if nr {
			needRestart = true
		}
	}

	groupEmails, gErr := s.hiddenSiblingEmails(rec)
	if gErr != nil {
		return needRestart, gErr
	}
	targets := append([]string{rec.Email}, groupEmails...)

	for _, target := range targets {
		targetRec, rErr := s.GetRecordByEmail(nil, target)
		if rErr != nil {
			continue
		}
		inboundIds, iErr := s.GetInboundIdsForRecord(targetRec.Id)
		if iErr != nil {
			return needRestart, iErr
		}
		if len(inboundIds) == 0 {
			if rErr := inboundSvc.ResetClientTrafficByEmail(target); rErr != nil {
				return needRestart, rErr
			}
			continue
		}
		for _, ibId := range inboundIds {
			nr, rErr := inboundSvc.ResetClientTraffic(ibId, target)
			if rErr != nil {
				return needRestart, rErr
			}
			if nr {
				needRestart = true
			}
		}
	}
	return needRestart, nil
}

// hiddenSiblingEmails returns the emails of every hidden ClientRecord (see
// model.ClientRecord.Hidden) sharing rec's SubID — empty when rec itself is
// hidden (a hidden row has no siblings of its own to fan out to) or when no
// other row shares the SubID (the common single-inbound case).
func (s *ClientService) hiddenSiblingEmails(rec *model.ClientRecord) ([]string, error) {
	if rec.Hidden || rec.SubID == "" {
		return nil, nil
	}
	var emails []string
	if err := database.GetDB().Model(&model.ClientRecord{}).
		Where("sub_id = ? AND hidden = ? AND id <> ?", rec.SubID, true, rec.Id).
		Pluck("email", &emails).Error; err != nil {
		return nil, err
	}
	return emails, nil
}

func (s *ClientService) BulkResetTraffic(inboundSvc *InboundService, emails []string) (int, error) {
	if len(emails) == 0 {
		return 0, nil
	}
	seen := map[string]struct{}{}
	cleanEmails := make([]string, 0, len(emails))
	for _, e := range emails {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if _, ok := seen[e]; ok {
			continue
		}
		seen[e] = struct{}{}
		cleanEmails = append(cleanEmails, e)
	}
	if len(cleanEmails) == 0 {
		return 0, nil
	}

	// Fan each visible email out to its hidden per-inbound siblings (see
	// ClientService.Create / ResetTrafficByEmail) so a multi-inbound
	// client's whole group is reset, not just the row the caller named.
	for _, e := range cleanEmails {
		rec, err := s.GetRecordByEmail(nil, e)
		if err != nil {
			continue
		}
		if !rec.Enable {
			updated := rec.ToClient()
			updated.Enable = true
			_, _ = s.Update(inboundSvc, rec.Id, *updated)
		}
		siblings, sErr := s.hiddenSiblingEmails(rec)
		if sErr != nil {
			return 0, sErr
		}
		for _, sib := range siblings {
			if _, dup := seen[sib]; dup {
				continue
			}
			seen[sib] = struct{}{}
			cleanEmails = append(cleanEmails, sib)
		}
	}

	affected := 0
	err := submitTrafficWrite(func() error {
		db := database.GetDB()
		return db.Transaction(func(tx *gorm.DB) error {
			for _, batch := range chunkStrings(cleanEmails, sqlInChunk) {
				res := tx.Model(xray.ClientTraffic{}).
					Where("email IN ?", batch).
					Updates(map[string]any{"enable": true, "up": 0, "down": 0})
				if res.Error != nil {
					return res.Error
				}
				affected += int(res.RowsAffected)
			}
			if err := clearGlobalTraffic(tx, cleanEmails...); err != nil {
				return err
			}
			for _, batch := range chunkStrings(cleanEmails, sqlInChunk) {
				if err := tx.Where("email IN ?", batch).Delete(&model.NodeClientTraffic{}).Error; err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		return 0, err
	}
	return affected, nil
}

func (s *ClientService) ResetAllClientTraffics(inboundSvc *InboundService, id int) error {
	return submitTrafficWrite(func() error {
		return s.resetAllClientTrafficsLocked(id)
	})
}

func (s *ClientService) resetAllClientTrafficsLocked(id int) error {
	db := database.GetDB()
	now := time.Now().Unix() * 1000

	if err := db.Transaction(func(tx *gorm.DB) error {
		// client_traffics.inbound_id is stale: it reflects the inbound the row was
		// first inserted under and is never refreshed. Use the client_inbounds join
		// as the authoritative source for which emails belong to a given inbound.
		var resetEmails []string
		if id == -1 {
			if err := tx.Model(xray.ClientTraffic{}).Pluck("email", &resetEmails).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Table("client_inbounds ci").
				Select("c.email").
				Joins("JOIN clients c ON c.id = ci.client_id").
				Where("ci.inbound_id = ?", id).
				Pluck("c.email", &resetEmails).Error; err != nil {
				return err
			}
		}
		if len(resetEmails) == 0 {
			return nil
		}

		result := tx.Model(xray.ClientTraffic{}).
			Where("email IN ?", resetEmails).
			Updates(map[string]any{"enable": true, "up": 0, "down": 0})

		if result.Error != nil {
			return result.Error
		}

		if err := clearGlobalTraffic(tx, resetEmails...); err != nil {
			return err
		}

		for _, batch := range chunkStrings(resetEmails, sqlInChunk) {
			if err := tx.Where("email IN ?", batch).Delete(&model.NodeClientTraffic{}).Error; err != nil {
				return err
			}
		}

		inboundWhereText := "id "
		if id == -1 {
			inboundWhereText += " > ?"
		} else {
			inboundWhereText += " = ?"
		}

		result = tx.Model(model.Inbound{}).
			Where(inboundWhereText, id).
			Update("last_traffic_reset_time", now)

		return result.Error
	}); err != nil {
		return err
	}
	return nil
}

func (s *ClientService) ResetAllTraffics() (bool, error) {
	db := database.GetDB()
	res := db.Model(&xray.ClientTraffic{}).
		Where("1 = 1").
		Updates(map[string]any{"up": 0, "down": 0})
	if res.Error != nil {
		return false, res.Error
	}
	if err := db.Where("1 = 1").Delete(&model.ClientGlobalTraffic{}).Error; err != nil {
		return false, err
	}
	return res.RowsAffected > 0, nil
}
