package translator

import (
	json "encoding/json/v2"
	"fmt"
)

// emitToolCall streams one tool-call fragment. Some OpenAI-compatible providers
// split the call id and the function name across separate chunks, so the item is
// only announced once both halves are known — deciding earlier would irreversibly
// announce an `exec` call as a plain function call. When the request flattened
// Codex namespace tools, name fragments are accumulated and the item is held
// back until its arguments arrive, so a fragmented alias can finish before the
// tool type is committed.
func (s *ResponsesState) emitToolCall(out *[]ResponsesEvent, tc OpenAIToolCallStream) {
	tcIdx := 0
	if tc.Index != nil {
		tcIdx = *tc.Index
	}

	var funcName string
	var args string
	if tc.Function != nil {
		funcName = tc.Function.Name
		args = tc.Function.Arguments
	}
	grouped := len(s.ToolNamespaces) > 0

	if funcName != "" && !s.FuncItemAdded[tcIdx] {
		if grouped {
			s.FuncNames[tcIdx] += funcName
		} else {
			s.FuncNames[tcIdx] = funcName
		}
	}
	if tc.ID != "" {
		s.FuncCallIDs[tcIdx] = tc.ID
	}

	// Allow a fragmented alias to finish before committing to a tool type.
	if !grouped || args != "" || s.FuncArgsBuf[tcIdx] != "" {
		s.startToolCall(out, tcIdx)
	}

	if _, ok := s.FuncArgsBuf[tcIdx]; !ok {
		s.FuncArgsBuf[tcIdx] = ""
	}
	if args == "" {
		return
	}

	refCallID := s.FuncCallIDs[tcIdx]
	if s.FuncItemAdded[tcIdx] && refCallID != "" && !s.isCustomTool(s.FuncNames[tcIdx]) {
		s.emit(out, "response.function_call_arguments.delta", map[string]any{
			"type":         "response.function_call_arguments.delta",
			"item_id":      fmt.Sprintf("%s_%s", responsesPrefixFunctionCall, refCallID),
			"output_index": tcIdx,
			"delta":        args,
		})
	}
	// Custom tool input is emitted once at close, after the Chat JSON wrapper can
	// be unwrapped. Streaming the raw fragments would expose {"input":"..."}
	// instead of the freeform program the client expects.
	s.FuncArgsBuf[tcIdx] += args
}

// startToolCall announces the tool item once its name and call id are known.
// A fragmented alias is only complete when its arguments start arriving, so
// that is when the caller lets the item through.
func (s *ResponsesState) startToolCall(out *[]ResponsesEvent, idx int) {
	callID := s.FuncCallIDs[idx]
	name := s.FuncNames[idx]
	if s.FuncItemAdded[idx] || callID == "" || name == "" {
		return
	}
	item := s.toolCallItem(callID, name, "")
	s.FuncItemAdded[idx] = true
	s.emit(out, "response.output_item.added", map[string]any{
		"type":         "response.output_item.added",
		"output_index": idx,
		"item":         item,
	})
	// Arguments that arrived before the item could be announced still have to
	// reach the client.
	if buffered := s.FuncArgsBuf[idx]; buffered != "" && !s.isCustomTool(name) {
		s.emit(out, "response.function_call_arguments.delta", map[string]any{
			"type":         "response.function_call_arguments.delta",
			"item_id":      fmt.Sprintf("%s_%s", responsesPrefixFunctionCall, callID),
			"output_index": idx,
			"delta":        buffered,
		})
	}
}

// closeToolCall finalizes one tool call, defaulting to an empty argument object
// so the item is still well-formed when the provider never sent arguments.
func (s *ResponsesState) closeToolCall(out *[]ResponsesEvent, idx int) {
	callID := s.FuncCallIDs[idx]
	if callID == "" || s.FuncItemDone[idx] {
		return
	}
	s.startToolCall(out, idx)

	args := s.FuncArgsBuf[idx]
	if args == "" {
		args = "{}"
	}
	item := s.toolCallItem(callID, s.FuncNames[idx], args)

	if s.isCustomTool(s.FuncNames[idx]) {
		input, _ := item["input"].(string)
		s.emit(out, "response.custom_tool_call_input.delta", map[string]any{
			"type":         "response.custom_tool_call_input.delta",
			"item_id":      fmt.Sprintf("%s_%s", responsesPrefixCustomTool, callID),
			"output_index": idx,
			"delta":        input,
		})
		s.emit(out, "response.custom_tool_call_input.done", map[string]any{
			"type":         "response.custom_tool_call_input.done",
			"item_id":      fmt.Sprintf("%s_%s", responsesPrefixCustomTool, callID),
			"output_index": idx,
			"input":        input,
		})
	} else {
		s.emit(out, "response.function_call_arguments.done", map[string]any{
			"type":         "response.function_call_arguments.done",
			"item_id":      fmt.Sprintf("%s_%s", responsesPrefixFunctionCall, callID),
			"output_index": idx,
			"arguments":    args,
		})
	}

	s.emit(out, "response.output_item.done", map[string]any{
		"type":         "response.output_item.done",
		"output_index": idx,
		"item":         item,
	})
	s.recordCompletedOutputItem(idx, item)

	s.FuncItemDone[idx] = true
	s.FuncArgsDone[idx] = true
}

func (s *ResponsesState) toolItemID(custom bool, callID string) string {
	prefix := responsesPrefixFunctionCall
	if custom {
		prefix = responsesPrefixCustomTool
	}
	return fmt.Sprintf("%s_%s", prefix, callID)
}

func toolItemType(custom bool) string {
	if custom {
		return responsesItemCustomToolCall
	}
	return responsesItemFunctionCall
}

// extractCustomToolInput unwraps the {"input":"..."} envelope that Chat
// Completions uses to carry a custom tool's freeform argument. Anything that
// does not parse, or lacks a string input, is passed through untouched.
func extractCustomToolInput(argumentsText string) string {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(argumentsText), &parsed); err != nil {
		return argumentsText
	}
	if input, ok := parsed["input"].(string); ok {
		return input
	}
	return argumentsText
}

// toResponsesUsage converts an upstream Chat usage block into the Responses
// shape. It is stored on its own field rather than over the stream's own usage
// accounting, which owns the Chat-shaped counts used for logging and cost.
func toResponsesUsage(u *OpenAIUsage) *ResponsesUsage {
	if u == nil {
		return nil
	}

	out := &ResponsesUsage{
		InputTokens:  u.PromptTokens,
		OutputTokens: u.CompletionTokens,
		TotalTokens:  u.PromptTokens + u.CompletionTokens,
	}
	if cached := u.GetCachedTokens(); cached > 0 {
		out.InputTokensDetails = &ResponsesInputDetails{CachedTokens: cached}
	}
	if reasoning := u.ReasoningTokens(); reasoning > 0 {
		out.OutputTokensDetails = &ResponsesOutputDetails{ReasoningTokens: reasoning}
	}
	return out
}
