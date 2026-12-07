package translator

import (
	"encoding/json"
	"fmt"
	"testing"
)

// Gate for TRouter S5: every nested schema node reaching a Gemini
// FunctionDeclaration must carry a concrete type predicate.

func typePredicateDecl(t *testing.T, params string) map[string]any {
	t.Helper()
	openaiReq := fmt.Sprintf(`{"model":"gemini-3.5-flash","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"probe_tool","description":"probe","parameters":%s}}]}`, params)
	out, err := TranslateOpenAIToGemini([]byte(openaiReq))
	if err != nil {
		t.Fatalf("TranslateOpenAIToGemini: %v", err)
	}
	var req GeminiRequest
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatalf("unmarshal gemini request: %v", err)
	}
	if len(req.Tools) != 1 || len(req.Tools[0].FunctionDeclarations) != 1 {
		t.Fatalf("expected 1 declaration, got %+v", req.Tools)
	}
	paramsRaw, err := json.Marshal(req.Tools[0].FunctionDeclarations[0].Parameters)
	if err != nil {
		t.Fatalf("marshal declaration parameters: %v", err)
	}
	var schema map[string]any
	if err := json.Unmarshal(paramsRaw, &schema); err != nil {
		t.Fatalf("unmarshal declaration parameters: %v", err)
	}
	t.Logf("parameters: %s", paramsRaw)
	return schema
}

func mapAt(t *testing.T, schema map[string]any, keys ...string) map[string]any {
	t.Helper()
	node := schema
	for _, k := range keys {
		m, ok := node[k].(map[string]any)
		if !ok {
			t.Fatalf("key %q missing or not an object (full schema: %v)", k, node)
		}
		node = m
	}
	return node
}

func TestGeminiSchemaTypePredicates(t *testing.T) {
	// Row (a): untyped property {} → concrete type without forwarding untyped.
	t.Run("untyped property object placeholder", func(t *testing.T) {
		schema := mapAt(t, mapAt(t, typePredicateDecl(t, `{"properties":{"a":{}}}`), "properties"), "a")
		typ, ok := schema["type"].(string)
		if !ok || typ == "" {
			t.Fatalf("property a forwarded without a concrete type: %v", schema)
		}
		if typ != "object" {
			t.Fatalf("expected object placeholder type, got %q", typ)
		}
	})

	// Row (b): items {} under a typed array → concrete type.
	t.Run("untyped items", func(t *testing.T) {
		schema := typePredicateDecl(t, `{"type":"object","properties":{"lines":{"type":"array","items":{}}}}`)
		items := mapAt(t, mapAt(t, schema, "properties"), "lines")
		itemsSchema, ok := items["items"].(map[string]any)
		if !ok {
			t.Fatalf("items forwarded without a schema: %v", items)
		}
		typ, ok := itemsSchema["type"].(string)
		if !ok || typ == "" {
			t.Fatalf("items forwarded without a concrete type: %v", itemsSchema)
		}
	})

	// Row (c): already-typed nested schema → passthrough.
	t.Run("typed nested passthrough", func(t *testing.T) {
		schema := typePredicateDecl(t, `{"type":"object","properties":{"q":{"type":"string","description":"query"},"n":{"type":"integer","enum":["one","two"]}},"required":["q"]}`)
		props := mapAt(t, schema, "properties")
		q := mapAt(t, props, "q")
		if q["type"] != "string" || q["description"] != "query" {
			t.Fatalf("typed property altered: %v", q)
		}
		n := mapAt(t, props, "n")
		if n["type"] != "integer" {
			t.Fatalf("typed property altered: %v", n)
		}
		enums, _ := n["enum"].([]any)
		if len(enums) != 2 || enums[0] != "one" || enums[1] != "two" {
			t.Fatalf("enum altered: %v", n["enum"])
		}
		req, ok := schema["required"].([]any)
		if !ok || len(req) != 1 || req[0] != "q" {
			t.Fatalf("required altered: %v", schema["required"])
		}
	})

	// Row (d): top-level schema type unchanged.
	t.Run("top-level type unchanged", func(t *testing.T) {
		for _, params := range []string{
			`{"type":"object","properties":{"a":{"type":"string"}}}`,
			`{"type":"object","properties":{"q":{"type":"string"}}}`,
		} {
			schema := typePredicateDecl(t, params)
			if schema["type"] != "object" {
				t.Fatalf("top-level type changed: got %v for %s", schema["type"], params)
			}
		}
	})

	// Row (e) — GAP: property carrying only passthrough keys (description)
	// must still gain a type predicate, not be forwarded untyped.
	t.Run("property with description only gains a type", func(t *testing.T) {
		schema := typePredicateDecl(t, `{"type":"object","properties":{"dy":{"description":"target description"}}}`)
		dy := mapAt(t, mapAt(t, schema, "properties"), "dy")
		typ, ok := dy["type"].(string)
		if !ok || typ == "" {
			t.Fatalf("description-only property forwarded untyped: %v", dy)
		}
		if dy["description"] != "target description" {
			t.Fatalf("description altered: %v", dy)
		}
	})

	// Row (f) — GAP: property that is an untyped array (items present) must
	// resolve to type array with a concrete inner items type.
	t.Run("untyped array property gains array type", func(t *testing.T) {
		schema := typePredicateDecl(t, `{"type":"object","properties":{"rows":{"items":{"type":"string"},"description":"row list"}}}`)
		rows := mapAt(t, mapAt(t, schema, "properties"), "rows")
		if rows["type"] != "array" {
			t.Fatalf("items-bearing property forwarded untyped: %v", rows)
		}
	})
}
