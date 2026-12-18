package routing

import (
	"slices"
	"testing"
)

func TestCacheOptimized_NoKeyLeavesOrderUnchanged(t *testing.T) {
	models := []string{"oa/model-a", "oc/model-b", "groq/model-c"}
	for _, key := range []string{"", "   "} {
		t.Run("key="+key, func(t *testing.T) {
			got := CacheOptimized(models, key)
			if !slices.Equal(got, models) {
				t.Errorf("CacheOptimized(%v, %q) = %v, want unchanged", models, key, got)
			}
			if len(got) > 0 && &got[0] == &models[0] {
				t.Error("CacheOptimized returned same backing array, want a copy")
			}
		})
	}
}

func TestCacheOptimized_Deterministic(t *testing.T) {
	models := []string{"oa/model-a", "oc/model-b", "groq/model-c", "deepseek/model-d"}
	reversed := []string{"deepseek/model-d", "groq/model-c", "oc/model-b", "oa/model-a"}
	keys := []string{"conv-1", "conv-2", "conv-3", "conv-4"}
	for _, key := range keys {
		t.Run("key="+key, func(t *testing.T) {
			first := CacheOptimized(models, key)
			second := CacheOptimized(models, key)
			if !slices.Equal(first, second) {
				t.Fatalf("CacheOptimized not deterministic: %v vs %v", first, second)
			}
			if !slices.Equal(first, models) && len(first) != len(models) {
				t.Fatalf("CacheOptimized returned %v, want a permutation of %v", first, models)
			}
			sortedGot := slices.Clone(first)
			sortedWant := slices.Clone(models)
			slices.Sort(sortedGot)
			slices.Sort(sortedWant)
			if !slices.Equal(sortedGot, sortedWant) {
				t.Fatalf("CacheOptimized = %v, want permutation of %v", first, models)
			}
			// Rendezvous selects the highest-score member regardless of the
			// input order.
			fromReversed := CacheOptimized(reversed, key)
			if fromReversed[0] != first[0] {
				t.Errorf("winner changed with input order: %q vs %q", fromReversed[0], first[0])
			}
		})
	}
}

func TestLKGP_StableAscending(t *testing.T) {
	providerOf := func(entry string) string {
		for i := 0; i < len(entry); i++ {
			if entry[i] == '/' {
				return entry[:i]
			}
		}
		return entry
	}
	tests := []struct {
		name   string
		models []string
		counts map[string]int
		want   []string
	}{
		{
			name:   "missing rows are zero and come first",
			models: []string{"openai/a", "groq/b", "opencode/c"},
			counts: map[string]int{"openai": 3, "opencode": 1},
			want:   []string{"groq/b", "opencode/c", "openai/a"},
		},
		{
			name:   "equal counts keep stored order",
			models: []string{"openai/a", "groq/b", "opencode/c"},
			counts: map[string]int{"openai": 2, "groq": 2, "opencode": 2},
			want:   []string{"openai/a", "groq/b", "opencode/c"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := LKGP(tt.models, providerOf, tt.counts)
			if !slices.Equal(got, tt.want) {
				t.Errorf("LKGP() = %v, want %v", got, tt.want)
			}
		})
	}
}
