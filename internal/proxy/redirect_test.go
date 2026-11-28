package proxy

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// redirectChain builds the request/via pair net/http hands to CheckRedirect:
// via holds the requests already made, req is the outgoing hop.
func redirectChain(t *testing.T, made ...string) (*http.Request, []*http.Request) {
	t.Helper()
	via := make([]*http.Request, 0, len(made))
	for _, raw := range made {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		via = append(via, &http.Request{URL: u, Header: make(http.Header)})
	}
	if len(via) == 0 {
		t.Fatal("redirectChain needs at least one made request")
	}
	last := via[len(via)-1]
	req := &http.Request{URL: last.URL, Header: make(http.Header)}
	return req, via
}

func TestSafeRedirectPolicyRefusesUnsafeHops(t *testing.T) {
	tests := []struct {
		name  string
		made  []string
		next  string
		creds bool
	}{
		{
			name: "downgrades https to http",
			made: []string{"https://api.example.test/v1/chat/completions"},
			next: "http://api.example.test/v1/chat/completions",
		},
		{
			name: "carries userinfo",
			made: []string{"https://api.example.test/v1/chat/completions"},
			next: "https://user:pass@api.example.test/v1/chat/completions",
		},
		{
			name:  "moves a credential to another host",
			made:  []string{"https://api.example.test/v1/chat/completions"},
			next:  "https://attacker.example.org/v1/chat/completions",
			creds: true,
		},
		{
			name:  "moves a credential to another host on a later hop",
			made:  []string{"https://api.example.test/v1", "https://api.example.test/v1/chat"},
			next:  "https://attacker.example.org/v1/chat",
			creds: true,
		},
		{
			name: "uses a scheme that is not http or https",
			made: []string{"https://api.example.test/v1/chat/completions"},
			next: "ftp://api.example.test/v1/chat/completions",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, via := redirectChain(t, tt.made...)
			next, err := url.Parse(tt.next)
			if err != nil {
				t.Fatalf("parse next: %v", err)
			}
			req.URL = next
			if tt.creds {
				for _, r := range via {
					r.Header.Set("Authorization", "Bearer sk-test")
				}
				req.Header.Set("Authorization", "Bearer sk-test")
			}
			if err := SafeRedirectPolicy(req, via); err == nil {
				t.Fatalf("SafeRedirectPolicy allowed %s -> %s, want a refusal", tt.made[len(tt.made)-1], tt.next)
			}
		})
	}
}

func TestSafeRedirectPolicyAllowsSafeHops(t *testing.T) {
	tests := []struct {
		name  string
		made  []string
		next  string
		creds bool
	}{
		{
			name:  "upgrades the same host from http to https",
			made:  []string{"http://api.example.test/v1/chat/completions"},
			next:  "https://api.example.test/v1/chat/completions",
			creds: true,
		},
		{
			name:  "upgrades a host whose http side names a non-default port",
			made:  []string{"http://api.example.test:8080/v1/chat/completions"},
			next:  "https://api.example.test:8443/v1/chat/completions",
			creds: true,
		},
		{
			name:  "upgrades a host that names a port on the http side only",
			made:  []string{"http://api.example.test:8080/v1/chat/completions"},
			next:  "https://api.example.test/v1/chat/completions",
			creds: true,
		},
		{
			name:  "appends a trailing slash on the same host",
			made:  []string{"https://api.example.test/v1/chat/completions"},
			next:  "https://api.example.test/v1/chat/completions/",
			creds: true,
		},
		{
			name: "changes host without carrying a credential",
			made: []string{"https://api.example.test/v1/chat/completions"},
			next: "https://cdn.example.org/v1/chat/completions",
		},
		{
			name:  "ignores hostname case",
			made:  []string{"https://API.Example.Test/v1/chat/completions"},
			next:  "https://api.example.test/v1/chat/completions",
			creds: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, via := redirectChain(t, tt.made...)
			next, err := url.Parse(tt.next)
			if err != nil {
				t.Fatalf("parse next: %v", err)
			}
			req.URL = next
			// A credential on a same-host hop is the normal case: every
			// provider request carries one.
			if tt.creds {
				for _, r := range via {
					r.Header.Set("Authorization", "Bearer sk-test")
				}
				req.Header.Set("Authorization", "Bearer sk-test")
			}
			if err := SafeRedirectPolicy(req, via); err != nil {
				t.Fatalf("SafeRedirectPolicy refused a safe hop %s -> %s: %v", tt.made[len(tt.made)-1], tt.next, err)
			}
		})
	}
}

// TestSafeRedirectPolicyBoundsTheChain pins the boundary, not just the refusal:
// a chain of maxRedirectHops hops is followed and only the next one is refused,
// so the bound cannot silently cost the caller a hop.
func TestSafeRedirectPolicyBoundsTheChain(t *testing.T) {
	at := make([]string, maxRedirectHops)
	for i := range at {
		at[i] = "https://api.example.test/v1/chat/completions"
	}
	req, via := redirectChain(t, at...)
	if err := SafeRedirectPolicy(req, via); err != nil {
		t.Fatalf("SafeRedirectPolicy refused a %d-hop chain: %v", len(via), err)
	}
	past := append(append([]string{}, at...), "https://api.example.test/v1/chat/completions")
	req, via = redirectChain(t, past...)
	if err := SafeRedirectPolicy(req, via); err == nil {
		t.Fatalf("SafeRedirectPolicy allowed a %d-hop chain, want a refusal", len(via))
	}
}

// TestSafeRedirectPolicyBlocksCredentialHopEndToEnd proves the policy is wired
// into an *http.Client and stops the hop before it reaches the other host.
func TestSafeRedirectPolicyBlocksCredentialHopEndToEnd(t *testing.T) {
	var reached bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/v1/chat/completions", http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	client := &http.Client{CheckRedirect: SafeRedirectPolicy}
	req, err := http.NewRequest(http.MethodPost, source.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer sk-test")
	req.Header.Set("Content-Type", "application/json")

	if _, err := client.Do(req); err == nil {
		t.Fatal("client followed a credential-carrying redirect to another host, want an error")
	}
	if reached {
		t.Error("the redirect target received the request; the policy ran too late")
	}
}
