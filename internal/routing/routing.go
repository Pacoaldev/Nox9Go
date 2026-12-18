// Package routing holds the pure ordering math shared by combo routing
// strategies: no database, no HTTP, no clock.
package routing

import (
	"crypto/sha256"
	"encoding/binary"
	json "encoding/json/v2"
	"slices"
	"sort"
	"strings"
)

var deterministicJSON = json.Deterministic(true)

// CacheOptimized reorders models by rendezvous (highest random weight) score
// over the request's prompt cache key. The same key therefore always tries the
// same model first, and adding or removing a member only moves the members
// whose own score changes. An empty key means there is no reusable prefix to
// pin, so the stored order is returned unchanged.
func CacheOptimized(models []string, cacheKey string) []string {
	out := slices.Clone(models)
	key := strings.TrimSpace(cacheKey)
	if key == "" || len(out) <= 1 {
		return out
	}
	type scoredModel struct {
		model string
		score uint64
		index int
	}
	scored := make([]scoredModel, len(out))
	for i, model := range out {
		sum := sha256.Sum256([]byte(key + "\x00" + model))
		scored[i] = scoredModel{model: model, score: binary.BigEndian.Uint64(sum[:8]), index: i}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].index < scored[j].index
	})
	for i, s := range scored {
		out[i] = s.model
	}
	return out
}

// PickByRendezvous returns the candidate that CacheOptimized ranks first for
// the key: the rendezvous (highest random weight) winner. The pick depends
// only on the key and the candidate set, not on the input order, except that
// a hash tie keeps the earliest candidate. Returns "" for no candidates.
func PickByRendezvous(key string, candidates []string) string {
	if len(candidates) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(key)
	best := ""
	var bestScore uint64
	for i, candidate := range candidates {
		sum := sha256.Sum256([]byte(trimmed + "\x00" + candidate))
		score := binary.BigEndian.Uint64(sum[:8])
		if i == 0 || score > bestScore {
			best, bestScore = candidate, score
		}
	}
	return best
}

// LKGP orders models by stable ascending provider usage count: the least-used
// provider is the most deserving of the next request. A provider missing from
// counts has zero usage; equal counts keep the stored order.
func LKGP(models []string, providerOf func(string) string, counts map[string]int) []string {
	out := slices.Clone(models)
	if len(out) <= 1 {
		return out
	}
	if providerOf == nil {
		providerOf = func(entry string) string {
			provider, _, _ := strings.Cut(entry, "/")
			return provider
		}
	}
	countOf := func(entry string) int {
		provider := providerOf(entry)
		if counts == nil {
			return 0
		}
		return counts[provider]
	}
	sort.SliceStable(out, func(i, j int) bool {
		return countOf(out[i]) < countOf(out[j])
	})
	return out
}

// PromptCacheKey extracts a stable key for the request's cacheable prompt
// prefix. An explicit prompt_cache_key wins; otherwise the system prompt and
// first user message form the key. A request with neither has no reusable
// prefix and yields an empty key.
func PromptCacheKey(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return ""
	}
	if key, ok := req["prompt_cache_key"].(string); ok && strings.TrimSpace(key) != "" {
		return "pck:" + key
	}
	var parts []string
	if system, ok := req["system"]; ok && system != nil {
		if text := stableText(system); text != "" {
			parts = append(parts, "system:"+text)
		}
	}
	if messages, ok := req["messages"].([]any); ok {
		for _, raw := range messages {
			msg, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			role, _ := msg["role"].(string)
			text := stableText(msg["content"])
			if text == "" {
				continue
			}
			switch role {
			case "system", "developer":
				parts = append(parts, role+":"+text)
			case "user":
				parts = append(parts, "user:"+text)
				goto hashed
			default:
				continue
			}
		}
	}
hashed:
	if len(parts) == 0 {
		return ""
	}
	h := sha256.New()
	for _, part := range parts {
		_, _ = h.Write([]byte(part))
		_, _ = h.Write([]byte{0})
	}
	return string(h.Sum(nil))
}

func stableText(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text)
	}
	encoded, err := json.Marshal(value, deterministicJSON)
	if err != nil {
		return ""
	}
	return string(encoded)
}
