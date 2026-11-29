package dashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"nox9go/proxy/internal/auth"
	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/handlerutil"
)

// maxDeviceTokenName bounds the operator-supplied label. It is shown in the
// dashboard list and nothing else, so a sentence is plenty.
const maxDeviceTokenName = 64

// maxDeviceTokenBody bounds the pairing request. These payloads are one short
// name, and an unbounded read of a client-supplied body is a memory problem on
// the hardware this gateway targets.
const maxDeviceTokenBody = 4 << 10

// HandleGetDeviceTokens handles GET /api/device-tokens: the paired devices the
// operator can revoke. It never returns a token or its hash — a credential is
// shown once, when it is created.
func (h *DashboardHandler) HandleGetDeviceTokens(w http.ResponseWriter, r *http.Request) {
	if h.Repo == nil {
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "database repo unavailable")
		return
	}
	tokens, err := h.Repo.ListDeviceTokens()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to list device tokens: "+err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

// HandleCreateDeviceToken handles POST /api/device-tokens: it pairs a device and
// returns the token once. The response is the only place the value exists
// outside the phone, so the operator copies it from the authenticated page.
func (h *DashboardHandler) HandleCreateDeviceToken(w http.ResponseWriter, r *http.Request) {
	if h.Repo == nil {
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "database repo unavailable")
		return
	}
	var request struct {
		Name string `json:"name"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxDeviceTokenBody))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := json.Unmarshal(body, &request); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(request.Name)
	if name == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "a device name is required")
		return
	}
	if len(name) > maxDeviceTokenName {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "the device name is too long")
		return
	}
	id, token, err := auth.NewDeviceToken()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to create device token")
		return
	}
	record := db.DeviceToken{ID: id, Name: name, CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := h.Repo.SaveDeviceToken(record, auth.HashDeviceToken(token)); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to store device token: "+err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusCreated, struct {
		db.DeviceToken
		Token string `json:"token"`
	}{DeviceToken: record, Token: token})
}

// HandleDeleteDeviceToken handles DELETE /api/device-tokens/{id}: revoking one
// device. The next request carrying that token answers 401, because validation
// reads the store every time instead of caching the credential in memory.
func (h *DashboardHandler) HandleDeleteDeviceToken(w http.ResponseWriter, r *http.Request) {
	if h.Repo == nil {
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "database repo unavailable")
		return
	}
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "a device id is required")
		return
	}
	if err := h.Repo.DeleteDeviceToken(id); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to revoke device token: "+err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
