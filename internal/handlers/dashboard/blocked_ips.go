package dashboard

import (
	json "encoding/json/v2"
	"io"
	"net/http"
	"strings"

	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/handlerutil"
)

// HandleGetBlockedIPs handles GET /api/blocked-ips.
func (h *DashboardHandler) HandleGetBlockedIPs(w http.ResponseWriter, r *http.Request) {
	entries, err := h.Repo.ListBlockedIPs()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, entries)
}

// HandleBlockIP handles POST /api/blocked-ips. The address is the only required
// field; country and reason are what an operator later reads to remember why it
// was banned.
func (h *DashboardHandler) HandleBlockIP(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	var body struct {
		IP      string `json:"ip"`
		Country string `json:"country"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(body.IP) == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "ip is required")
		return
	}
	if _, err := db.CanonicalIP(body.IP); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	entry, err := h.Repo.BlockIP(body.IP, body.Country, body.Reason)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, entry)
}

// HandleUnblockIP handles DELETE /api/blocked-ips?ip=…
//
// The address travels in the query string rather than the path: an IPv6 address
// carries colons, and a path segment holding them is one router parsing rule away
// from a ban nobody can lift.
func (h *DashboardHandler) HandleUnblockIP(w http.ResponseWriter, r *http.Request) {
	ip := strings.TrimSpace(r.URL.Query().Get("ip"))
	if ip == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "ip query parameter is required")
		return
	}
	if _, err := db.CanonicalIP(ip); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.Repo.UnblockIP(ip); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
