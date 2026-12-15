package providers

// ProviderAliasMap maps short aliases to canonical provider IDs.
var ProviderAliasMap = map[string]string{
	"b-ai":           "bai",
	"agnes-ai":       "agnes",
	"atria-asi":      "atria",
	"dahl-inference": "dahl",
	"thh":            "tokenharbor",
	"th":             "tokenharbor",
	"aai":            "assemblyai",
	"ag":             "antigravity",
	"amd":            "amd-radeon",
	"ali":            "alicode",
	"ali-tp":         "alitp-intl",
	"alii":           "alicode-intl",
	"alitp":          "alitp-intl",
	"ant":            "anthropic",
	"ark":            "volcengine-ark",
	"az":             "azure",
	"bb":             "blackbox",
	"bfl":            "black-forest-labs",
	"bpm":            "byteplus",
	"brave":          "brave-search",
	"br":             "bedrock",
	"aws-bedrock":    "bedrock",
	"brx":            "bedrock-xai",
	"bedrock-grok":   "bedrock-xai",
	"cb":             "cerebras",
	"cbai":           "codebuddy-intl",
	"cc":             "claude",
	"cd":             "codebuddy-cn",
	"cf":             "cloudflare-ai",
	"ch":             "chutes",
	"cl":             "cline",
	"cmc":            "commandcode",
	"cp":             "clinepass",
	"cu":             "cursor",
	"cx":             "codex",
	"dg":             "deepgram",
	"ds":             "deepseek",
	"ds-web":         "deepseek-web",
	"sp":             "sumopod",
	"el":             "elevenlabs",
	"fal":            "fal-ai",
	"fb":             "freebuff",
	"fish":           "fish-audio",
	"fl":             "featherless",
	"fw":             "fireworks",
	"gb":             "grok-cli",
	"gc":             "gemini-cli",
	"gweb":           "gemini-web",
	"gcli":           "grok-cli",
	"gh":             "github",
	"gl":             "gitlab",
	"glmcn":          "glm-cn",
	"gpse":           "google-pse",
	"gq":             "groq",
	"grok-build":     "grok-cli",
	"gw":             "grok-web",
	"hf":             "huggingface",
	"hyp":            "hyperbolic",
	"if":             "iflow",
	"jina":           "jina-ai",
	"kc":             "kilocode",
	"km":             "kimi",
	"kr":             "kiro",
	"mimo":           "xiaomi-mimo",
	"mm":             "minimax",
	// MiniMax Code (mcode). Upstream publishes the China entry as "mm", which
	// this table already carries for the API-key `minimax` provider and which
	// therefore keeps resolving there; `mmc` is the unambiguous prefix for the
	// credits lane. `mmg` is upstream's own alias for the global site.
	"mmc":               "minimax-code",
	"mmg":               "minimax-code-global",
	"mmf":               "mimo-free",
	"nb":                "nanobanana",
	"muse-ai":           "muse",
	"meta-model-api":    "muse",
	"muse-code":         "muse",
	"muse-subscription": "muse",
	"systemone":         "v1m",
	// Upstream publishes `jev` as a v1m alias, but jev-1.13-free already
	// belongs to opencode and jev-1.13 to opencode-zen. Registering it here
	// would let `jev/<model>` cross into v1m, which AGENTS.md §3 forbids and
	// which would silently hijack a model id two other providers already own.
	// The canonical `v1m/` prefix still reaches every v1m model.
	"nara":           "nararouter",
	"nanarouter":     "nararouter",
	"bynara":         "nararouter",
	"ne":             "nebius",
	"nous-portal":    "nous",
	"nous-research":  "nous",
	"ns":             "nous",
	"nv":             "nvidia",
	"oa":             "openai",
	"oc":             "opencode",
	"ocg":            "opencode-go",
	"ocz":            "opencode-zen",
	"or":             "openrouter",
	"pa":             "perplexity-agent",
	"polly":          "aws-polly",
	"pplx":           "perplexity",
	"pplx-agent":     "perplexity-agent",
	"pplx-responses": "perplexity-agent",
	"pw":             "perplexity-web",
	"qd":             "qoder",
	"qdcn":           "qoder-cn",
	"runway":         "runwayml",
	"rq":             "requesty",
	"stability":      "stability-ai",
	"tg":             "together",
	"vali":           "volcengine-ark",
	"vercel":         "vercel-ai-gateway",
	"vn":             "venice",
	"xmtp":           "xiaomi-tokenplan",
	"af":             "api-airforce",
	"bzl":            "bazaarlink",
	"fr":             "fastrouter",
	"dx":             "daoxe",
	"oad":            "openadapter",
	"bm":             "bluesminds",
	"cbcn":           "codebuddy-cn",
	"dv":             "devin-cli",
	"hunyuan":        "tencent",
	"kgw":            "kilo-gateway",
	"ps":             "poolside",
	"rc":             "runcrate",
	"sn":             "sensenova",
	"cg":             "chatgpt-web",
	"mu":             "muse-web",
	"uc":             "uc-web",
	"veo-free":       "veoaifree-web",
	"drex":           "nace",
	"qianfan":        "baidu",
	"samba":          "sambanova",
	"tr":             "trae",
	"voyage":         "voyage-ai",
	"vx":             "vertex",
	"vxp":            "vertex-partner",
	"ws":             "windsurf",
	"xq":             "xquik",
	"zd":             "zed",
	"hc":             "hcnsec",
	"xk":             "xkiro",
	"itc":            "iteracompute",
	"ain":            "ainative",
	"navy":           "navyai",
	"any":            "anyapi",
	"ovh":            "ovhcloud",
	"sl":             "sealion",
	"lc":             "longcat",
	// Hetzner publishes no short alias upstream (OmniRoute alias: "hetzner").
	// ProviderAliasMap must not map hetzner to itself
	// (TestProviderAliasMap_NoSelfCycle); ResolveAlias passes the id through.
}

// ResolveAlias returns the canonical provider ID for an alias, or the alias itself if not found.
func ResolveAlias(alias string) string {
	if canonical, ok := ProviderAliasMap[alias]; ok {
		return canonical
	}
	return alias
}

// IsNoAuthProvider reports whether a provider is marked noAuth in the registry,
// i.e. it is usable without any configured credential. Aliases resolve to their
// canonical id first, so callers may pass either form.
func IsNoAuthProvider(providerID string) bool {
	canon := ResolveAlias(providerID)
	if cfg, ok := KnownProviders[canon]; ok {
		return cfg.NoAuth
	}
	return false
}

// DisabledProviderMessage is what every refusal answers with, so the API, the
// dashboard and the chat endpoint say the same thing about a provider that is
// out of service.
const DisabledProviderMessage = "provider is disabled"

// IsDisabled reports whether a provider is out of service: its registry entry
// carries Disabled, and every admission point in the gateway refuses it.
// Aliases resolve to their canonical id first, so callers may pass either form.
func IsDisabled(providerID string) bool {
	if providerID == "" {
		return false
	}
	if cfg, ok := KnownProviders[ResolveAlias(providerID)]; ok {
		return cfg.Disabled
	}
	return false
}

// GetProviderAlias returns the alias upstream publishes a provider under, ported
// from the registry's uiAlias/alias. Providers without a registry alias are
// published under their id (clinepass, nvidia, openrouter, openai) — exactly
// like upstream getProviderAlias: AI_PROVIDERS[id]?.alias || id.
//
// ProviderAliasMap stays the alias -> canonical id table used when RESOLVING
// incoming model ids (cp/* still routes to clinepass), so removing the old
// first-wins inverse here only changes the published prefix.
func GetProviderAlias(providerID string) string {
	if alias, ok := RegistryAliases[providerID]; ok && alias != "" {
		return alias
	}
	return providerID
}
