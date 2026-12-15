package media

import (
	"testing"

	"nox9go/proxy/internal/providers"
)

// skipIfProviderDisabled skips a test whose subject is a provider the registry
// marks Disabled. Its lane cannot be reached through the gateway while the flag
// is set, and re-enabling the provider re-enables the coverage with no other
// change.
func skipIfProviderDisabled(t *testing.T, provider string) {
	t.Helper()
	if providers.IsDisabled(provider) {
		t.Skipf("%s is disabled in the provider registry (providers.Disabled); its lane is unreachable", provider)
	}
}
