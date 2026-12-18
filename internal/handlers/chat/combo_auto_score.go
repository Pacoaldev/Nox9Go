package chat

import (
	"sort"
	"strings"

	"nox9go/proxy/internal/log"
	"nox9go/proxy/internal/pricing"
	"nox9go/proxy/internal/resilience"
	"nox9go/proxy/internal/routing"
)

// autoScorePricingTokens is the prompt and completion token count each
// candidate is priced at for the cost factor: a blended per-million-token
// price, the same probe size the upstream score uses.
const autoScorePricingTokens = 500_000

// orderComboByAutoScore orders combo members by the 5-factor weighted score
// (breaker state, quota remaining, cost, latency, sticky cache affinity),
// highest first, keeping the stored order on ties. Telemetry a member does
// not expose is never invented: an absent latency or quota reading, and a
// pool where no member is priced, feed the neutral value ScoreCandidate
// documents, so a combo with no telemetry keeps its stored order.
func (h *ChatHandler) orderComboByAutoScore(models []string, cacheKey string) []string {
	if len(models) <= 1 {
		return models
	}
	sticky := ""
	if strings.TrimSpace(cacheKey) != "" {
		sticky = routing.PickByRendezvous(cacheKey, models)
	}
	latency := h.autoScoreLatencyForModels(models)
	maxLatency := 0.0
	for _, m := range models {
		if value, ok := latency[m]; ok && value > maxLatency {
			maxLatency = value
		}
	}

	costs := make(map[string]float64, len(models))
	maxCost := 0.0
	for _, m := range models {
		prefix, model, hasSlash := strings.Cut(m, "/")
		cost := 0.0
		if hasSlash {
			cost = pricing.EstimateCost(prefix, model, pricing.TokenCounts{
				PromptTokens:     autoScorePricingTokens,
				CompletionTokens: autoScorePricingTokens,
			})
		}
		costs[m] = cost
		if cost > maxCost {
			maxCost = cost
		}
	}

	scored := make([]autoScoreEntry, len(models))
	for i, m := range models {
		remaining, total := 0.0, 0.0
		if state, ok := h.quotaStateForEntry(m); ok {
			if value, has := routing.EffectiveRemaining(state); has {
				remaining, total = value, 1.0
			}
		}
		scored[i] = autoScoreEntry{
			model: m,
			score: routing.ScoreCandidate(routing.ScoreInputs{
				BreakerState:     h.autoScoreBreakerState(m),
				QuotaRemaining:   remaining,
				QuotaTotal:       total,
				CostPer1M:        costs[m],
				MaxCostPer1M:     maxCost,
				P95LatencyMs:     latency[m],
				MaxLatencyMs:     maxLatency,
				StickyAccount:    sticky,
				CandidateAccount: m,
			}),
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})
	out := make([]string, len(scored))
	for i, entry := range scored {
		out[i] = entry.model
	}
	return out
}

type autoScoreEntry struct {
	model string
	score float64
}

// autoScoreBreakerState resolves the resilience breaker state for a combo
// entry's provider. An unknown provider or a handler without a registry counts
// healthy (empty state): the breaker only downgrades a provider on evidence.
func (h *ChatHandler) autoScoreBreakerState(entry string) string {
	if h.Breakers == nil {
		return ""
	}
	provider := h.comboEntryProvider(entry)
	if provider == "" {
		return ""
	}
	return string(h.Breakers.For(provider, resilience.BreakerOptions{}).State())
}

// autoScoreLatencyForModels resolves one mean total latency per combo entry
// from the requestDetails ring. An entry absent from the ring gets no value
// and folds to the latency factor's neutral reading. A failed read is the same
// neutral answer: latency is a preference and never a reason to fail the
// request.
func (h *ChatHandler) autoScoreLatencyForModels(models []string) map[string]float64 {
	out := make(map[string]float64, len(models))
	if h.Repo == nil {
		return out
	}
	aggs, err := h.Repo.GetModelLatency()
	if err != nil {
		log.Warn("combo", "auto-score latency read failed; treating as neutral", "error", err)
		return out
	}
	byKey := make(map[string]float64, len(aggs))
	for _, agg := range aggs {
		if agg.TotalMs <= 0 {
			continue
		}
		byKey[agg.Provider+"/"+agg.Model] = float64(agg.TotalMs)
	}
	for _, m := range models {
		if value, ok := byKey[m]; ok {
			out[m] = value
			continue
		}
		if value, ok := byKey[autoScoreLatencyKey(m)]; ok {
			out[m] = value
		}
	}
	return out
}

// autoScoreLatencyKey maps a combo entry to the canonical "provider/model"
// key the requestDetails ring stores, resolving the provider alias.
func autoScoreLatencyKey(entry string) string {
	prefix, model, hasSlash := strings.Cut(entry, "/")
	if !hasSlash {
		return entry
	}
	return resolveProviderAlias(prefix) + "/" + model
}
