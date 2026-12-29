package translator

import (
	"context"
	json "encoding/json/v2"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Shared fixtures for the Codex namespace contract (odd/tasks/codex-namespaced-tools.md).
var nsParameters = map[string]any{
	"type":       "object",
	"properties": map[string]any{"message": map[string]any{"type": "string"}},
	"required":   []any{"message"},
}

func nsSpawn() map[string]any {
	return map[string]any{
		"type":        "function",
		"name":        "spawn_agent",
		"description": "Spawn an agent",
		"parameters":  nsParameters,
		"strict":      true,
	}
}

func nsExec() map[string]any {
	return map[string]any{
		"type":   "custom",
		"name":   "exec",
		"format": map[string]any{"syntax": "lark", "definition": "start: /.+/"},
	}
}

func nsGroup(name string, tools ...map[string]any) map[string]any {
	children := make([]any, 0, len(tools))
	for _, tool := range tools {
		children = append(children, tool)
	}
	return map[string]any{"type": "namespace", "name": name, "tools": children}
}

func nsLite(groups ...map[string]any) map[string]any {
	children := make([]any, 0, len(groups))
	for _, group := range groups {
		children = append(children, group)
	}
	return map[string]any{"type": "additional_tools", "role": "developer", "tools": children}
}

func nsUser() map[string]any {
	return map[string]any{"role": "user", "content": "Test"}
}

func nsBody(t *testing.T, body map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return raw
}

func nsTranslate(t *testing.T, body map[string]any) *ResponsesRequestResult {
	t.Helper()
	result, err := ResponsesToChatRequest(nsBody(t, body))
	if err != nil {
		t.Fatalf("ResponsesToChatRequest: %v", err)
	}
	if result == nil {
		t.Fatal("ResponsesToChatRequest returned no result")
	}
	return result
}

// nsConvertedTools decodes the converted body and returns its tools array.
func nsConvertedTools(t *testing.T, result *ResponsesRequestResult) []map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(result.Body, &out); err != nil {
		t.Fatalf("unmarshal converted body: %v", err)
	}
	raw, _ := out["tools"].([]any)
	tools := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		tool, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("tool = %T, want an object", item)
		}
		tools = append(tools, tool)
	}
	return tools
}

func nsFunctionOf(t *testing.T, tool map[string]any) map[string]any {
	t.Helper()
	fn, ok := tool["function"].(map[string]any)
	if !ok {
		t.Fatalf("tool = %v, want a Chat function declaration", tool)
	}
	return fn
}

func nsNames(t *testing.T, result *ResponsesRequestResult) []string {
	t.Helper()
	tools := nsConvertedTools(t, result)
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		name, _ := nsFunctionOf(t, tool)["name"].(string)
		names = append(names, name)
	}
	return names
}

// nsReplay hands a Chat Completions tool call answer back through the Responses
// conversion with the request metadata, returning the first output item.
func nsReplay(t *testing.T, result *ResponsesRequestResult, name, args string) map[string]any {
	t.Helper()
	raw := nsBody(t, map[string]any{
		"id": "chatcmpl-1",
		"choices": []any{map[string]any{
			"index": 0,
			"message": map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id": "call_1", "index": 0, "type": "function",
					"function": map[string]any{"name": name, "arguments": args},
				}},
			},
			"finish_reason": "tool_calls",
		}},
	})
	ctx := WithResponsesToolNamespaces(context.Background(), result.ToolNamespaces)
	ctx = WithCustomToolNames(ctx, result.CustomToolNames)
	out, err := ChatResponseToResponsesWithContext(ctx, raw)
	if err != nil {
		t.Fatalf("ChatResponseToResponsesWithContext: %v", err)
	}
	var response struct {
		Output []map[string]any `json:"output"`
	}
	if err := json.Unmarshal(out, &response); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(response.Output) == 0 {
		t.Fatalf("no output items in %s", out)
	}
	return response.Output[0]
}

// nsStreamEvents replays Chat chunks through the Responses stream translator
// with the request's tool metadata installed, then flushes. providerAliases is
// the provider-side rename map (sent name -> declared name), folded in the same
// way the bridge folds it from context.
func nsStreamEvents(result *ResponsesRequestResult, providerAliases map[string]string, chunks ...*OpenAIChunk) []ResponsesEvent {
	state := InitResponsesState("test-model", true)
	state.SetCustomToolNames(result.CustomToolNames)
	ctx := WithResponsesToolNamespaces(context.Background(), result.ToolNamespaces)
	if len(providerAliases) > 0 {
		ctx = WithToolNameMap(ctx, providerAliases)
	}
	state.SetToolNamespaces(ResponsesToolNamespacesFrom(ctx))
	var events []ResponsesEvent
	for _, chunk := range chunks {
		events = append(events, TranslateOpenAIToResponses(chunk, state)...)
	}
	return append(events, FlushResponses(state)...)
}

func nsToolChunk(index int, id, name, args string) *OpenAIChunk {
	call := OpenAIToolCallStream{Index: &index, ID: id}
	if name != "" || args != "" {
		call.Function = &OpenAIFunctionStream{Name: name, Arguments: args}
	}
	return &OpenAIChunk{Choices: []OpenAIChoice{{Delta: OpenAIDelta{ToolCalls: []OpenAIToolCallStream{call}}}}}
}

func nsFinishChunk() *OpenAIChunk {
	return &OpenAIChunk{Choices: []OpenAIChoice{{FinishReason: strPtr("tool_calls")}}}
}

// nsAssertFields checks the fields a case names, reporting the whole object on
// a mismatch so a failure stays diagnosable.
func nsAssertFields(t *testing.T, label string, got, want map[string]any) {
	t.Helper()
	for key, value := range want {
		if !reflect.DeepEqual(got[key], value) {
			t.Errorf("%s[%q] = %v, want %v (got %v)", label, key, got[key], value, got)
		}
	}
}

var nsExecIdentity = map[string]any{
	"name":      "exec",
	"namespace": "functions",
	"type":      "custom_tool_call",
	"call_id":   "call_1",
	"input":     "text(1);",
}

func nsExecArgs(t *testing.T) string {
	t.Helper()
	return string(nsBody(t, map[string]any{"input": "text(1);"}))
}

// S1: namespace groups are flattened from both declaration locations.
func TestResponsesNamespaces_S1FlattensBothDeclarationLocations(t *testing.T) {
	t.Run("top-level tools and additional_tools", func(t *testing.T) {
		out := nsTranslate(t, map[string]any{
			"tools": []any{nsGroup("collaboration", nsSpawn())},
			"input": []any{nsLite(nsGroup("functions", nsExec())), nsUser()},
		})
		tools := nsConvertedTools(t, out)
		if len(tools) != 2 {
			t.Fatalf("tools = %v, want the child of each declaration location", tools)
		}
		spawn := nsFunctionOf(t, tools[0])
		nsAssertFields(t, "spawn", spawn, map[string]any{
			"parameters": nsParameters,
			"strict":     true,
		})
		if desc, _ := spawn["description"].(string); !strings.Contains(desc, "Spawn an agent") {
			t.Errorf("spawn description = %q, want the child description", desc)
		}
		exec := nsFunctionOf(t, tools[1])
		if desc, _ := exec["description"].(string); !strings.Contains(desc, "start: /.+/") {
			t.Errorf("exec description = %q, want the custom grammar", desc)
		}
		required, _ := exec["parameters"].(map[string]any)["required"].([]any)
		if len(required) != 1 || required[0] != "input" {
			t.Errorf("exec parameters.required = %v, want [input]", required)
		}
		for _, name := range nsNames(t, out) {
			if name == "functions" {
				t.Errorf("namespace name emitted as a tool: %v", nsNames(t, out))
			}
		}
	})
	t.Run("only additional_tools declared", func(t *testing.T) {
		out := nsTranslate(t, map[string]any{
			"input": []any{nsLite(nsGroup("collaboration", nsSpawn())), nsUser()},
		})
		if names := nsNames(t, out); len(names) != 1 {
			t.Fatalf("names = %v, want the additional_tools child flattened", names)
		}
	})
}

// S2: a flattened tool keeps its child's schema, description, strictness and
// custom grammar; the namespace name is never a tool.
func TestResponsesNamespaces_S2FlattenedToolKeepsChildContract(t *testing.T) {
	out := nsTranslate(t, map[string]any{
		"tools": []any{nsGroup("functions", nsExec(), nsSpawn())},
		"input": []any{nsUser()},
	})
	tools := nsConvertedTools(t, out)
	if len(tools) != 2 {
		t.Fatalf("tools = %v, want both children flattened", tools)
	}
	exec := nsFunctionOf(t, tools[0])
	nsAssertFields(t, "exec", exec, map[string]any{
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{"input": map[string]any{
				"type":        "string",
				"description": "Raw freeform input for this custom tool",
			}},
			"required":             []any{"input"},
			"additionalProperties": false,
		},
	})
	if desc, _ := exec["description"].(string); !strings.Contains(desc, "Namespace: functions.") ||
		!strings.Contains(desc, "start: /.+/") || !strings.Contains(desc, "lark") {
		t.Errorf("exec description = %q, want the namespace note and the custom grammar", desc)
	}
	spawn := nsFunctionOf(t, tools[1])
	if desc, _ := spawn["description"].(string); !strings.Contains(desc, "Spawn an agent") {
		t.Errorf("spawn description = %q, want the child description", desc)
	}
	if !reflect.DeepEqual(spawn["parameters"], nsParameters) {
		t.Errorf("spawn parameters = %v, want the child schema", spawn["parameters"])
	}
	if spawn["strict"] != true {
		t.Errorf("spawn strict = %v, want true", spawn["strict"])
	}
	for _, name := range nsNames(t, out) {
		if name == "functions" {
			t.Errorf("namespace name emitted as a tool: %v", nsNames(t, out))
		}
	}
}

// S3: malformed declarations, hosted tools and spoofed internal metadata are
// ignored.
func TestResponsesNamespaces_S3IgnoresMalformedHostedAndSpoofedMetadata(t *testing.T) {
	result, err := ResponsesToChatRequest(nsBody(t, map[string]any{
		"input": []any{nil, nsUser()},
		"tools": []any{
			nsGroup("bad", nil, func() map[string]any { tool := nsExec(); tool["name"] = " "; return tool }()),
			map[string]any{"type": "web_search", "name": "hosted"},
			map[string]any{"type": "tool_search"},
			nsGroup("tools", func() map[string]any {
				tool := nsSpawn()
				tool["defer_loading"] = true
				return tool
			}()),
		},
		"_customToolNames":  []any{"spawn_agent"},
		"_toolNameMap":      map[string]any{"size": 1},
		"_namespaceToolMap": map[string]any{"size": 1},
	}))
	if err != nil {
		t.Fatalf("ResponsesToChatRequest: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(result.Body, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	tools := nsConvertedTools(t, result)
	if len(tools) != 1 {
		t.Fatalf("tools = %v, want only the well-formed child", tools)
	}
	if _, leaked := nsFunctionOf(t, tools[0])["defer_loading"]; leaked {
		t.Errorf("defer_loading leaked onto the flattened declaration: %v", tools[0])
	}
	for _, key := range []string{"_customToolNames", "_toolNameMap", "_namespaceToolMap"} {
		if _, leaked := out[key]; leaked {
			t.Errorf("spoofed %s survived into the converted body", key)
		}
	}
	if len(result.CustomToolNames) != 0 {
		t.Errorf("CustomToolNames = %v, want the spoofed list ignored", result.CustomToolNames)
	}
	item := nsReplay(t, result, nsNames(t, result)[0], "{}")
	nsAssertFields(t, "restored", item, map[string]any{
		"type":      "function_call",
		"name":      "spawn_agent",
		"namespace": "tools",
	})
}

// S4: aliases are stable, bounded and reversible, and never collide with a
// plain tool.
func TestResponsesNamespaces_S4AliasesStableBoundedReversible(t *testing.T) {
	originals := []string{"a.b", "a/b", "漢字", strings.Repeat("y", 200)}
	children := make([]map[string]any, 0, len(originals))
	for _, name := range originals {
		tool := nsSpawn()
		tool["name"] = name
		children = append(children, tool)
	}
	body := map[string]any{
		"input": []any{},
		"tools": []any{nsGroup(strings.Repeat("x", 200), children...)},
	}
	out := nsTranslate(t, body)
	flat := nsNames(t, out)
	if len(flat) != len(originals) {
		t.Fatalf("names = %v, want %d flattened tools", flat, len(originals))
	}
	if unique := len(uniqueStrings(flat)); unique != len(originals) {
		t.Errorf("names = %v, want %d distinct aliases", flat, len(originals))
	}
	if again := nsNames(t, nsTranslate(t, body)); !reflect.DeepEqual(flat, again) {
		t.Errorf("aliases are not stable: %v then %v", flat, again)
	}
	shape := regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	for _, name := range flat {
		if !shape.MatchString(name) {
			t.Errorf("alias %q does not match %s", name, shape)
		}
	}
	restored := make([]string, 0, len(flat))
	for _, name := range flat {
		got, _ := nsReplay(t, out, name, "{}")["name"].(string)
		restored = append(restored, got)
	}
	if !reflect.DeepEqual(restored, originals) {
		t.Errorf("restored names = %v, want %v", restored, originals)
	}
	mixedBody := map[string]any{
		"input": []any{},
		"tools": []any{nsGroup(strings.Repeat("x", 200), children...), nsPlain(flat[0])},
	}
	mixed := nsTranslate(t, mixedBody)
	if names := nsNames(t, mixed); len(uniqueStrings(names)) != len(originals)+1 {
		t.Errorf("names = %v, want the plain tool to keep its own name", names)
	}
	plain := nsReplay(t, mixed, flat[0], "{}")
	if _, namespaced := plain["namespace"]; namespaced {
		t.Errorf("plain tool restored as namespaced: %v", plain)
	}
	if plain["name"] != flat[0] {
		t.Errorf("plain tool name = %v, want %q", plain["name"], flat[0])
	}
}

func nsPlain(name string) map[string]any {
	tool := nsSpawn()
	tool["name"] = name
	return tool
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// S5: repeated declarations are deduplicated without guessing between groups or
// plain tools.
func TestResponsesNamespaces_S5DeduplicatesWithoutGuessing(t *testing.T) {
	exec := func() map[string]any { return nsExec() }
	out := nsTranslate(t, map[string]any{
		"input": []any{nsLite(nsGroup("functions", exec())), nsUser()},
		"tools": []any{
			nsGroup("functions", exec()),
			nsGroup("other", exec()),
			nsPlain("functions.exec"),
		},
	})
	names := nsNames(t, out)
	if len(names) != 3 {
		t.Fatalf("names = %v, want the two namespaced children plus the plain tool", names)
	}
	args := nsExecArgs(t)
	nsAssertFields(t, "first", nsReplay(t, out, names[0], args), nsExecIdentity)
	if got := nsReplay(t, out, names[1], args)["namespace"]; got != "other" {
		t.Errorf("second namespace = %v, want other", got)
	}
	if item := nsReplay(t, out, "exec", args); item["namespace"] != nil {
		t.Errorf("ambiguous spelling restored a namespace: %v", item)
	}
	plain := nsReplay(t, out, "functions.exec", args)
	nsAssertFields(t, "plain", plain, map[string]any{"name": "functions.exec", "type": "function_call"})
	if _, namespaced := plain["namespace"]; namespaced {
		t.Errorf("plain tool named like an alias became namespaced: %v", plain)
	}
}

// S6: named function and custom choices and replayed calls carry the same alias,
// even before the declaration.
func TestResponsesNamespaces_S6MapsNamedChoicesAndReplayBeforeDeclaration(t *testing.T) {
	for _, tt := range []struct {
		name   string
		kind   string
		tool   map[string]any
		item   string
		output string
	}{
		{"function", "function", nsSpawn(), "function_call", "function_call_output"},
		{"custom", "custom", nsExec(), "custom_tool_call", "custom_tool_call_output"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			choice := map[string]any{"type": tt.kind, "namespace": "functions", "name": tt.tool["name"]}
			history := map[string]any{
				"type": tt.item, "namespace": "functions", "name": tt.tool["name"],
				"call_id": "old", "input": "x", "arguments": "{}",
			}
			out := nsTranslate(t, map[string]any{
				"tool_choice": choice,
				"input": []any{
					history,
					map[string]any{"type": tt.output, "call_id": "old", "output": "ok"},
					nsLite(nsGroup("functions", tt.tool)),
					nsUser(),
				},
			})
			alias := nsNames(t, out)[0]
			var converted map[string]any
			if err := json.Unmarshal(out.Body, &converted); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			wantChoice := map[string]any{"type": "function", "function": map[string]any{"name": alias}}
			if !reflect.DeepEqual(converted["tool_choice"], wantChoice) {
				t.Errorf("tool_choice = %v, want %v", converted["tool_choice"], wantChoice)
			}
			messages, _ := converted["messages"].([]any)
			if len(messages) < 2 {
				t.Fatalf("messages = %v, want the replayed call and its result", messages)
			}
			first, _ := messages[0].(map[string]any)
			calls, _ := first["tool_calls"].([]any)
			if len(calls) != 1 {
				t.Fatalf("messages[0].tool_calls = %v, want the replayed call", first["tool_calls"])
			}
			callName := calls[0].(map[string]any)["function"].(map[string]any)["name"]
			if callName != alias {
				t.Errorf("replayed call name = %v, want the declared alias %v", callName, alias)
			}
			nsAssertFields(t, "tool result", messages[1].(map[string]any), map[string]any{
				"role": "tool", "tool_call_id": "old", "content": "ok",
			})
		})
	}
}

// S7: invalid or conflicting choices are rejected, and native Responses bodies
// are never flattened.
func TestResponsesNamespaces_S7RejectsInvalidChoicesAndConflicts(t *testing.T) {
	body := func() map[string]any {
		return map[string]any{"input": []any{nsLite(nsGroup("functions", nsExec())), nsUser()}}
	}
	for _, target := range []string{"openai", "claude", "gemini"} {
		t.Run("rejects for "+target, func(t *testing.T) {
			// One Responses→Chat conversion serves every Chat-shaped target, so
			// the rejection has to hold before any of them is dispatched.
			conflict := body()
			conflict["tools"] = []any{nsGroup("functions", nsPlain("exec"))}
			if result, err := ResponsesToChatRequest(nsBody(t, conflict)); err == nil && result != nil {
				t.Errorf("conflicting declarations produced a converted body: %s", result.Body)
			}
			for _, name := range []string{"", "missing", "exec"} {
				invalid := body()
				invalid["tool_choice"] = map[string]any{"type": "function", "namespace": "functions", "name": name}
				if result, err := ResponsesToChatRequest(nsBody(t, invalid)); err == nil && result != nil {
					t.Errorf("choice %q produced a converted body: %s", name, result.Body)
				}
			}
		})
	}
	t.Run("does not flatten without a conversion", func(t *testing.T) {
		// A body the gateway relays natively (no input to convert) keeps its
		// namespace groups untouched and produces no flattened identities.
		result := nsTranslate(t, map[string]any{
			"tools": []any{nsGroup("collaboration", nsSpawn())},
		})
		if result.Converted {
			t.Error("a body with no input was converted")
		}
		if len(result.ToolNamespaces) != 0 {
			t.Errorf("ToolNamespaces = %v, want no flattened identities", result.ToolNamespaces)
		}
		if strings.Contains(string(result.Body), "ns_") {
			t.Errorf("namespace group was flattened into the native body: %s", result.Body)
		}
	})
}

// S8: the response leg restores the namespaced identity before classifying the
// tool, including provider aliases and fragmented streams.
func TestResponsesNamespaces_S8RestoresIdentityOnResponseLeg(t *testing.T) {
	t.Run("custom tool", func(t *testing.T) {
		out := nsTranslate(t, map[string]any{
			"input": []any{nsLite(nsGroup("functions", nsExec())), nsUser()},
		})
		item := nsReplay(t, out, nsNames(t, out)[0], nsExecArgs(t))
		nsAssertFields(t, "custom", item, nsExecIdentity)
		if item["id"] != "ctc_call_1" {
			t.Errorf("item id = %v, want ctc_call_1", item["id"])
		}
	})
	t.Run("function tool", func(t *testing.T) {
		out := nsTranslate(t, map[string]any{
			"input": []any{nsUser()},
			"tools": []any{nsGroup("collaboration", nsSpawn())},
		})
		item := nsReplay(t, out, nsNames(t, out)[0], `{"message":"hi"}`)
		nsAssertFields(t, "function", item, map[string]any{
			"type": "function_call", "name": "spawn_agent", "namespace": "collaboration",
			"arguments": `{"message":"hi"}`, "call_id": "call_1",
		})
		if item["id"] != "fc_call_1" {
			t.Errorf("item id = %v, want fc_call_1", item["id"])
		}
	})
	t.Run("provider alias", func(t *testing.T) {
		out := nsTranslate(t, map[string]any{
			"input": []any{nsLite(nsGroup("functions", nsExec())), nsUser()},
		})
		alias := nsNames(t, out)[0]
		chunks := []*OpenAIChunk{
			nsToolChunk(0, "call_1", "provider_alias", nsExecArgs(t)),
			nsFinishChunk(),
		}
		events := nsStreamEvents(out, map[string]string{"provider_alias": alias}, chunks...)
		done := findEvent(t, events, "response.output_item.done")["item"].(map[string]any)
		nsAssertFields(t, "provider alias", done, nsExecIdentity)
	})
	for _, tt := range []struct {
		name   string
		tool   map[string]any
		custom bool
	}{
		{"fragmented function name", nsSpawn(), false},
		{"fragmented custom name", nsExec(), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := nsTranslate(t, map[string]any{
				"input": []any{nsUser()},
				"tools": []any{nsGroup("demo", tt.tool)},
			})
			alias := nsNames(t, out)[0]
			raw := `{"name":"` + alias + `","namespace":"other"}`
			value := raw
			if tt.custom {
				value = string(nsBody(t, map[string]any{"input": raw}))
			}
			events := nsStreamEvents(out, nil,
				nsToolChunk(0, "call_1", alias[:5], ""),
				nsToolChunk(0, "", alias[5:], value[:5]),
				nsToolChunk(0, "", "", value[5:]),
				nsFinishChunk(),
			)
			identity := map[string]any{"namespace": "demo", "name": tt.tool["name"], "call_id": "call_1"}
			added := findEvent(t, events, "response.output_item.added")["item"].(map[string]any)
			nsAssertFields(t, "added", added, identity)
			done := findEvent(t, events, "response.output_item.done")["item"].(map[string]any)
			nsAssertFields(t, "done", done, identity)
			if tt.custom {
				if done["input"] != raw {
					t.Errorf("done input = %v, want the raw argument data %q", done["input"], raw)
				}
				if done["type"] != "custom_tool_call" {
					t.Errorf("done type = %v, want custom_tool_call", done["type"])
				}
			} else {
				if done["arguments"] != raw {
					t.Errorf("done arguments = %v, want the raw argument data %q", done["arguments"], raw)
				}
				if done["type"] != "function_call" {
					t.Errorf("done type = %v, want function_call", done["type"])
				}
			}
			completed := findEvent(t, events, "response.completed")["response"].(map[string]any)
			output, _ := completed["output"].([]map[string]any)
			if len(output) != 1 || !reflect.DeepEqual(output[0], done) {
				t.Errorf("response.output = %v, want exactly the done item %v", completed["output"], done)
			}
			if replayed := nsReplay(t, out, alias, value); !reflect.DeepEqual(replayed, done) {
				t.Errorf("non-streaming item = %v, want the streamed item %v", replayed, done)
			}
		})
	}
}

// S9: retired tools are not revived and a new declaration classifies the tool,
// not old history.
func TestResponsesNamespaces_S9DoesNotReviveRetiredTools(t *testing.T) {
	history := map[string]any{
		"type": "custom_tool_call", "name": "exec", "namespace": "functions",
		"call_id": "call_1", "input": "text(1);",
	}
	args := nsExecArgs(t)
	t.Run("retired namespace", func(t *testing.T) {
		out := nsTranslate(t, map[string]any{
			"input": []any{history, nsUser()},
			"tools": []any{nsGroup("collaboration", nsSpawn())},
		})
		var converted map[string]any
		if err := json.Unmarshal(out.Body, &converted); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		messages, _ := converted["messages"].([]any)
		old := messages[0].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)["name"].(string)
		if _, flattened := out.ToolNamespaces[old]; flattened {
			t.Errorf("retired namespace tool %q kept an alias in this request: %v", old, out.ToolNamespaces)
		}
		if item := nsReplay(t, out, old, args); item["namespace"] != nil {
			t.Errorf("retired namespace revived: %v", item)
		}
	})
	t.Run("new plain function declaration", func(t *testing.T) {
		out := nsTranslate(t, map[string]any{
			"input": []any{history, nsUser()},
			"tools": []any{nsPlain("exec")},
		})
		if item := nsReplay(t, out, "exec", args); item["type"] != "function_call" {
			t.Errorf("type = %v, want function_call from the current declaration (item %v)", item["type"], item)
		}
	})
	t.Run("new namespaced function declaration", func(t *testing.T) {
		out := nsTranslate(t, map[string]any{
			"input": []any{history, nsUser()},
			"tools": []any{nsGroup("functions", nsPlain("exec"))},
		})
		alias := nsNames(t, out)[0]
		item := nsReplay(t, out, alias, args)
		nsAssertFields(t, "current", item, map[string]any{
			"type": "function_call", "name": "exec", "namespace": "functions",
		})
	})
	t.Run("retired custom tool stays a plain function", func(t *testing.T) {
		// A tool declared as a function on this turn must not be classified as
		// custom by an earlier custom_tool_call naming the same tool.
		out := nsTranslate(t, map[string]any{
			"input": []any{
				map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": "old", "input": "x"},
				nsUser(),
			},
			"tools": []any{nsPlain("exec")},
		})
		if item := nsReplay(t, out, "exec", args); item["type"] != "function_call" {
			t.Errorf("type = %v, want function_call (item %v)", item["type"], item)
		}
	})
}

// Guards the alias digest shape: 24 lowercase hex characters after the readable
// label, as the spec names it.
func TestResponsesNamespaceAliasShape(t *testing.T) {
	out := nsTranslate(t, map[string]any{
		"input": []any{nsUser()},
		"tools": []any{nsGroup("functions", nsExec())},
	})
	alias := nsNames(t, out)[0]
	pattern := regexp.MustCompile(`^ns_exec_[0-9a-f]{24}$`)
	if !pattern.MatchString(alias) {
		t.Errorf("alias = %q, want %s", alias, pattern)
	}
	if !strings.HasPrefix(alias, "ns_exec_") {
		t.Errorf("alias = %q, want the readable child name", alias)
	}
	_ = strconv.Itoa(0)
}

// TestResponsesNamespaces_PlainToolsContractUnchanged guards the shared
// applyTools/convertResponsesTool path for requests that declare no namespace
// group at all: their tools, schemas and custom-tool classification must stay
// exactly as before the namespace feature.
func TestResponsesNamespaces_PlainToolsContractUnchanged(t *testing.T) {
	body := map[string]any{
		"input": []any{map[string]any{"type": "message", "role": "user", "content": "hi"}},
		"tools": []any{
			map[string]any{"type": "function", "name": "plain", "description": "Plain", "strict": true,
				"parameters": map[string]any{"type": "object", "properties": map[string]any{}}},
			map[string]any{"type": "custom", "name": "mycustom", "description": "Free form",
				"format": map[string]any{"type": "grammar", "syntax": "lark", "definition": "start: /.+/"}},
			map[string]any{"type": "function", "function": map[string]any{"name": "chatshaped", "parameters": map[string]any{"type": "object"}}},
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	result, err := ResponsesToChatRequest(raw)
	if err != nil {
		t.Fatalf("ResponsesToChatRequest: %v", err)
	}
	if len(result.ToolNamespaces) != 0 {
		t.Errorf("plain request produced namespace metadata: %+v", result.ToolNamespaces)
	}
	if len(result.CustomToolNames) != 1 || result.CustomToolNames[0] != "mycustom" {
		t.Errorf("custom tool classification changed: %v", result.CustomToolNames)
	}
	var converted struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(result.Body, &converted); err != nil {
		t.Fatalf("unmarshal converted body: %v", err)
	}
	if len(converted.Tools) != 3 {
		t.Fatalf("expected 3 plain tools, got %d: %s", len(converted.Tools), result.Body)
	}
	plain := converted.Tools[0]["function"].(map[string]any)
	if plain["name"] != "plain" || plain["description"] != "Plain" || plain["strict"] != true {
		t.Errorf("plain function contract changed: %v", plain)
	}
	if converted.Tools[2]["function"].(map[string]any)["name"] != "chatshaped" {
		t.Errorf("chat-shaped tool lost its function key: %v", converted.Tools[2])
	}
}
