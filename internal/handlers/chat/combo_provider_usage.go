package chat

import (
	"context"
	"strings"
	"time"

	"nox9go/proxy/internal/log"
	"nox9go/proxy/internal/models"
	"nox9go/proxy/internal/routing"
)

const lkgpUsageWindow = time.Hour

// orderComboByProviderUsage reorders combo members by ascending provider
// usage-row count over the prior hour. A failed read keeps the stored order
// and logs a warning, because usage is a preference and never a reason to
// fail the request.
func (h *ChatHandler) orderComboByProviderUsage(ctx context.Context, models []string) []string {
	if h.Repo == nil {
		return routing.LKGP(models, h.comboEntryProvider, nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	since := time.Now().UTC().Add(-lkgpUsageWindow).Format(time.RFC3339)
	counts, err := h.Repo.ProviderUsageCounts(ctx, since)
	if err != nil {
		log.Warn("combo", "lkgp provider usage read failed; keeping stored order", "error", err)
		return routing.LKGP(models, h.comboEntryProvider, nil)
	}
	return routing.LKGP(models, h.comboEntryProvider, counts)
}

// comboEntryProvider resolves a "provider/model" entry's provider the same way
// the dispatch path does: custom provider-node prefix first, then the provider
// alias table.
func (h *ChatHandler) comboEntryProvider(entry string) string {
	prefix, _, hasSlash := strings.Cut(entry, "/")
	if !hasSlash {
		return resolveProviderAlias(entry)
	}
	provider := resolveProviderAlias(prefix)
	if h.Repo == nil {
		return provider
	}
	if node, _, err := h.Repo.GetProviderNodeByPrefix(prefix); err == nil && node != nil {
		return node.ID
	}
	if provider != prefix {
		if node, _, err := h.Repo.GetProviderNodeByPrefix(provider); err == nil && node != nil {
			return node.ID
		}
	}
	return provider
}

// quotaStateForEntry resolves cached quota telemetry for a combo entry's
// provider, reusing comboEntryProvider for provider-prefix resolution. A
// provider that exposes no quota telemetry, an empty cache, or a failed
// connection read returns neutral (ok=false): quota is a preference, never
// invented and never a reason to fail the request.
func (h *ChatHandler) quotaStateForEntry(entry string) (routing.QuotaState, bool) {
	provider := h.comboEntryProvider(entry)
	if h.Repo == nil {
		return routing.QuotaState{}, false
	}
	if provider != "codex" && provider != "antigravity" {
		return routing.QuotaState{}, false
	}
	connections, err := h.Repo.GetProviderConnections(provider, true)
	if err != nil {
		log.Warn("combo", "quota telemetry read failed; treating as neutral", "provider", provider, "error", err)
		return routing.QuotaState{}, false
	}
	switch provider {
	case "codex":
		return codexQuotaStateForConnections(connections)
	case "antigravity":
		_, model, _ := strings.Cut(entry, "/")
		return antigravityQuotaStateForConnections(connections, model)
	default:
		return routing.QuotaState{}, false
	}
}

func codexQuotaStateForConnections(connections []*models.ProviderConnection) (routing.QuotaState, bool) {
	codexQuotaMu.RLock()
	defer codexQuotaMu.RUnlock()
	var sessionSum, weeklySum float64
	var sessionCount, weeklyCount int
	var sessionReset, weeklyReset time.Time
	for _, conn := range connections {
		if conn == nil {
			continue
		}
		quota, ok := codexQuotaCache[conn.ID]
		if !ok {
			continue
		}
		if quota.HasSession {
			sessionSum += quota.Session.RemainingPercentage
			sessionCount++
			sessionReset = latestReset(sessionReset, quota.Session.ResetAt)
		}
		if quota.HasWeekly {
			weeklySum += quota.Weekly.RemainingPercentage
			weeklyCount++
			weeklyReset = latestReset(weeklyReset, quota.Weekly.ResetAt)
		}
	}
	state := routing.QuotaState{}
	if sessionCount > 0 {
		state.Session = &routing.QuotaWindow{
			Remaining: clampPercent(sessionSum / float64(sessionCount)),
			ResetAt:   sessionReset,
		}
	}
	if weeklyCount > 0 {
		state.Weekly = &routing.QuotaWindow{
			Remaining: clampPercent(weeklySum / float64(weeklyCount)),
			ResetAt:   weeklyReset,
		}
	}
	if state.Session == nil && state.Weekly == nil {
		return routing.QuotaState{}, false
	}
	return state, true
}

func antigravityQuotaStateForConnections(connections []*models.ProviderConnection, model string) (routing.QuotaState, bool) {
	if model == "" {
		return routing.QuotaState{}, false
	}
	agQuotaMu.RLock()
	defer agQuotaMu.RUnlock()
	var sum float64
	var count int
	var resetAt time.Time
	for _, conn := range connections {
		if conn == nil {
			continue
		}
		quotas, ok := agQuotaCache[conn.ID]
		if !ok {
			continue
		}
		quota, ok := quotas[model]
		if !ok {
			continue
		}
		sum += quota.RemainingPercentage
		count++
		resetAt = latestReset(resetAt, quota.ResetAt)
	}
	if count == 0 {
		return routing.QuotaState{}, false
	}
	return routing.QuotaState{Session: &routing.QuotaWindow{
		Remaining: clampPercent(sum / float64(count)),
		ResetAt:   resetAt,
	}}, true
}

func latestReset(current, candidate time.Time) time.Time {
	if candidate.IsZero() {
		return current
	}
	if current.IsZero() || candidate.After(current) {
		return candidate
	}
	return current
}

func clampPercent(percent float64) float64 {
	if percent != percent || percent <= 0 {
		return 0
	}
	if percent >= 100 {
		return 1
	}
	return percent / 100
}
