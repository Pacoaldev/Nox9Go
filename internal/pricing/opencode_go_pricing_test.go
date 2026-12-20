package pricing

import (
	"math"
	"testing"
)

// TestEstimateCost_OpencodeGoBilling pins the rates OpenCode-Go actually bills
// for the two models carrying its traffic. A least-squares fit over billed
// requests reproduces every row's cost with zero residual:
//
//	glm-5.3-flash:      $0.15/M uncached input, $0.03/M cache read, $0.50/M output
//	deepseek-v4.1-flash: $0.15/M uncached input, $0.003/M cache read, $0.60/M output
//
// The billed log's output count already includes reasoning, so reasoning must
// not add a second charge on top of the completion rate.
func TestEstimateCost_OpencodeGoBilling(t *testing.T) {
	tests := []struct {
		name   string
		model  string
		tokens TokenCounts
		want   float64
	}{
		{
			name:  "glm-5.3-flash uncached input",
			model: "glm-5.3-flash",
			tokens: TokenCounts{
				PromptTokens:     1_000_000,
				CompletionTokens: 1_000_000,
			},
			want: 0.65,
		},
		{
			name:  "glm-5.3-flash fully cached",
			model: "glm-5.3-flash",
			tokens: TokenCounts{
				PromptTokens: 1_000_000,
				CachedTokens: 1_000_000,
			},
			want: 0.03,
		},
		{
			name:  "glm-5.3-flash mixed",
			model: "glm-5.3-flash",
			tokens: TokenCounts{
				PromptTokens:     1_000_000,
				CachedTokens:     250_000,
				CompletionTokens: 500_000,
			},
			want: 0.37,
		},
		{
			name:  "glm-5.3-flash reasoning inside completion",
			model: "glm-5.3-flash",
			tokens: TokenCounts{
				PromptTokens:     600_000,
				CachedTokens:     200_000,
				CompletionTokens: 300_000,
				ReasoningTokens:  200_000,
			},
			want: 0.216,
		},
		{
			name:  "deepseek-v4.1-flash uncached input",
			model: "deepseek-v4.1-flash",
			tokens: TokenCounts{
				PromptTokens:     1_000_000,
				CompletionTokens: 1_000_000,
			},
			want: 0.75,
		},
		{
			name:  "deepseek-v4.1-flash fully cached",
			model: "deepseek-v4.1-flash",
			tokens: TokenCounts{
				PromptTokens: 1_000_000,
				CachedTokens: 1_000_000,
			},
			want: 0.003,
		},
		{
			name:  "deepseek-v4.1-flash mixed",
			model: "deepseek-v4.1-flash",
			tokens: TokenCounts{
				PromptTokens:     1_000_000,
				CachedTokens:     250_000,
				CompletionTokens: 500_000,
			},
			want: 0.41325,
		},
		{
			name:  "deepseek-v4.1-flash reasoning inside completion",
			model: "deepseek-v4.1-flash",
			tokens: TokenCounts{
				PromptTokens:     600_000,
				CachedTokens:     200_000,
				CompletionTokens: 300_000,
				ReasoningTokens:  200_000,
			},
			want: 0.2406,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EstimateCost("opencode-go", tt.model, tt.tokens)
			if math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("cost = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestEstimateCost_OpencodeGoReferenceRow replays a stored NOX9GO row:
// prompt_tokens 113112 (cache-inclusive), cached_tokens 112128,
// completion_tokens 468, reasoning_tokens 133. OpenCode-Go bills it at $0.0007648.
func TestEstimateCost_OpencodeGoReferenceRow(t *testing.T) {
	if got := EstimateCost("opencode-go", "deepseek-v4.1-flash", TokenCounts{
		PromptTokens:     113112,
		CachedTokens:     112128,
		CompletionTokens: 468,
		ReasoningTokens:  133,
	}); math.Round(got*1e7)/1e7 != 0.0007648 {
		t.Errorf("cost = %v, want 0.0007648 (7 decimals)", got)
	}
}

// TestEstimateCost_NanBilling pins the real NaN.Builders (provider `nan`, alias
// `nanbuilders`) rates from models.dev's NaN provider (imported 2026-12-11),
// cross-checked against nan.builders/credits (DeepSeek V4.1 Flash is 10.5
// credits/M new input and 0.21 credits/M cached, a 0.02 ratio, at ~$0.02808 per
// credit):
//
//	deepseek-v4-flash: $0.29484/M input, $1.17936/M output, $0.0058968/M cache read
//	glm5.3-flash:      $0.14742/M input, $0.4914/M output, $0.029484/M cache read
//
// Neither model has a separate reasoning charge: reasoning stays inside
// completion. Cache writes were never observed, so the rate stays unset.
func TestEstimateCost_NanBilling(t *testing.T) {
	tests := []struct {
		name   string
		model  string
		tokens TokenCounts
		want   float64
	}{
		{
			name:  "deepseek-v4-flash uncached input",
			model: "deepseek-v4-flash",
			tokens: TokenCounts{
				PromptTokens:     1_000_000,
				CompletionTokens: 1_000_000,
			},
			want: 1.4742,
		},
		{
			name:  "deepseek-v4-flash fully cached",
			model: "deepseek-v4-flash",
			tokens: TokenCounts{
				PromptTokens: 1_000_000,
				CachedTokens: 1_000_000,
			},
			want: 0.0058968,
		},
		{
			name:  "deepseek-v4-flash mixed",
			model: "deepseek-v4-flash",
			tokens: TokenCounts{
				PromptTokens:     1_000_000,
				CachedTokens:     250_000,
				CompletionTokens: 500_000,
			},
			want: 0.8122842,
		},
		{
			name:  "deepseek-v4-flash reasoning inside completion",
			model: "deepseek-v4-flash",
			tokens: TokenCounts{
				PromptTokens:     600_000,
				CachedTokens:     200_000,
				CompletionTokens: 300_000,
				ReasoningTokens:  200_000,
			},
			want: 0.47292336,
		},
		{
			name:  "glm5.3-flash uncached input",
			model: "glm5.3-flash",
			tokens: TokenCounts{
				PromptTokens:     1_000_000,
				CompletionTokens: 1_000_000,
			},
			want: 0.63882,
		},
		{
			name:  "glm5.3-flash fully cached",
			model: "glm5.3-flash",
			tokens: TokenCounts{
				PromptTokens: 1_000_000,
				CachedTokens: 1_000_000,
			},
			want: 0.029484,
		},
		{
			name:  "glm5.3-flash mixed",
			model: "glm5.3-flash",
			tokens: TokenCounts{
				PromptTokens:     1_000_000,
				CachedTokens:     250_000,
				CompletionTokens: 500_000,
			},
			want: 0.363636,
		},
		{
			name:  "glm5.3-flash reasoning inside completion",
			model: "glm5.3-flash",
			tokens: TokenCounts{
				PromptTokens:     600_000,
				CachedTokens:     200_000,
				CompletionTokens: 300_000,
				ReasoningTokens:  200_000,
			},
			want: 0.2122848,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EstimateCost("nan", tt.model, tt.tokens)
			if math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("cost = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestEstimateCost_NanObservedRows replays the two real NaN.Builders rows:
// deepseek-v4-flash prompt 111226 / completion 169 / reasoning 132 costs
// 111226*0.29484/1e6 + 169*1.17936/1e6 = 0.03299318568, and glm5.3-flash
// prompt 174431 / cached 111104 / completion 57 costs
// 63327*0.14742/1e6 + 111104*0.029484/1e6 + 57*0.4914/1e6 = 0.012639466476.
func TestEstimateCost_NanObservedRows(t *testing.T) {
	tests := []struct {
		name   string
		model  string
		tokens TokenCounts
		want   float64
	}{
		{
			name:  "deepseek-v4-flash",
			model: "deepseek-v4-flash",
			tokens: TokenCounts{
				PromptTokens:     111226,
				CompletionTokens: 169,
				ReasoningTokens:  132,
			},
			want: 0.03299318568,
		},
		{
			name:  "glm5.3-flash",
			model: "glm5.3-flash",
			tokens: TokenCounts{
				PromptTokens:     174431,
				CachedTokens:     111104,
				CompletionTokens: 57,
			},
			want: 0.012639466476,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EstimateCost("nan", tt.model, tt.tokens)
			if math.Abs(got-tt.want) > 1e-12 {
				t.Errorf("cost = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestEstimateCost_NanbuildersAlias guards that a row stored under the legacy
// `nanbuilders` provider id resolves to the same override as `nan`.
func TestEstimateCost_NanbuildersAlias(t *testing.T) {
	tokens := TokenCounts{PromptTokens: 1_000_000, CachedTokens: 250_000, CompletionTokens: 500_000}
	for _, model := range []string{"deepseek-v4-flash", "glm5.3-flash"} {
		t.Run(model, func(t *testing.T) {
			canonical, found := GetPricingForModel("nan", model)
			if !found {
				t.Fatalf("nan pricing not found for %q", model)
			}
			alias, found := GetPricingForModel("nanbuilders", model)
			if !found || alias != canonical {
				t.Errorf("nanbuilders pricing = %+v (found %v), want %+v", alias, found, canonical)
			}
			if got, want := EstimateCost("nanbuilders", model, tokens), EstimateCost("nan", model, tokens); got != want {
				t.Errorf("nanbuilders cost = %v, want %v", got, want)
			}
		})
	}
}

// TestEstimateCost_NanLeavesOtherProvidersAlone pins that the NaN override is
// gateway-scoped: the canonical deepseek-v4-flash row still prices other
// providers, and the unhyphenated glm5.3-flash id stays unpriced outside nan.
func TestEstimateCost_NanLeavesOtherProvidersAlone(t *testing.T) {
	t.Run("canonical deepseek-v4-flash pricing", func(t *testing.T) {
		want := ModelPricing{InputPer1M: 0.14, OutputPer1M: 0.28, CachedPer1M: 0.0028, ReasoningPer1M: 0.28, CacheCreationPer1M: 0.14}
		got, found := GetPricingForModel("cline", "deepseek-v4-flash")
		if !found || got != want {
			t.Errorf("pricing = %+v (found %v), want %+v", got, found, want)
		}
		tokens := TokenCounts{PromptTokens: 1_000_000, CachedTokens: 250_000, CompletionTokens: 1_000_000, ReasoningTokens: 100_000}
		wantCost := (750_000*0.14 + 250_000*0.0028 + 1_000_000*0.28 + 100_000*0.28) / 1e6
		if cost := EstimateCost("cline", "deepseek-v4-flash", tokens); math.Abs(cost-wantCost) > 1e-9 {
			t.Errorf("cost = %v, want %v", cost, wantCost)
		}
	})

	t.Run("unhyphenated glm5.3-flash stays unpriced elsewhere", func(t *testing.T) {
		if got, found := GetPricingForModel("opencode-zen", "glm5.3-flash"); found {
			t.Errorf("pricing = %+v, want found=false", got)
		}
	})
}

// TestEstimateCost_OpencodeGoLeavesOtherProvidersAlone pins that the override is
// scoped to the opencode-go gateway: the canonical deepseek row and the glm-5
// family pattern keep pricing every other provider exactly as before.
func TestEstimateCost_OpencodeGoLeavesOtherProvidersAlone(t *testing.T) {
	t.Run("canonical deepseek pricing", func(t *testing.T) {
		want := ModelPricing{InputPer1M: 0.14, OutputPer1M: 0.28, CachedPer1M: 0.0028, ReasoningPer1M: 0.28, CacheCreationPer1M: 0.14}
		got, found := GetPricingForModel("cline", "deepseek-v4.1-flash")
		if !found || got != want {
			t.Errorf("pricing = %+v (found %v), want %+v", got, found, want)
		}
		tokens := TokenCounts{
			PromptTokens:        1_000_000,
			CompletionTokens:    1_000_000,
			CachedTokens:        250_000,
			CacheCreationTokens: 50_000,
			ReasoningTokens:     100_000,
		}
		if cost := EstimateCost("cline", "deepseek-v4.1-flash", tokens); math.Abs(cost-0.4137) > 1e-9 {
			t.Errorf("cost = %v, want 0.4137", cost)
		}
	})

	t.Run("glm-5 family pattern pricing", func(t *testing.T) {
		want := ModelPricing{InputPer1M: 1, OutputPer1M: 4, CachedPer1M: 0.5, ReasoningPer1M: 6, CacheCreationPer1M: 1}
		got, found := GetPricingForModel("opencode-zen", "glm-5.3-flash")
		if !found || got != want {
			t.Errorf("pricing = %+v (found %v), want %+v", got, found, want)
		}
	})
}
