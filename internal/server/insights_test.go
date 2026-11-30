package server

import (
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAlertsExportAndStats(t *testing.T) {
	ts, token := setup(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)

	// Validation.
	admin.do("POST", "/api/v1/alerts", map[string]any{"name": "x", "config": map[string]any{}}, 400)
	admin.do("POST", "/api/v1/alerts", map[string]any{"name": "x", "config": map[string]any{"recipients": []string{"not an address"}}}, 400)

	rule := admin.do("POST", "/api/v1/alerts", map[string]any{"name": "Contracts", "enabled": true, "config": map[string]any{
		"paths": []string{"/Contracts"}, "actions": []string{"upload", "delete"}, "recipients": []string{"ops@example.com, sec@example.com"}, "windowMinutes": 5,
	}}, 201)
	cfg := rule["config"].(map[string]any)
	if len(cfg["recipients"].([]any)) != 2 || rule["enabled"] != true {
		t.Fatalf("rule: %v", rule)
	}
	id := rule["id"].(string)
	admin.do("PUT", "/api/v1/alerts/"+id, map[string]any{"name": "Contracts folder", "enabled": false, "config": cfg}, 200)
	list := admin.do("GET", "/api/v1/alerts", nil, 200)
	rules := list["rules"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["name"] != "Contracts folder" || list["mailEnabled"] != false {
		t.Fatalf("list: %v", list)
	}

	// Test mail goes through the configured SMTP server.
	smtp := startSMTP(t)
	_, port, _ := net.SplitHostPort(smtp.ln.Addr().String())
	p, _ := strconv.Atoi(port)
	admin.do("PUT", "/api/v1/settings/mail", map[string]any{
		"enabled": true, "host": "127.0.0.1", "port": p, "security": "none", "auth": "none",
		"fromAddress": "files@example.com", "language": "en", "branding": map[string]any{"orgName": "Acme"},
	}, 200)
	res := admin.do("POST", "/api/v1/alerts/test", map[string]any{"name": "Contracts folder", "config": cfg}, 200)
	if res["ok"] != true {
		t.Fatalf("test alert: %v", res)
	}
	if m := smtp.last(t); !strings.Contains(m, "ops@example.com") || !strings.Contains(m, "Contracts") {
		t.Fatalf("alert mail: %s", m)
	}
	admin.do("DELETE", "/api/v1/alerts/"+id, nil, 200)
	admin.do("DELETE", "/api/v1/alerts/"+id, nil, 404)

	// Export: the admin actions above are in the log.
	waitFor(t, func() bool {
		body, _ := admin.get("/api/v1/activity?action=alert_created", 200)
		return strings.Contains(string(body), "alert_created")
	})
	body, h := admin.get("/api/v1/activity/export?format=csv&q=contracts", 200)
	if !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || !strings.Contains(string(body), "time,user,protocol,action") || !strings.Contains(string(body), "alert_created") {
		t.Fatalf("csv: %s", body)
	}
	if strings.Contains(string(body), "mail_settings_changed") {
		t.Fatal("csv ignores the search filter")
	}
	body, _ = admin.get("/api/v1/activity/export?format=json&action=alert_deleted", 200)
	var events []map[string]any
	if err := json.Unmarshal(body, &events); err != nil || len(events) != 1 || events[0]["action"] != "alert_deleted" {
		t.Fatalf("json export: %v %s", err, body)
	}

	// Statistics.
	st := admin.do("GET", "/api/v1/stats?range=7d", nil, 200)
	series := st["traffic"].(map[string]any)["series"].([]any)
	if st["range"] != "7d" || len(series) < 168 || st["live"] == nil || st["storage"].(map[string]any)["database"].(map[string]any)["size"].(float64) <= 0 {
		t.Fatalf("stats: range %v, %d points", st["range"], len(series))
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ok() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}
