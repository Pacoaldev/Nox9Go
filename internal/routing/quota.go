package routing

import (
	"slices"
	"time"
)

// Default window lengths used by reset-aware ordering when a quota window
// carries no reset instant: a 5h session window and a 7d weekly window.
const (
	DefaultSessionWindow = 5 * time.Hour
	DefaultWeeklyWindow  = 7 * 24 * time.Hour
)

// QuotaWindow is one provider quota window: the remaining fraction (0..1) and
// when it resets. A zero ResetAt means the reset instant is unknown.
type QuotaWindow struct {
	Remaining float64
	ResetAt   time.Time
}

// QuotaState is a provider's quota telemetry. A nil window is absent, not
// exhausted; a state with both windows nil is neutral (no telemetry).
type QuotaState struct {
	Session *QuotaWindow
	Weekly  *QuotaWindow
}

func clamp01(value float64) float64 {
	if value != value || value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

// EffectiveRemaining returns the most constrained remaining fraction across
// present windows. ok=false means the state carries no quota telemetry.
func EffectiveRemaining(state QuotaState) (float64, bool) {
	return effectiveRemaining(state)
}

// effectiveRemaining returns the most constrained remaining fraction across
// present windows.
func effectiveRemaining(state QuotaState) (float64, bool) {
	remaining := 0.0
	has := false
	for _, window := range []*QuotaWindow{state.Session, state.Weekly} {
		if window == nil {
			continue
		}
		value := clamp01(window.Remaining)
		if !has || value < remaining {
			remaining = value
			has = true
		}
	}
	return remaining, has
}

// QuotaWeightedPick picks one model by a weighted random draw over remaining
// quota and moves the winner to the front, preserving the relative order of
// the rest. randFloat is injected and expected in [0,1). A model without
// telemetry is neutral and receives the mean of the positive known weights;
// when every model is neutral (or no weight is positive) the stored order is
// returned unchanged and randFloat is never called. The same input and draw
// always produce the same order.
func QuotaWeightedPick(models []string, quotaOf func(string) (QuotaState, bool), randFloat func() float64) []string {
	out := slices.Clone(models)
	if len(out) <= 1 {
		return out
	}
	weights := make([]float64, len(out))
	neutral := make([]bool, len(out))
	sumKnown := 0.0
	knownCount := 0
	anyTelemetry := false
	for i, model := range out {
		var state QuotaState
		var ok bool
		if quotaOf != nil {
			state, ok = quotaOf(model)
		}
		remaining, has := effectiveRemaining(state)
		if !ok || !has {
			neutral[i] = true
			continue
		}
		anyTelemetry = true
		weights[i] = remaining
		if remaining > 0 {
			sumKnown += remaining
			knownCount++
		}
	}
	if !anyTelemetry {
		return out
	}
	neutralWeight := 0.0
	if knownCount > 0 {
		neutralWeight = sumKnown / float64(knownCount)
	}
	total := 0.0
	for i := range out {
		if neutral[i] {
			weights[i] = neutralWeight
		}
		total += weights[i]
	}
	if total <= 0 {
		return out
	}
	draw := 0.0
	if randFloat != nil {
		draw = randFloat()
	}
	if draw < 0 {
		draw = 0
	}
	target := draw * total
	winner := -1
	cumulative := 0.0
	for i := range out {
		cumulative += weights[i]
		if target < cumulative {
			winner = i
			break
		}
	}
	if winner < 0 {
		for i := len(out) - 1; i >= 0; i-- {
			if weights[i] > 0 {
				winner = i
				break
			}
		}
	}
	if winner <= 0 {
		return out
	}
	chosen := out[winner]
	copy(out[1:winner+1], out[:winner])
	out[0] = chosen
	return out
}

// OrderResetAware orders models by ascending window pressure: used fraction
// times time until reset, taking the worst present window. An unknown reset
// instant assumes the default 5h session or 7d weekly window. A model without
// telemetry is neutral and receives the mean of the known pressures; when
// every model is neutral the stored order is returned unchanged. Equal
// pressures keep the stored order.
func OrderResetAware(models []string, quotaOf func(string) (QuotaState, bool), now time.Time) []string {
	out := slices.Clone(models)
	if len(out) <= 1 {
		return out
	}
	type scoredModel struct {
		model    string
		pressure float64
		neutral  bool
	}
	scored := make([]scoredModel, len(out))
	sumKnown := 0.0
	knownCount := 0
	anyTelemetry := false
	for i, model := range out {
		var state QuotaState
		var ok bool
		if quotaOf != nil {
			state, ok = quotaOf(model)
		}
		pressure, has := quotaPressure(state, now)
		if !ok || !has {
			scored[i] = scoredModel{model: model, neutral: true}
			continue
		}
		anyTelemetry = true
		scored[i] = scoredModel{model: model, pressure: pressure}
		sumKnown += pressure
		knownCount++
	}
	if !anyTelemetry {
		return out
	}
	neutralPressure := 0.0
	if knownCount > 0 {
		neutralPressure = sumKnown / float64(knownCount)
	}
	for i := range scored {
		if scored[i].neutral {
			scored[i].pressure = neutralPressure
		}
	}
	slices.SortStableFunc(scored, func(a, b scoredModel) int {
		switch {
		case a.pressure < b.pressure:
			return -1
		case a.pressure > b.pressure:
			return 1
		default:
			return 0
		}
	})
	for i, entry := range scored {
		out[i] = entry.model
	}
	return out
}

func quotaPressure(state QuotaState, now time.Time) (float64, bool) {
	worst := 0.0
	has := false
	if pressure, ok := windowPressure(state.Session, now, DefaultSessionWindow); ok {
		worst = pressure
		has = true
	}
	if pressure, ok := windowPressure(state.Weekly, now, DefaultWeeklyWindow); ok {
		if !has || pressure > worst {
			worst = pressure
		}
		has = true
	}
	return worst, has
}

func windowPressure(window *QuotaWindow, now time.Time, defaultWindow time.Duration) (float64, bool) {
	if window == nil {
		return 0, false
	}
	used := 1 - clamp01(window.Remaining)
	timeToReset := defaultWindow
	if !window.ResetAt.IsZero() {
		timeToReset = window.ResetAt.Sub(now)
		if timeToReset < 0 {
			timeToReset = 0
		}
	}
	return used * timeToReset.Seconds(), true
}
