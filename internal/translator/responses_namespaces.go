package translator

import (
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
)

// Codex declares tools inside a `{"type":"namespace","name":<ns>,"tools":[...]}`
// group, which a Chat Completions target has no shape for. Each child is
// therefore flattened into its own declaration under a bounded, reversible
// alias, and the alias is mapped back onto the client's namespace and name on
// the response leg. Ported from upstream decolua/9router 4f40dfc
// (openai-responses.js).
//
// The alias table is request-local translator metadata: it never routes a
// request and never reaches an upstream body.
const (
	responsesToolTypeNamespace = "namespace"
	responsesNamespaceDefault  = "functions"
	responsesAliasLabelMax     = 28
	responsesAliasDigestLength = 24
)

// ResponsesToolIdentity is the Codex namespaced tool a flattened Chat alias
// stands for.
type ResponsesToolIdentity struct {
	Namespace string
	Name      string
	Custom    bool
}

// ResponsesToolNamespaces maps every wire spelling of a flattened namespace
// tool — the generated alias and each unambiguous provider spelling — onto the
// identity it stands for. An entry with a provider-side spelling is added by
// ToolNamespacesFrom, so an alias the provider renamed still restores the same
// tool.
type ResponsesToolNamespaces map[string]ResponsesToolIdentity

// ErrResponsesToolConflict reports a Responses request whose namespace tool
// declarations or named tool_choice cannot be flattened without guessing.
var ErrResponsesToolConflict = errors.New("unresolvable Codex namespace tool declaration")

// responsesNamespaces is the alias bookkeeping of one request: the memoized
// [namespace,name] keys, the spellings a provider may echo, and the names a
// plain declaration already owns.
type responsesNamespaces struct {
	identities ResponsesToolNamespaces
	names      map[string]string
	spellings  map[string]string // spelling -> alias; "" marks an ambiguous spelling
	reserved   map[string]bool
	// hasDeclared records that the request declared tools at all, so a body
	// whose declarations were all dropped still loses its namespace groups.
	hasDeclared bool
	// functions holds every flattened name this request declares as an ordinary
	// function, so old custom history cannot reclassify it.
	functions map[string]bool
}

func newResponsesNamespaces() *responsesNamespaces {
	return &responsesNamespaces{
		identities: ResponsesToolNamespaces{},
		names:      map[string]string{},
		spellings:  map[string]string{},
		reserved:   map[string]bool{},
		functions:  map[string]bool{},
	}
}

// declaresFunction reports whether this request declares name as an ordinary
// function tool.
func (n *responsesNamespaces) declaresFunction(name string) bool {
	return n != nil && n.functions[name]
}

func validResponsesToolName(name string) bool { return strings.TrimSpace(name) != "" }

// flattenName returns the alias a namespace child travels under, memoized per
// [namespace,name] so a replayed call or tool_choice names the same alias even
// when it appears ahead of the declaration. A blank namespace asks for the alias
// behind an unambiguous spelling, or leaves the name untouched.
func (n *responsesNamespaces) flattenName(namespace, name string) string {
	if !validResponsesToolName(namespace) {
		if alias, ok := n.spellings[name]; ok && alias != "" {
			return alias
		}
		return name
	}
	key := namespaceToolKey(namespace, name)
	if alias, ok := n.names[key]; ok {
		return alias
	}
	label := toolAliasLabel(name)
	for attempt := 0; ; attempt++ {
		digest := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", key, attempt)))
		alias := "ns_" + label + "_" + hex.EncodeToString(digest[:])[:responsesAliasDigestLength]
		if n.reserved[alias] {
			continue
		}
		n.reserved[alias] = true
		n.names[key] = alias
		return alias
	}
}

// remember records a spelling a provider may echo for an alias. A spelling
// claimed twice — or remembered with an empty alias — becomes ambiguous and is
// dropped by acceptSpellings.
func (n *responsesNamespaces) remember(spelling, alias string) {
	if _, seen := n.spellings[spelling]; seen || alias == "" {
		n.spellings[spelling] = ""
		return
	}
	n.spellings[spelling] = alias
}

// acceptSpellings exposes the unambiguous spellings on the identity map, so a
// provider echoing "functions.exec" or "exec" restores the same tool. A
// spelling owned by a plain declaration is never hijacked.
func (n *responsesNamespaces) acceptSpellings() {
	for spelling, alias := range n.spellings {
		if alias == "" || n.reserved[spelling] {
			continue
		}
		if identity, ok := n.identities[alias]; ok {
			n.identities[spelling] = identity
		}
	}
}

// namespaceToolKey renders the [namespace,name] pair the alias digest is keyed
// on, identical to upstream's JSON.stringify([namespace, name]).
func namespaceToolKey(namespace, name string) string {
	encoded, err := json.Marshal([]string{namespace, name})
	if err != nil {
		return namespace + "\x00" + name
	}
	return string(encoded)
}

// toolAliasLabel keeps the readable part of an alias inside the allowed
// function-name alphabet and the bounded label length.
func toolAliasLabel(name string) string {
	var b strings.Builder
	for _, r := range name {
		if b.Len() >= responsesAliasLabelMax {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// flattenNamespaceGroup expands one namespace group into flattened children.
// Malformed names, hosted tool types and children with blank names are ignored.
func (n *responsesNamespaces) flattenNamespaceGroup(group map[string]any) ([]map[string]any, error) {
	namespace, _ := group["name"].(string)
	children, ok := group["tools"].([]any)
	if !validResponsesToolName(namespace) || !ok {
		return nil, nil
	}
	groupDescription, _ := group["description"].(string)
	out := make([]map[string]any, 0, len(children))
	for _, raw := range children {
		child, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		childType, _ := child["type"].(string)
		childName, _ := child["name"].(string)
		if (childType != openaiBlockFunction && childType != responsesToolTypeCustom) || !validResponsesToolName(childName) {
			continue
		}
		alias := n.flattenName(namespace, childName)
		custom := childType == responsesToolTypeCustom
		if previous, seen := n.identities[alias]; seen {
			if previous.Custom != custom {
				return nil, fmt.Errorf("%w: %s.%s declared as both function and custom", ErrResponsesToolConflict, namespace, childName)
			}
			continue
		}
		n.identities[alias] = ResponsesToolIdentity{Namespace: namespace, Name: childName, Custom: custom}
		n.remember(namespace+"."+childName, alias)
		if namespace == responsesNamespaceDefault {
			n.remember(childName, alias)
		} else {
			// Outside the default namespace the bare child name is not a
			// spelling the provider may echo.
			n.remember(childName, "")
		}
		out = append(out, flattenNamespaceChild(child, alias, namespace, groupDescription))
	}
	return out, nil
}

// flattenNamespaceChild rebuilds one child as a plain declaration: only the
// schema, strictness, custom grammar and description travel, so markers such as
// defer_loading never reach the upstream.
func flattenNamespaceChild(child map[string]any, alias, namespace, groupDescription string) map[string]any {
	childDescription, _ := child["description"].(string)
	flat := map[string]any{
		"type":        child["type"],
		"name":        alias,
		"description": strings.Join(nonEmpty("Namespace: "+namespace+".", groupDescription, childDescription), "\n\n"),
	}
	for _, key := range []string{"parameters", "strict", "format"} {
		if value, ok := child[key]; ok {
			flat[key] = value
		}
	}
	return flat
}

// rewriteToolChoice maps a named tool_choice onto the alias of the tool it
// forces, refusing one whose name is missing or does not match the declaration.
func (n *responsesNamespaces) rewriteToolChoice(choice map[string]any) (map[string]any, error) {
	if choice == nil {
		return nil, nil
	}
	choiceType, _ := choice["type"].(string)
	if choiceType != openaiBlockFunction && choiceType != responsesToolTypeCustom {
		return nil, nil
	}
	requested, _ := choice["name"].(string)
	if requested == "" {
		if fn, ok := choice["function"].(map[string]any); ok {
			requested, _ = fn["name"].(string)
		}
	}
	if !validResponsesToolName(requested) {
		return nil, fmt.Errorf("%w: named tool_choice carries no tool name", ErrResponsesToolConflict)
	}
	namespace, _ := choice["namespace"].(string)
	name := n.flattenName(namespace, requested)
	identity, known := n.identities[name]
	if validResponsesToolName(namespace) || known {
		if !known || identity.Custom != (choiceType == responsesToolTypeCustom) {
			return nil, fmt.Errorf("%w: tool_choice %q does not match a declared tool", ErrResponsesToolConflict, requested)
		}
	}
	return map[string]any{
		"type":     openaiBlockFunction,
		"function": map[string]any{"name": name},
	}, nil
}

// collectDeclaredTools gathers every tool declaration of a request from both
// locations Codex uses: the top-level tools array and any additional_tools
// input item.
func collectDeclaredTools(envelope map[string]any, items []ResponsesInputItem) []map[string]any {
	declared, _ := envelope["tools"].([]any)
	out := make([]map[string]any, 0, len(declared))
	for _, raw := range declared {
		if tool, ok := raw.(map[string]any); ok {
			out = append(out, tool)
		}
	}
	for _, item := range items {
		if item.Type != responsesItemAdditionalTools {
			continue
		}
		for _, tool := range item.Tools {
			if tool != nil {
				out = append(out, tool)
			}
		}
	}
	return out
}
