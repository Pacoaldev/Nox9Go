package executor

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	json "encoding/json/v2"

	"nox9go/proxy/internal/providers"
)

// A Cursor user API key (`crsr_…`, minted at cursor.com/dashboard/api) is not a
// Bearer credential api2.cursor.sh accepts; the cursor-agent CLI first POSTs it
// to /auth/exchange_user_api_key and receives a one-hour session JWT. This file
// owns that exchange and the per-key session cache, so every Run turn spends one
// exchange instead of one per request.

const (
	// cursorAPIKeyExchangePath is the RPC that swaps a user API key for a
	// session bearer token. api2 serves it; the Run RPC lives on agent.api5.
	cursorAPIKeyExchangePath = "/auth/exchange_user_api_key"

	// cursorAPIKeyExchangeURL is that path on the host the provider entry
	// carries.
	cursorAPIKeyExchangeURL = "https://api2.cursor.sh" + cursorAPIKeyExchangePath

	// cursorAPIKeyPrefixes are the key prefixes the exchange accepts.
	cursorAPIKeyPrefix  = "crsr_"
	cursorGrokKeyPrefix = "grok_"

	// cursorSessionTTL is how long an exchanged token is reused when it is not
	// a JWT carrying its own exp.
	cursorSessionTTL = 55 * time.Minute

	// cursorSessionSkew re-exchanges ahead of expiry, so a turn in flight does
	// not start with a token that dies mid-request.
	cursorSessionSkew = 5 * time.Minute

	// cursorExchangeTimeout bounds one exchange call. It is created from the
	// request context, so a client disconnect still cancels it.
	cursorExchangeTimeout = 15 * time.Second

	// cursorSessionLimit bounds the cache: one entry per API key seen. A client
	// supplies the key, so an unbounded map here is a memory leak.
	cursorSessionLimit = 64

	// cursorSessionSalt domain-separates the cache fingerprint from any other
	// hash of the same key.
	cursorSessionSalt = "cursor-session-cache"
)

// cursorSession is one exchanged bearer token and when it stops being usable.
type cursorSession struct {
	accessToken string
	expiresAt   time.Time
}

// cursorKeyRejectedError reports an exchange answer that says the API key itself
// is not accepted (401/403). The client sees a 401 naming the key, not the
// generic upstream failure a Run error becomes.
type cursorKeyRejectedError struct {
	status int
}

func (e *cursorKeyRejectedError) Error() string {
	return fmt.Sprintf("cursor: Cursor rejected the API key (exchange answered %d) — import a valid Cursor API key in the dashboard (Cursor → Import) and try again", e.status)
}

// cursorSessions is the per-key session cache. Both the map and its entries are
// guarded because concurrent turns share it.
var cursorSessions = struct {
	mu      sync.Mutex
	entries map[string]cursorSession
}{entries: map[string]cursorSession{}}

// cursorIsAPIKey reports whether a credential is a user API key that needs the
// exchange, rather than an OAuth session token that passes through untouched.
func cursorIsAPIKey(credential string) bool {
	token := strings.TrimSpace(credential)
	return strings.HasPrefix(token, cursorAPIKeyPrefix) || strings.HasPrefix(token, cursorGrokKeyPrefix)
}

// cursorExchangeEndpoint picks the exchange URL for a connection. The provider
// entry's base URL is api2, where the RPC lives; an override that names another
// host (a test server, a proxy, a self-hosted relay) is honoured instead.
func cursorExchangeEndpoint(cfg *providers.ProviderConfig) string {
	if cfg != nil {
		base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		if base != "" && !strings.Contains(base, cursorAPIBaseHost) {
			return base + cursorAPIKeyExchangePath
		}
	}
	return cursorAPIKeyExchangeURL
}

// cursorTokenExpiry reads the exp claim of an exchanged JWT so the cache stops
// trusting it before Cursor does. A token that is not a JWT falls back to the
// fixed session TTL.
func cursorTokenExpiry(token string) time.Time {
	fallback := time.Now().Add(cursorSessionTTL)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return fallback
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fallback
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp <= 0 {
		return fallback
	}
	return time.Unix(claims.Exp, 0)
}

// cursorExchange swaps one user API key for a session token.
func cursorExchange(ctx context.Context, client *http.Client, cfg *providers.ProviderConfig, apiKey string) (cursorSession, error) {
	ctx, cancel := context.WithTimeout(ctx, cursorExchangeTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		cursorExchangeEndpoint(cfg), strings.NewReader("{}"))
	if err != nil {
		return cursorSession{}, fmt.Errorf("cursor: API key exchange: %w", err)
	}
	request.Header.Set("authorization", "Bearer "+cursorCleanToken(strings.TrimSpace(apiKey)))
	request.Header.Set("content-type", "application/json")
	request.Header.Set("accept", "application/json")

	resp, err := client.Do(request)
	if err != nil {
		return cursorSession{}, fmt.Errorf("cursor: API key exchange: %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return cursorSession{}, &cursorKeyRejectedError{status: resp.StatusCode}
	case resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, cursorAgentResponseLimit))
		return cursorSession{}, fmt.Errorf("cursor: API key exchange failed with HTTP %d: %s",
			resp.StatusCode, cursorErrorSnippet(body))
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, cursorAgentResponseLimit+1))
	if err != nil {
		return cursorSession{}, fmt.Errorf("cursor: API key exchange: %w", err)
	}
	if len(body) > cursorAgentResponseLimit {
		return cursorSession{}, fmt.Errorf("cursor: API key exchange response exceeds %d bytes", cursorAgentResponseLimit)
	}
	var parsed struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return cursorSession{}, fmt.Errorf("cursor: API key exchange returned a non-JSON body: %w", err)
	}
	accessToken := strings.TrimSpace(parsed.AccessToken)
	if accessToken == "" {
		return cursorSession{}, errors.New("cursor: API key exchange returned no accessToken")
	}
	return cursorSession{accessToken: accessToken, expiresAt: cursorTokenExpiry(accessToken)}, nil
}

// cursorCachedSession returns a cached session that is still usable.
func cursorCachedSession(apiKey string) (cursorSession, bool) {
	key := cursorHashed64Hex(apiKey, cursorSessionSalt)
	cursorSessions.mu.Lock()
	defer cursorSessions.mu.Unlock()
	session, ok := cursorSessions.entries[key]
	if !ok {
		return cursorSession{}, false
	}
	if !time.Now().Add(cursorSessionSkew).Before(session.expiresAt) {
		delete(cursorSessions.entries, key)
		return cursorSession{}, false
	}
	return session, true
}

// cursorStoreSession caches an exchanged session, dropping expired entries and
// then one live entry when the cache is full.
func cursorStoreSession(apiKey string, session cursorSession) {
	key := cursorHashed64Hex(apiKey, cursorSessionSalt)
	cursorSessions.mu.Lock()
	defer cursorSessions.mu.Unlock()
	if len(cursorSessions.entries) >= cursorSessionLimit {
		now := time.Now()
		for entryKey, entry := range cursorSessions.entries {
			if !now.Before(entry.expiresAt) {
				delete(cursorSessions.entries, entryKey)
			}
		}
		for entryKey := range cursorSessions.entries {
			if len(cursorSessions.entries) < cursorSessionLimit {
				break
			}
			delete(cursorSessions.entries, entryKey)
		}
	}
	cursorSessions.entries[key] = session
}

// cursorInvalidateSession drops a cached session after Cursor rejected it, so
// the retry spends a fresh exchange instead of replaying the dead token.
func cursorInvalidateSession(apiKey string) {
	key := cursorHashed64Hex(apiKey, cursorSessionSalt)
	cursorSessions.mu.Lock()
	defer cursorSessions.mu.Unlock()
	delete(cursorSessions.entries, key)
}

// cursorBearer resolves the credential a Run turn carries. A user API key is
// exchanged (once per session); a session token passes through. The bool reports
// whether the token came from the exchange, which is what makes a Run 401
// retryable.
func cursorBearer(ctx context.Context, client *http.Client, cfg *providers.ProviderConfig, credential string) (string, bool, error) {
	if !cursorIsAPIKey(credential) {
		return credential, false, nil
	}
	if session, ok := cursorCachedSession(credential); ok {
		return session.accessToken, true, nil
	}
	session, err := cursorExchange(ctx, client, cfg, credential)
	if err != nil {
		return "", false, err
	}
	cursorStoreSession(credential, session)
	return session.accessToken, true, nil
}

// cursorPostTurn opens one Run turn with the resolved bearer. A session token the
// exchange minted and Run then rejects with 401 is dropped and re-exchanged
// exactly once; a second 401 is the answer, never another retry.
func cursorPostTurn(ctx context.Context, client *http.Client, cfg *providers.ProviderConfig, credential, model, prompt string) (*cursorTurn, error) {
	bearer, exchanged, err := cursorBearer(ctx, client, cfg, credential)
	if err != nil {
		return nil, err
	}
	turn, err := cursorOpenTurn(ctx, client, cursorEndpoint(cfg), bearer, model, prompt)
	if err != nil || !exchanged || turn.resp.StatusCode != http.StatusUnauthorized {
		return turn, err
	}
	turn.close()
	cursorInvalidateSession(credential)
	bearer, _, err = cursorBearer(ctx, client, cfg, credential)
	if err != nil {
		return nil, err
	}
	return cursorOpenTurn(ctx, client, cursorEndpoint(cfg), bearer, model, prompt)
}
