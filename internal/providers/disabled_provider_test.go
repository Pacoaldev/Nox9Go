package providers

import "testing"

// Antigravity accounts are being banned upstream, so the gateway refuses to
// carry its traffic: the registry entry must be marked disabled and every
// spelling of the provider must answer that to the callers that ask.
func TestIsDisabled(t *testing.T) {
	if !KnownProviders["antigravity"].Disabled {
		t.Fatal("registry entry for antigravity is not marked Disabled")
	}
	cases := []struct {
		id   string
		want bool
	}{
		{"antigravity", true},
		{"ag", true},
		{"openai", false},
		{"gemini", false},
		{"", false},
		{"not-a-provider", false},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			if got := IsDisabled(tc.id); got != tc.want {
				t.Errorf("IsDisabled(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}
