package dashboard

import (
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBlockedIPs_BlockListAndUnblock(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo, nil)

	// Ban one address.
	req := httptest.NewRequest(http.MethodPost, "/api/blocked-ips",
		strings.NewReader(`{"ip":"2001:DB8:0:0:0:0:0:1","country":"NL","reason":"scraper"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.HandleBlockIP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if created["ip"] != "2001:db8::1" {
		t.Errorf("stored ip = %v, want the canonical 2001:db8::1", created["ip"])
	}

	// The list carries it.
	rec = httptest.NewRecorder()
	h.HandleGetBlockedIPs(rec, httptest.NewRequest(http.MethodGet, "/api/blocked-ips", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from the list, got %d: %s", rec.Code, rec.Body.String())
	}
	var listed []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("parse list: %v", err)
	}
	if len(listed) != 1 || listed[0]["ip"] != "2001:db8::1" {
		t.Fatalf("expected the banned address in the list, got %v", listed)
	}

	// Lifting the ban leaves nothing behind.
	rec = httptest.NewRecorder()
	h.HandleUnblockIP(rec, httptest.NewRequest(http.MethodDelete, "/api/blocked-ips?ip=2001:db8::1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from unblock, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.HandleGetBlockedIPs(rec, httptest.NewRequest(http.MethodGet, "/api/blocked-ips", nil))
	var after []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &after); err != nil {
		t.Fatalf("parse list: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("expected an empty list after unblock, got %v", after)
	}
}

func TestBlockedIPs_RejectsBadInput(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo, nil)

	tests := []struct {
		name   string
		method string
		target string
		body   string
	}{
		{name: "missing address", method: http.MethodPost, target: "/api/blocked-ips", body: `{"country":"NL"}`},
		{name: "address is not an IP", method: http.MethodPost, target: "/api/blocked-ips", body: `{"ip":"example.com"}`},
		{name: "body is not JSON", method: http.MethodPost, target: "/api/blocked-ips", body: `{`},
		{name: "unblock without an address", method: http.MethodDelete, target: "/api/blocked-ips"},
		{name: "unblock of a value that is not an IP", method: http.MethodDelete, target: "/api/blocked-ips?ip=nope"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			if tt.method == http.MethodDelete {
				h.HandleUnblockIP(rec, req)
			} else {
				h.HandleBlockIP(rec, req)
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}

	entries, err := repo.ListBlockedIPs()
	if err != nil {
		t.Fatalf("ListBlockedIPs: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("a rejected request wrote %d rows: %+v", len(entries), entries)
	}
}
