package routing

import "testing"

func TestPickByRendezvous(t *testing.T) {
	t.Run("empty candidates yield empty pick", func(t *testing.T) {
		if got := PickByRendezvous("key", nil); got != "" {
			t.Errorf("PickByRendezvous(nil) = %q, want empty", got)
		}
	})

	t.Run("single candidate always wins", func(t *testing.T) {
		if got := PickByRendezvous("key", []string{"oa/a"}); got != "oa/a" {
			t.Errorf("PickByRendezvous(single) = %q, want oa/a", got)
		}
	})

	t.Run("matches the cache-optimized head for every key", func(t *testing.T) {
		models := []string{"oa/model-a", "oc/model-b", "groq/model-c", "codex/model-d"}
		for _, key := range []string{"conv-1", "conv-2", "conv-3", "conv-4", "conv-5", "pck:abc"} {
			want := CacheOptimized(models, key)[0]
			if got := PickByRendezvous(key, models); got != want {
				t.Errorf("key %q: PickByRendezvous = %q, want CacheOptimized head %q", key, got, want)
			}
		}
	})

	t.Run("winner is independent of candidate order", func(t *testing.T) {
		models := []string{"oa/model-a", "oc/model-b", "groq/model-c"}
		reversed := []string{"groq/model-c", "oc/model-b", "oa/model-a"}
		for _, key := range []string{"conv-1", "conv-2", "conv-3", "conv-4"} {
			if a, b := PickByRendezvous(key, models), PickByRendezvous(key, reversed); a != b {
				t.Errorf("key %q: pick changed with input order: %q vs %q", key, a, b)
			}
		}
	})

	t.Run("deterministic across repeated calls", func(t *testing.T) {
		models := []string{"oa/a", "oc/b", "groq/c"}
		first := PickByRendezvous("conv-9", models)
		for range 10 {
			if got := PickByRendezvous("conv-9", models); got != first {
				t.Fatalf("PickByRendezvous not deterministic: %q then %q", first, got)
			}
		}
	})
}
