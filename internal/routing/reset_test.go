package routing

import (
	"slices"
	"testing"
	"time"
)

func resetStateMap(states map[string]QuotaState) func(string) (QuotaState, bool) {
	return func(model string) (QuotaState, bool) {
		state, ok := states[model]
		return state, ok
	}
}

func sessionWindow(remaining float64, resetAt time.Time) QuotaState {
	return QuotaState{Session: &QuotaWindow{Remaining: remaining, ResetAt: resetAt}}
}

func weeklyWindow(remaining float64, resetAt time.Time) QuotaState {
	return QuotaState{Weekly: &QuotaWindow{Remaining: remaining, ResetAt: resetAt}}
}

func TestResetAwareWindowDefaults(t *testing.T) {
	if DefaultSessionWindow != 5*time.Hour {
		t.Errorf("DefaultSessionWindow = %v, want 5h", DefaultSessionWindow)
	}
	if DefaultWeeklyWindow != 7*24*time.Hour {
		t.Errorf("DefaultWeeklyWindow = %v, want 7d", DefaultWeeklyWindow)
	}
}

func TestOrderResetAware_ExplicitResetPressure(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	models := []string{"p/b", "p/a"}
	states := map[string]QuotaState{
		"p/a": sessionWindow(0, now.Add(time.Hour)),
		"p/b": sessionWindow(0, now.Add(6*time.Hour)),
	}
	got := OrderResetAware(models, resetStateMap(states), now)
	want := []string{"p/a", "p/b"}
	if !slices.Equal(got, want) {
		t.Errorf("OrderResetAware() = %v, want %v", got, want)
	}
}

func TestOrderResetAware_DefaultWindows(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

	t.Run("exhausted session resets sooner than exhausted weekly", func(t *testing.T) {
		models := []string{"p/weekly", "p/session"}
		states := map[string]QuotaState{
			"p/session": sessionWindow(0, time.Time{}),
			"p/weekly":  weeklyWindow(0, time.Time{}),
		}
		got := OrderResetAware(models, resetStateMap(states), now)
		want := []string{"p/session", "p/weekly"}
		if !slices.Equal(got, want) {
			t.Errorf("OrderResetAware() = %v, want %v", got, want)
		}
	})

	t.Run("half-used session has less pressure than half-used weekly", func(t *testing.T) {
		models := []string{"p/weekly", "p/session"}
		states := map[string]QuotaState{
			"p/session": sessionWindow(0.5, time.Time{}),
			"p/weekly":  weeklyWindow(0.5, time.Time{}),
		}
		got := OrderResetAware(models, resetStateMap(states), now)
		want := []string{"p/session", "p/weekly"}
		if !slices.Equal(got, want) {
			t.Errorf("OrderResetAware() = %v, want %v", got, want)
		}
	})
}

func TestOrderResetAware_WorstWindowGoverns(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	models := []string{"p/a", "p/b"}
	states := map[string]QuotaState{
		"p/a": {
			Session: &QuotaWindow{Remaining: 1, ResetAt: now.Add(time.Hour)},
			Weekly:  &QuotaWindow{Remaining: 0, ResetAt: time.Time{}},
		},
		"p/b": sessionWindow(0.5, time.Time{}),
	}
	got := OrderResetAware(models, resetStateMap(states), now)
	want := []string{"p/b", "p/a"}
	if !slices.Equal(got, want) {
		t.Errorf("OrderResetAware() = %v, want %v", got, want)
	}
}

func TestOrderResetAware_ResetInPastClearsPressure(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	models := []string{"p/b", "p/a"}
	states := map[string]QuotaState{
		"p/a": sessionWindow(0, now.Add(-time.Hour)),
		"p/b": sessionWindow(0.9, time.Time{}),
	}
	got := OrderResetAware(models, resetStateMap(states), now)
	want := []string{"p/a", "p/b"}
	if !slices.Equal(got, want) {
		t.Errorf("OrderResetAware() = %v, want %v", got, want)
	}
}

func TestOrderResetAware_AllNeutralKeepsOrder(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	models := []string{"p/a", "p/b", "p/c"}
	quotaOf := func(string) (QuotaState, bool) { return QuotaState{}, false }

	first := OrderResetAware(models, quotaOf, now)
	if !slices.Equal(first, models) {
		t.Errorf("OrderResetAware() with all neutral = %v, want unchanged %v", first, models)
	}
	if &first[0] == &models[0] {
		t.Error("OrderResetAware returned same backing array, want a copy")
	}
	second := OrderResetAware(models, quotaOf, now)
	if !slices.Equal(first, second) {
		t.Errorf("OrderResetAware not deterministic: %v vs %v", first, second)
	}
}

func TestOrderResetAware_MixedNeutralUsesMeanNotPenalty(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	models := []string{"p/c", "p/b", "p/a"}
	states := map[string]QuotaState{
		"p/a": sessionWindow(0, now.Add(time.Hour)),
		"p/c": sessionWindow(0, now.Add(3*time.Hour)),
		// p/b is neutral: mean pressure is (1h + 3h) / 2 = 2h.
		"p/b": {},
	}
	quotaOf := func(model string) (QuotaState, bool) {
		state, ok := states[model]
		return state, ok && (state.Session != nil || state.Weekly != nil)
	}
	got := OrderResetAware(models, quotaOf, now)
	want := []string{"p/a", "p/b", "p/c"}
	if !slices.Equal(got, want) {
		t.Errorf("OrderResetAware() = %v, want %v", got, want)
	}
}

func TestOrderResetAware_TieKeepsStoredOrder(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	models := []string{"p/b", "p/a"}
	states := map[string]QuotaState{
		"p/a": sessionWindow(0, now.Add(2*time.Hour)),
		"p/b": sessionWindow(0, now.Add(2*time.Hour)),
	}
	got := OrderResetAware(models, resetStateMap(states), now)
	if !slices.Equal(got, models) {
		t.Errorf("OrderResetAware() tie = %v, want stored order %v", got, models)
	}
}

func TestOrderResetAware_SingleAndEmptyUnchanged(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	for _, models := range [][]string{nil, {}, {"p/a"}} {
		got := OrderResetAware(models, func(string) (QuotaState, bool) { return QuotaState{}, false }, now)
		if !slices.Equal(got, models) {
			t.Errorf("OrderResetAware(%v) = %v, want unchanged", models, got)
		}
	}
}
