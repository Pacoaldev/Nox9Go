package routing

import (
	"slices"
	"testing"
)

func quotaStateMap(states map[string]QuotaState) func(string) (QuotaState, bool) {
	return func(model string) (QuotaState, bool) {
		state, ok := states[model]
		return state, ok
	}
}

func sessionQuota(remaining float64) QuotaState {
	return QuotaState{Session: &QuotaWindow{Remaining: remaining}}
}

func TestQuotaWeightedPick_WeightedDraw(t *testing.T) {
	models := []string{"p/a", "p/b"}
	states := map[string]QuotaState{
		"p/a": sessionQuota(0.25),
		"p/b": sessionQuota(0.75),
	}

	t.Run("draw below first weight picks first", func(t *testing.T) {
		got := QuotaWeightedPick(models, quotaStateMap(states), func() float64 { return 0.2 })
		want := []string{"p/a", "p/b"}
		if !slices.Equal(got, want) {
			t.Errorf("QuotaWeightedPick() = %v, want %v", got, want)
		}
	})

	t.Run("draw above first weight picks second and moves winner to front", func(t *testing.T) {
		got := QuotaWeightedPick(models, quotaStateMap(states), func() float64 { return 0.3 })
		want := []string{"p/b", "p/a"}
		if !slices.Equal(got, want) {
			t.Errorf("QuotaWeightedPick() = %v, want %v", got, want)
		}
	})
}

func TestQuotaWeightedPick_WinnerToFrontKeepsRelativeOrder(t *testing.T) {
	models := []string{"p/a", "p/b", "p/c"}
	states := map[string]QuotaState{
		"p/a": sessionQuota(0.1),
		"p/b": sessionQuota(0.2),
		"p/c": sessionQuota(0.7),
	}
	got := QuotaWeightedPick(models, quotaStateMap(states), func() float64 { return 0.5 })
	want := []string{"p/c", "p/a", "p/b"}
	if !slices.Equal(got, want) {
		t.Errorf("QuotaWeightedPick() = %v, want %v", got, want)
	}
	if &got[0] == &models[0] {
		t.Error("QuotaWeightedPick returned same backing array, want a copy")
	}
}

func TestQuotaWeightedPick_AllNeutralKeepsOrder(t *testing.T) {
	models := []string{"p/a", "p/b", "p/c"}
	quotaOf := func(string) (QuotaState, bool) { return QuotaState{}, false }
	randCalls := 0
	randFloat := func() float64 {
		randCalls++
		return 0
	}

	first := QuotaWeightedPick(models, quotaOf, randFloat)
	if !slices.Equal(first, models) {
		t.Errorf("QuotaWeightedPick() with all neutral = %v, want unchanged %v", first, models)
	}
	if randCalls != 0 {
		t.Errorf("randFloat called %d times on all-neutral input, want 0", randCalls)
	}
	if &first[0] == &models[0] {
		t.Error("QuotaWeightedPick returned same backing array, want a copy")
	}
	second := QuotaWeightedPick(models, quotaOf, randFloat)
	if !slices.Equal(first, second) {
		t.Errorf("QuotaWeightedPick not deterministic: %v vs %v", first, second)
	}
}

func TestQuotaWeightedPick_MixedNeutralUsesMeanNotPenalty(t *testing.T) {
	models := []string{"p/a", "p/b", "p/c"}
	states := map[string]QuotaState{
		"p/a": sessionQuota(0.5),
		"p/c": sessionQuota(1.0),
		// p/b has no telemetry: neutral weight is the mean of known
		// positive weights (0.5 and 1.0 -> 0.75).
		"p/b": {},
	}
	quotaOf := func(model string) (QuotaState, bool) {
		state, ok := states[model]
		return state, ok && state.Session != nil
	}

	t.Run("neutral is weighted above low known quota", func(t *testing.T) {
		got := QuotaWeightedPick(models, quotaOf, func() float64 { return 0.3 })
		want := []string{"p/b", "p/a", "p/c"}
		if !slices.Equal(got, want) {
			t.Errorf("QuotaWeightedPick() = %v, want %v", got, want)
		}
	})

	t.Run("known high quota still wins", func(t *testing.T) {
		got := QuotaWeightedPick(models, quotaOf, func() float64 { return 0.95 })
		want := []string{"p/c", "p/a", "p/b"}
		if !slices.Equal(got, want) {
			t.Errorf("QuotaWeightedPick() = %v, want %v", got, want)
		}
	})
}

func TestQuotaWeightedPick_ExhaustedZeroWeightIsSkipped(t *testing.T) {
	models := []string{"p/a", "p/b"}
	states := map[string]QuotaState{
		"p/a": sessionQuota(0),
		"p/b": sessionQuota(0.5),
	}
	got := QuotaWeightedPick(models, quotaStateMap(states), func() float64 { return 0 })
	want := []string{"p/b", "p/a"}
	if !slices.Equal(got, want) {
		t.Errorf("QuotaWeightedPick() = %v, want %v", got, want)
	}
}

func TestQuotaWeightedPick_TieDeterminism(t *testing.T) {
	models := []string{"p/a", "p/b"}
	states := map[string]QuotaState{
		"p/a": sessionQuota(0.5),
		"p/b": sessionQuota(0.5),
	}

	if got := QuotaWeightedPick(models, quotaStateMap(states), func() float64 { return 0 }); !slices.Equal(got, models) {
		t.Errorf("tie at 0 = %v, want %v", got, models)
	}
	want := []string{"p/b", "p/a"}
	first := QuotaWeightedPick(models, quotaStateMap(states), func() float64 { return 0.5 })
	if !slices.Equal(first, want) {
		t.Errorf("tie at 0.5 = %v, want %v", first, want)
	}
	second := QuotaWeightedPick(models, quotaStateMap(states), func() float64 { return 0.5 })
	if !slices.Equal(first, second) {
		t.Errorf("tie pick not deterministic: %v vs %v", first, second)
	}
}

func TestQuotaWeightedPick_UsesMinimumWindowRemaining(t *testing.T) {
	models := []string{"p/a", "p/b"}
	states := map[string]QuotaState{
		"p/a": {
			Session: &QuotaWindow{Remaining: 0.9},
			Weekly:  &QuotaWindow{Remaining: 0.1},
		},
		"p/b": sessionQuota(0.5),
	}
	got := QuotaWeightedPick(models, quotaStateMap(states), func() float64 { return 0.5 })
	want := []string{"p/b", "p/a"}
	if !slices.Equal(got, want) {
		t.Errorf("QuotaWeightedPick() = %v, want %v", got, want)
	}
}

func TestQuotaWeightedPick_SingleAndEmptyUnchanged(t *testing.T) {
	for _, models := range [][]string{nil, {}, {"p/a"}} {
		got := QuotaWeightedPick(models, func(string) (QuotaState, bool) { return QuotaState{}, false }, func() float64 { return 0 })
		if !slices.Equal(got, models) {
			t.Errorf("QuotaWeightedPick(%v) = %v, want unchanged", models, got)
		}
	}
}
