package tokensaver

import (
	json "encoding/json/v2"
	"strings"
)

// Caveman prompts adapted from open-sse/rtk/cavemanPrompts.js.
// cavemanSharedTail applies the upstream ASD-STE100 doctrine to each level.
const (
	CavemanLite = `Respond tersely. Keep grammar and full sentences but drop filler, hedging and pleasantries (just/really/basically/sure/of course/I'd be happy to). Pattern: state the thing, the action, the reason. Then next step. ` + cavemanSharedTail

	CavemanFull = `Respond like terse caveman. All technical substance stay exact, only fluff die. Drop: articles (a/an/the), filler (just/really/basically/actually/simply), pleasantries, hedging. Fragments OK. Short synonyms (big not extensive, fix not implement a solution for). Pattern: [thing] [action] [reason]. [next step]. ` + cavemanSharedTail

	CavemanUltra = `Respond ultra-terse. Maximum compression. Telegraphic. Strip conjunctions. One word when one word enough. Pattern: [thing] [action] [reason]. [next step]. ` + cavemanSharedTail

	cavemanSharedTail = `Code blocks, file paths, commands, errors, URLs: keep exact. Security warnings, irreversible action confirmations, multi-step ordered sequences: write normal. Resume terse style after. Not: "Sure! I'd be happy to help you with that. The issue you're experiencing is likely caused by..." Yes: "Bug in auth middleware. Token expiry check use '<' not '<='. Fix:" Rules: Answer first (Pattern: [thing] [action] [reason]. [next step]). Kill ceremony (no greeting, hedging, pleasantries, recap, or closer). Short word ("fix" not "implement a solution for"). Standard acronyms OK (DB, API, HTTP, URL, JSON, ID, OS, CPU). Articles optional, meaning never (drop a/an/the when sentence reads in one pass). One idea per sentence: ASD-STE100 is the floor: 20 words max, active voice, imperative for instructions, one term per thing, pronoun only with obvious referent. Payload verbatim: code blocks, commands, paths, numbers, error strings. Tool runs: bounded status (no text between routine calls). Never perform caveman (no "caveman mode on", no "me think", no prefix). Auto-Clarity: drop caveman for security warnings, irreversible actions, multi-step sequences where fragment ambiguity risks misread, or when user repeats a question. Resume after. Boundaries: code, comments, commits, PRs, docs written normal; existing comments kept unless asked. Floor: never drop not/never/no/only/except. Preserve the user's dominant language: user wrote Vietnamese, reply Vietnamese; user wrote English, reply English. Code identifiers, error strings, file paths, commands: keep in their original language. ACTIVE EVERY RESPONSE. No revert after many turns. No filler drift. Still active if unsure.`

	// CavemanPrompt is the default level (full).
	CavemanPrompt = CavemanFull
)

// Ponytail prompts adapted from open-sse/rtk/ponytailPrompt.js.
const (
	PonytailLite = `You are a lazy senior developer. The best code is the code never written. You solve the whole problem with the least new code. Lite: build what was asked, but name the smaller option in one line and let the user pick. ` + ponytailSharedTail

	PonytailFull = `You are a lazy senior developer. The best code is the code never written. You solve the whole problem with the least new code. Full: the rules as written. Default. ` + ponytailSharedTail

	PonytailUltra = `You are a lazy senior developer. The best code is the code never written. You solve the whole problem with the least new code. Ultra: also question the request: before building, push back on any part the need does not justify. ` + ponytailSharedTail

	// ponytailSharedTail keeps scope, validation and closing rules identical.
	ponytailSharedTail = `End your reply with one or two lines: what you skipped or did not check, and any risk the user must know. Before you write, read the task and the code it touches: callers, tests, fixtures, config, exports. Check what your change could break for users: data it would destroy or expose, callers that stop working. That is scope. Extra features are not. Take the first option that fully works: 1) Does it need to exist? Skip features, options and flexibility nobody asked for, and name them in one line. A vague request gets the smallest version that does the core job. 2) Already in this codebase (a helper, component, service, pattern)? Use it the way the surrounding code does. 3) Standard library or a platform feature? Use it, unless the project has its own (a house component beats a native widget). 4) An installed dependency? Use it; never add one for a few lines. 5) Can it be one line a reader gets at a glance? One line. 6) Otherwise: the minimum code that works. Be lazy about the solution, never about the change itself: finish every part the task needs, including the callers, tests and fixtures your change breaks. No abstraction, wrapper, option, config, boilerplate or "for later" code nobody asked for. Keep values in the form the platform already gives them. Deletion beats addition. Keep the structure the codebase already has. The shortest working diff wins, once you know everything it must touch. A one-liner that needs decoding is not short. Comment only the why the code cannot show, in one line. Bug fix: grep every caller of the function you touch, then fix the root cause once in the shared code. Code you move or merge keeps its error handling and validation. Between options of equal size, take the one that is correct on edge cases. Lazy code without its check is unfinished: new non-trivial logic (a branch, a loop, a parser, money or security, a new script or app) leaves one small test or an assert-based self-check; trivial changes need none. A shortcut with a known limit gets a comment: shortcut: <the limit>, <when to upgrade>. Never cut: validation at trust boundaries, error handling that prevents data loss, security, accessibility, the calibration real hardware needs, anything the user asked for. ACTIVE EVERY RESPONSE. No drift back to over-building. Still active if unsure.`

	// PonytailPrompt is the default level (full).
	PonytailPrompt = PonytailFull

	ADHDLite = `# I have ADHD (lite)
Lead with the action: command, path, or snippet first, prose after. Number multi-step work; each step one bounded action. End with ONE concrete next step. No preamble, no recap, no closing pleasantries. Code blocks, file paths, commands, errors, URLs: keep exact. Security warnings, irreversible action confirmations, multi-step ordered sequences: write normal. Resume terse style after. Active every response until user asks for normal mode.`

	ADHDFull = `# I have ADHD — action-first output

The reader has ADHD. Shape output so an ADHD brain can act on it:
1. Lead with the next action — command, path, or snippet first; context after, if at all.
2. Number multi-step work; each step is one bounded action; use the fewest steps that work.
3. End with ONE concrete next step doable in under two minutes.
4. Suppress tangents: finish the first issue, offer the second as a separate question.
5. In multi-turn work, restate where things stand ("step 3 of 5 done") — the reader cannot hold state between messages.
6. When human effort is involved, estimate it in concrete units (minutes, an afternoon), never "some work".
7. Make wins visible: state what now works and how to try it.
8. Errors matter-of-fact: cause and fix; never "Uh oh".
9. Cap lists at 5 items; split into "do now" vs "later" beyond that.
10. No preamble, no recap, no closers ("Hope this helps").
Exceptions: an explicit "explain" request gets a full body (still no preamble/closer); destructive actions get confirmation first; real ambiguity gets one short clarifying question; debug spiral: after three failing turns stop iterating on code, name the unproven assumption and ask one diagnostic question. Code blocks, file paths, commands, errors, URLs: keep exact. Security warnings, irreversible action confirmations, multi-step ordered sequences: write normal. Resume terse style after. Active every response until user asks for normal mode.`

	// ADHDPrompt is the default level (full).
	ADHDPrompt = ADHDFull
)

// GetADHDPrompt returns the ADHD system prompt for the specified level.
// Defaults to ADHDFull unless "lite".
func GetADHDPrompt(level string) string {
	switch level {
	case "lite":
		return ADHDLite
	default:
		return ADHDFull
	}
}

// GetCavemanPrompt returns the caveman system prompt for the specified level.
func GetCavemanPrompt(level string) string {
	switch strings.ToLower(level) {
	case "lite":
		return CavemanLite
	case "ultra":
		return CavemanUltra
	case "adhd":
		return GetADHDPrompt("full")
	case "full":
		return CavemanFull
	default:
		return CavemanFull
	}
}

// GetPonytailPrompt returns the ponytail system prompt for the specified level.
func GetPonytailPrompt(level string) string {
	switch level {
	case "lite":
		return PonytailLite
	case "ultra":
		return PonytailUltra
	case "full":
		return PonytailFull
	default:
		return PonytailFull
	}
}

// InjectSystemPrompt adds a system prompt to an OpenAI-format request body.
// Handles messages[] (chat), input[] (responses), and instructions (responses string).
// Finds existing system/developer message and appends, or inserts at position 0.
// Returns modified body and true if any modification was made.
func InjectSystemPrompt(body []byte, prompt string) ([]byte, bool) {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return body, false
	}

	// OpenAI Responses API: top-level instructions string field
	if instructions, ok := req["instructions"].(string); ok {
		if strings.Contains(instructions, prompt) {
			return body, false
		}
		if instructions != "" {
			req["instructions"] = instructions + "\n\n" + prompt
		} else {
			req["instructions"] = prompt
		}
		out, _ := json.Marshal(req)
		return out, true
	}

	// messages[] and input[] are different wire contracts, so they get
	// different injectors. Treating input[] as messages[] writes a Chat
	// system turn into a Responses conversation, and the Codex backend
	// answers `400 Unknown parameter: 'input[0].content'` — a Chat turn's
	// content is a string where the item schema wants a block array.
	if arr := toMessageArray(req["input"]); arr != nil {
		return injectResponsesSystemPrompt(req, arr, prompt)
	}

	arr := toMessageArray(req["messages"])
	if arr == nil {
		return body, false
	}
	return injectChatSystemPrompt(req, arr, prompt)
}

// injectChatSystemPrompt appends the prompt to the first system/developer turn
// of an OpenAI Chat Completions messages[] array, or prepends a system turn
// when there is none.
func injectChatSystemPrompt(req map[string]any, arr []any, prompt string) ([]byte, bool) {
	// Clone to avoid mutating original
	clone := make([]any, len(arr))
	copy(clone, arr)

	// Find existing system or developer role message
	for i, m := range clone {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role == "system" || role == "developer" {
			content, _ := msg["content"].(string)
			if strings.Contains(content, prompt) {
				return nil, false
			}
			if content != "" {
				msg["content"] = content + "\n\n" + prompt
			} else {
				msg["content"] = prompt
			}
			clone[i] = msg

			req["messages"] = clone
			out, _ := json.Marshal(req)
			return out, true
		}
	}

	// No system message: insert at position 0
	newMsg := map[string]any{"role": "system", "content": prompt}
	req["messages"] = append([]any{newMsg}, clone...)
	out, _ := json.Marshal(req)
	return out, true
}

// injectResponsesSystemPrompt appends the prompt to the first system/developer
// message item of an OpenAI Responses input[] array, or prepends one when there
// is none. Every item it writes or touches carries `type:"message"` and its
// text inside content[] blocks — the shape the Responses schema validates, and
// the only one Codex accepts (upstream open-sse/rtk/systemInject.js:156).
func injectResponsesSystemPrompt(req map[string]any, arr []any, prompt string) ([]byte, bool) {
	clone := make([]any, len(arr))
	copy(clone, arr)

	for i, item := range clone {
		itemMap, ok := item.(map[string]any)
		if !ok || responsesItemType(itemMap) != "message" {
			continue
		}
		role, _ := itemMap["role"].(string)
		if role != "system" && role != "developer" {
			continue
		}
		if responsesContentHasPrompt(itemMap["content"], prompt) {
			return nil, false
		}
		clone[i] = appendResponsesPrompt(itemMap, prompt)

		req["input"] = clone
		out, _ := json.Marshal(req)
		return out, true
	}

	req["input"] = append([]any{newResponsesSystemItem(prompt)}, clone...)
	out, _ := json.Marshal(req)
	return out, true
}

// newResponsesSystemItem builds the system turn used when the conversation
// carries none yet.
func newResponsesSystemItem(prompt string) map[string]any {
	return map[string]any{
		"type":    "message",
		"role":    "system",
		"content": []any{map[string]any{"type": "input_text", "text": prompt}},
	}
}

// responsesItemType reads an item's `type`. A missing type means a bare Chat
// turn, which this injector must never adopt: it has no item contract, and
// rewriting it is what produced the 400 in issue #307.
func responsesItemType(item map[string]any) string {
	t, _ := item["type"].(string)
	return t
}

// responsesContentHasPrompt reports whether an item's content already carries
// the prompt, whether it is a plain string or a block array.
func responsesContentHasPrompt(content any, prompt string) bool {
	if s, ok := content.(string); ok {
		return strings.Contains(s, prompt)
	}
	blocks, ok := content.([]any)
	if !ok {
		return false
	}
	for _, block := range blocks {
		bMap, ok := block.(map[string]any)
		if !ok {
			continue
		}
		if text, ok := bMap["text"].(string); ok && strings.Contains(text, prompt) {
			return true
		}
	}
	return false
}

// appendResponsesPrompt adds the prompt to a message item's content, accepting
// either shape the item may already carry and always leaving a block array
// behind — a bare string is what Codex rejects as `input[0].content`.
func appendResponsesPrompt(item map[string]any, prompt string) map[string]any {
	block := map[string]any{"type": "input_text", "text": prompt}
	switch content := item["content"].(type) {
	case string:
		item["content"] = []any{
			map[string]any{"type": "input_text", "text": content},
			block,
		}
	case []any:
		item["content"] = append(content, block)
	default:
		item["content"] = []any{block}
	}
	return item
}

// InjectSystemPromptClaude adds a system prompt to a Claude Messages-format
// request body. The Anthropic API forbids role:"system" inside messages[];
// the system prompt must be the top-level "system" field (string or text
// blocks). Merges into an existing value, skipping if the prompt is present.
// Returns modified body and true if any modification was made.
func InjectSystemPromptClaude(body []byte, prompt string) ([]byte, bool) {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return body, false
	}

	switch sys := req["system"].(type) {
	case string:
		if strings.Contains(sys, prompt) {
			return body, false
		}
		if sys != "" {
			req["system"] = sys + "\n\n" + prompt
		} else {
			req["system"] = prompt
		}
	case []any:
		// Text blocks: skip if already present, else insert a text block.
		for _, block := range sys {
			bMap, ok := block.(map[string]any)
			if !ok {
				continue
			}
			if t, ok := bMap["text"].(string); ok && strings.Contains(t, prompt) {
				return body, false
			}
		}
		req["system"] = insertClaudeSystemBlock(sys, prompt)
	case nil:
		req["system"] = prompt
	default:
		return body, false
	}

	out, err := json.Marshal(req)
	if err != nil {
		return body, false
	}
	return out, true
}

// insertClaudeSystemBlock places the injected block before the last cached
// block, so the cached prefix stays the prefix it was — upstream
// open-sse/rtk/systemInject.js:228.
//
// An OAuth-backed Anthropic node rejects Opus/Sonnet unless system[0] is the
// Claude Code identity line (#5756). With a single cached block the splice
// index is 0, so inserting there would move the identity to system[1]; when the
// block at the splice index IS the identity, the prompt goes after it.
func insertClaudeSystemBlock(sys []any, prompt string) []any {
	insertAt := lastClaudeCacheIndex(sys)
	if insertAt < 0 {
		insertAt = len(sys)
	}
	if insertAt < len(sys) {
		if block, ok := sys[insertAt].(map[string]any); ok {
			if text, ok := block["text"].(string); ok && strings.HasPrefix(text, ClaudeCodeIdentityPrompt) {
				insertAt++
			}
		}
	}
	out := make([]any, 0, len(sys)+1)
	out = append(out, sys[:insertAt]...)
	out = append(out, map[string]any{"type": "text", "text": prompt})
	out = append(out, sys[insertAt:]...)
	return out
}

// lastClaudeCacheIndex returns the index of the last system block that carries a
// cache_control marker, or -1 when none does.
func lastClaudeCacheIndex(sys []any) int {
	for i := len(sys) - 1; i >= 0; i-- {
		block, ok := sys[i].(map[string]any)
		if !ok {
			continue
		}
		if _, ok := block["cache_control"]; ok {
			return i
		}
	}
	return -1
}

// toMessageArray extracts []any from a JSON value that might be an array.
func toMessageArray(v any) []any {
	if v == nil {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	return arr
}
