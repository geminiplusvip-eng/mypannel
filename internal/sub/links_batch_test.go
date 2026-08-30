package sub

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"gorm.io/gorm"
)

func TestSubLinksForClientsLargeBatchUsesBoundedQueries(t *testing.T) {
	initSubDB(t)
	db := database.GetDB()

	const (
		clientCount  = 90
		inboundCount = 11
	)
	items := make([]service.SubLinkBatchItem, 0, clientCount*inboundCount)
	for inboundIndex := 0; inboundIndex < inboundCount; inboundIndex++ {
		clients := make([]model.Client, 0, clientCount)
		for sequence := 11; sequence <= 100; sequence++ {
			displayEmail := fmt.Sprintf("test-%d", sequence)
			email := displayEmail
			if inboundIndex > 0 {
				email = fmt.Sprintf("_hid_%d_%d", sequence, inboundIndex)
			}
			clients = append(clients, model.Client{
				ID:     fmt.Sprintf("%08d-0000-4000-8000-%012d", inboundIndex+1, sequence),
				Email:  email,
				SubID:  fmt.Sprintf("sub-%d", sequence),
				Enable: true,
			})
		}
		settings, err := json.Marshal(map[string]any{
			"clients":    clients,
			"decryption": "none",
		})
		if err != nil {
			t.Fatal(err)
		}
		inbound := &model.Inbound{
			UserId:         1,
			Tag:            fmt.Sprintf("batch-vless-%d", inboundIndex+1),
			Remark:         fmt.Sprintf("Batch server %d", inboundIndex+1),
			Enable:         true,
			Listen:         fmt.Sprintf("203.0.113.%d", inboundIndex+1),
			Port:           443 + inboundIndex,
			Protocol:       model.VLESS,
			Settings:       string(settings),
			StreamSettings: `{"network":"tcp","security":"none","tcpSettings":{"header":{"type":"none"}}}`,
		}
		if err := db.Create(inbound).Error; err != nil {
			t.Fatal(err)
		}
		for _, client := range clients {
			items = append(items, service.SubLinkBatchItem{
				Key:          client.SubID,
				Email:        client.Email,
				DisplayEmail: fmt.Sprintf("test-%s", strings.TrimPrefix(client.SubID, "sub-")),
				Inbound:      inbound,
			})
		}
	}

	queryCount := 0
	callbackName := "test:count-large-batch-link-queries"
	if err := db.Callback().Query().Before("gorm:query").Register(callbackName, func(*gorm.DB) {
		queryCount++
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	results := NewLinkProvider().SubLinksForClients("panel.example.com", items)
	if len(results) != clientCount {
		t.Fatalf("got %d logical results, want %d", len(results), clientCount)
	}
	for sequence := 11; sequence <= 100; sequence++ {
		key := fmt.Sprintf("sub-%d", sequence)
		displayEmail := fmt.Sprintf("test-%d", sequence)
		result := results[key]
		if result.Warning != "" {
			t.Fatalf("%s warning = %q", key, result.Warning)
		}
		if len(result.Links) != inboundCount {
			t.Fatalf("%s has %d links, want %d", key, len(result.Links), inboundCount)
		}
		for _, link := range result.Links {
			if !strings.Contains(link, displayEmail) {
				t.Fatalf("%s link does not contain display email %q: %s", key, displayEmail, link)
			}
		}
	}
	if queryCount > 40 {
		t.Fatalf("large batch executed %d DB queries, want at most 40", queryCount)
	}
}
