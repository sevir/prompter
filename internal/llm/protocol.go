package llm

import (
	"fmt"
	"time"
)

// event is the part of the CLI stream that we use. Unknown types and fields are ignored.
type event struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SysStatus any    `json:"status"`
	Response  struct {
		Subtype   string `json:"subtype"`
		RequestID string `json:"request_id"`
	} `json:"response"`
	Event struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	RateLimit struct {
		Status   string `json:"status"`
		ResetsAt int64  `json:"resetsAt"`
	} `json:"rate_limit_info"`

	// Only in assistant events, and only on errors.
	Error string `json:"error"`

	// Fields of result.
	IsError   bool   `json:"is_error"`
	APIError  string `json:"api_error"`
	APIStatus int    `json:"api_error_status"`
	Result    string `json:"result"`
	Duration  int    `json:"duration_ms"`
	Usage     struct {
		Input       int `json:"input_tokens"`
		CacheCreate int `json:"cache_creation_input_tokens"`
		CacheRead   int `json:"cache_read_input_tokens"`
		Output      int `json:"output_tokens"`
	} `json:"usage"`

	at time.Time
}

// callsModel tells whether the event belongs to a turn that reached the model.
func (e event) callsModel() bool {
	return e.Type == "stream_event" || e.Type == "assistant" ||
		e.Type == "system" && e.Subtype == "status" && e.SysStatus == "requesting"
}

func textMessage(role string, content any) map[string]any {
	return map[string]any{
		"type": role, "session_id": "", "parent_tool_use_id": nil,
		"message": map[string]any{"role": role, "content": content},
	}
}

func userMessage(text string) map[string]any { return textMessage("user", text) }

// seedMessages place an example in the history without calling the model.
func seedMessages(x Exchange) (user, assistant map[string]any) {
	user = userMessage(x.User)
	user["shouldQuery"] = false
	return user, textMessage("assistant", []any{map[string]any{"type": "text", "text": x.Assistant}})
}

// classify explains a failed result by its fields. category is the error field of the
// assistant event that came before it. The text of the message is not used, not even as detail.
func classify(e event, category string, resetsAt time.Time) *Error {
	err := &Error{Detail: fmt.Sprintf("category %q, api error %q, status %d", category, e.APIError, e.APIStatus)}
	switch st := e.APIStatus; {
	case category == "authentication_failed" || st == 401 || st == 403:
		err.Kind = SignedOut
	case category == "rate_limit" || category == "billing_error" || st == 429:
		err.Kind, err.ResetsAt = Limited, resetsAt
	case st >= 500:
		err.Kind = Temporary
	case category == "invalid_request" || category == "model_not_found" || st >= 400:
		err.Kind = Misconfigured
	case category == "server_error" || category == "unknown":
		err.Kind = Offline
	default:
		err.Kind = Temporary
	}
	return err
}
