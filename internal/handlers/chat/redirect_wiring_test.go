package chat

import (
	"testing"
)

// TestChatClientCarriesRedirectPolicy pins the wiring, not the policy: the
// policy itself is tested in internal/proxy/redirect_test.go. A nil
// CheckRedirect here means net/http's default follows an https -> http
// downgrade and hands the provider credential to a subdomain or another port.
func TestChatClientCarriesRedirectPolicy(t *testing.T) {
	h := NewChatHandler(nil)
	if h.Client == nil {
		t.Fatal("NewChatHandler left Client nil")
	}
	if h.Client.CheckRedirect == nil {
		t.Fatal("Client.CheckRedirect is nil; the inference client would follow any redirect with the provider credential")
	}
}
