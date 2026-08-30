package sub

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

type LinkProvider struct {
	settingService service.SettingService
}

func NewLinkProvider() *LinkProvider {
	return &LinkProvider{}
}

func (p *LinkProvider) build(host string) *SubService {
	remarkTemplate, _ := p.settingService.GetRemarkTemplate()
	svc := NewSubService(remarkTemplate)
	svc.PrepareForRequest(host)
	return svc
}

func (p *LinkProvider) SubLinksForSubId(host, subId string) ([]string, error) {
	svc := p.build(host)
	links, _, _, _, err := svc.GetSubs(subId, host)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(links))
	for _, l := range links {
		out = append(out, splitLinkLines(l)...)
	}
	return out, nil
}

// SubLinksForClients renders a large logical-client batch without running the
// full subscription lookup once per client. Shared settings, nodes, inbounds,
// hosts and fallback projection are prepared once per request/inbound; only
// the tiny per-client credential payload changes in the inner loop.
func (p *LinkProvider) SubLinksForClients(host string, items []service.SubLinkBatchItem) map[string]service.SubLinkBatchResult {
	results := make(map[string]service.SubLinkBatchResult)
	if len(items) == 0 {
		return results
	}

	svc := p.build(host)
	if svc.displayEmailCache == nil {
		svc.displayEmailCache = make(map[string]string, len(items))
	}
	if svc.statsByEmail == nil {
		svc.statsByEmail = make(map[string]xray.ClientTraffic, len(items))
	}
	// A templated remark always asks statsForClient for its context, even when
	// the template ultimately renders no traffic token. Load every existing
	// traffic row up front so a missing row does not trigger one fallback query
	// per generated link.
	emails := make([]string, 0, len(items))
	seenEmail := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.Email == "" {
			continue
		}
		if _, seen := seenEmail[item.Email]; seen {
			continue
		}
		seenEmail[item.Email] = struct{}{}
		emails = append(emails, item.Email)
	}
	const statsChunkSize = 400
	for start := 0; start < len(emails); start += statsChunkSize {
		end := min(start+statsChunkSize, len(emails))
		var rows []xray.ClientTraffic
		if err := database.GetDB().Where("email IN ?", emails[start:end]).Find(&rows).Error; err != nil {
			continue
		}
		for _, row := range rows {
			svc.statsByEmail[row.Email] = row
		}
	}

	type inboundBatch struct {
		inbound *model.Inbound
		items   []service.SubLinkBatchItem
	}
	byInbound := make(map[int]*inboundBatch)
	order := make([]int, 0)
	for _, item := range items {
		if item.Key == "" || item.Email == "" || item.Inbound == nil {
			continue
		}
		if _, ok := results[item.Key]; !ok {
			results[item.Key] = service.SubLinkBatchResult{Links: []string{}}
		}
		displayEmail := strings.TrimSpace(item.DisplayEmail)
		if displayEmail == "" {
			displayEmail = item.Email
		}
		svc.displayEmailCache[item.Email] = displayEmail

		batch, ok := byInbound[item.Inbound.Id]
		if !ok {
			batch = &inboundBatch{inbound: item.Inbound}
			byInbound[item.Inbound.Id] = batch
			order = append(order, item.Inbound.Id)
		}
		batch.items = append(batch.items, item)
	}

	for _, inboundID := range order {
		batch := byInbound[inboundID]
		inbound := *batch.inbound
		svc.projectThroughFallbackMaster(&inbound)
		hostEndpoints := svc.hostEndpoints(&inbound, "raw")

		clients, err := svc.inboundService.GetClients(&inbound)
		if err != nil {
			for _, item := range batch.items {
				result := results[item.Key]
				result.Warning = err.Error()
				results[item.Key] = result
			}
			continue
		}
		clientsByEmail := make(map[string]model.Client, len(clients))
		for _, client := range clients {
			clientsByEmail[client.Email] = client
		}

		var baseSettings map[string]any
		if err := json.Unmarshal([]byte(inbound.Settings), &baseSettings); err != nil {
			for _, item := range batch.items {
				result := results[item.Key]
				result.Warning = err.Error()
				results[item.Key] = result
			}
			continue
		}

		for _, item := range batch.items {
			client, ok := clientsByEmail[item.Email]
			if !ok {
				result := results[item.Key]
				result.Warning = fmt.Sprintf("client %s is missing from inbound %d", item.Email, inbound.Id)
				results[item.Key] = result
				continue
			}
			if _, hasStats := svc.statsByEmail[item.Email]; !hasStats {
				svc.statsByEmail[item.Email] = xray.ClientTraffic{
					Email:      item.Email,
					Enable:     client.Enable,
					ExpiryTime: client.ExpiryTime,
					Total:      client.TotalGB,
				}
			}

			settings := make(map[string]any, len(baseSettings))
			for key, value := range baseSettings {
				settings[key] = value
			}
			settings["clients"] = []model.Client{client}
			encoded, err := json.Marshal(settings)
			if err != nil {
				result := results[item.Key]
				result.Warning = err.Error()
				results[item.Key] = result
				continue
			}

			clientInbound := inbound
			clientInbound.Settings = string(encoded)
			var raw string
			if len(hostEndpoints) > 0 {
				raw = svc.linkFromHosts(&clientInbound, client, hostEndpoints)
			} else {
				raw = svc.GetLink(&clientInbound, client.Email)
			}
			result := results[item.Key]
			result.Links = append(result.Links, splitLinkLines(raw)...)
			results[item.Key] = result
		}
	}

	return results
}

func (p *LinkProvider) LinksForClient(host string, inbound *model.Inbound, email string) []string {
	svc := p.build(host)
	svc.projectThroughFallbackMaster(inbound)
	return splitLinkLines(svc.GetLink(inbound, email))
}

func (p *LinkProvider) LinksForInbounds(host string, inbounds []*model.Inbound) []string {
	svc := p.build(host)
	var out []string
	for _, inbound := range inbounds {
		out = append(out, svc.inboundLinks(inbound)...)
	}
	return out
}

func splitLinkLines(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
