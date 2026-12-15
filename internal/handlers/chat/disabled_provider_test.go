package chat

import (
	"strings"
	"testing"

	"nox9go/proxy/internal/db"
)

// A request naming a disabled provider must fail at resolution and never reach
// the connection picker, whatever spelling of the provider it uses.
func TestResolveModel_DisabledProviderRejected(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	handler := NewChatHandler(db.NewRepo(database))

	for _, target := range []string{
		"antigravity/gemini-3.8-flash",
		"ag/gemini-3.8-flash",
		"antigravity",
		"ag",
	} {
		t.Run(target, func(t *testing.T) {
			info, err := handler.resolveModel(target)
			if err == nil {
				t.Fatalf("resolveModel(%q) = %+v, want an error", target, info)
			}
			if !strings.Contains(err.Error(), "disabled") {
				t.Errorf("error %q does not say the provider is disabled", err)
			}
		})
	}
}

// A healthy provider keeps resolving, so the refusal is scoped to the disabled
// entry and not to provider-prefixed models in general.
func TestResolveModel_EnabledProviderStillResolves(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	handler := NewChatHandler(db.NewRepo(database))

	info, err := handler.resolveModel("deepseek/deepseek-chat")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.Provider != "deepseek" || info.Model != "deepseek-chat" {
		t.Errorf("unexpected resolution: %+v", info)
	}
}

// The published catalog must not offer the disabled provider under either its
// canonical id or its alias.
func TestHiddenProvider_Disabled(t *testing.T) {
	cases := []struct {
		id   string
		want bool
	}{
		{"antigravity", true},
		{"ag", true},
		{"openai", false},
		{"deepseek", false},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			if got := hiddenProvider(tc.id); got != tc.want {
				t.Errorf("hiddenProvider(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}

// Connection selection is the choke point every dispatch path shares, so a
// disabled provider must be refused here even when a stored connection exists.
func TestGetBestConnection_DisabledProviderRefused(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	if err := repo.CreateProviderConnectionFull("ag-conn", "antigravity", "oauth", "Antigravity", nil, `{}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	handler := NewChatHandler(repo)

	for _, provider := range []string{"antigravity", "ag"} {
		t.Run(provider, func(t *testing.T) {
			conn, data, err := handler.GetBestConnection(provider, "", nil, "")
			if err == nil {
				t.Fatalf("GetBestConnection(%q) = %+v, want an error", provider, conn)
			}
			if conn != nil || data != nil {
				t.Errorf("refused provider still returned credentials: %+v", conn)
			}
			if !strings.Contains(err.Error(), "disabled") {
				t.Errorf("error %q does not say the provider is disabled", err)
			}
		})
	}
}
