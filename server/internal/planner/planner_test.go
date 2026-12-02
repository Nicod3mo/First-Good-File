package planner

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"

	"github.com/Nicod3mo/First-Good-File/server/internal/demo"
	"github.com/Nicod3mo/First-Good-File/server/internal/grammar"
)

// fakeSender records requests and returns a canned reply.
type fakeSender struct {
	got   []anthropic.MessageNewParams
	reply *anthropic.Message
	err   error
}

func (f *fakeSender) New(_ context.Context, params anthropic.MessageNewParams, _ ...option.RequestOption) (*anthropic.Message, error) {
	f.got = append(f.got, params)
	return f.reply, f.err
}

func messageBody(stopReason string, blocks ...map[string]any) map[string]any {
	return map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": "test-model",
		"content": blocks, "stop_reason": stopReason, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 10, "output_tokens": 20},
	}
}

func message(t *testing.T, stopReason string, blocks ...map[string]any) *anthropic.Message {
	t.Helper()
	raw, err := json.Marshal(messageBody(stopReason, blocks...))
	if err != nil {
		t.Fatal(err)
	}
	var m anthropic.Message
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return &m
}

func textBlock(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

const demoPlan = `{"steps":[` +
	`{"op":"strip_prefix","field":"sku","prefix":"SKU-"},` +
	`{"op":"multiply","left":"cases","right":"units_per_case","into":"units"},` +
	`{"op":"reject_duplicates","field":"sku"},` +
	`{"op":"order","rejected":"first"}]}`

var demoColumns = []string{"Item Code", "Description", "Cases", "Pack Size", "Warehouse"}

var demoPreview = Preview{
	Instructions: []string{
		"strip SKU- from SKU",
		"multiply cases by units per case",
		"reject duplicate SKUs",
		"show rejected rows first",
	},
	Steps: []grammar.Step{
		grammar.StripPrefix("SKU-"),
		grammar.Multiply(),
		grammar.RejectDuplicates(),
		grammar.Order(grammar.RejectedFirst),
	},
}

func TestPlanReturnsValidatedPreview(t *testing.T) {
	f := &fakeSender{reply: message(t, "end_turn", textBlock(demoPlan))}
	got, err := New(f, "test-model").Plan(t.Context(), "drop SKU-, total units, reject duplicates", demoColumns)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, demoPreview) {
		t.Errorf("Plan = %+v\nwant %+v", got, demoPreview)
	}
	if len(f.got) != 1 {
		t.Errorf("sent %d requests; want 1", len(f.got))
	}
}

func TestPlanReadsTextAfterThinkingAndCodeFences(t *testing.T) {
	f := &fakeSender{reply: message(t, "end_turn",
		map[string]any{"type": "thinking", "thinking": "", "signature": "sig"},
		textBlock("Here is the plan:\n```json\n{\"steps\":[{\"op\":\"reject_duplicates\",\"field\":\"sku\"}]}\n```"),
	)}
	got, err := New(f, "m").Plan(t.Context(), "reject duplicates", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Preview{Instructions: []string{"reject duplicate SKUs"}, Steps: []grammar.Step{grammar.RejectDuplicates()}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Plan = %+v; want %+v", got, want)
	}
}

func TestPlanRejectsUnusableAnswers(t *testing.T) {
	var many []string
	for range 17 {
		many = append(many, `{"op":"strip_prefix","field":"sku","prefix":"X"}`)
	}
	tests := []struct {
		name, text, contains string
	}{
		{"prose only", "I can't help with that.", "did not return a JSON plan"},
		{"broken JSON", "{steps: [}", "not valid JSON"},
		{"steps not a list", `{"steps":"strip"}`, "no list of steps"},
		{"no steps, with a reason", `{"steps":[],"reason":"Currency conversion is not supported."}`,
			"can't be expressed with the supported operations. Currency conversion is not supported."},
		{"no steps key", `{"reason":"nothing to do"}`, "can't be expressed"},
		{"unknown op", `{"steps":[{"op":"convert_currency","to":"EUR"}]}`, `unknown op "convert_currency"`},
		{"stray field", `{"steps":[{"op":"reject_duplicates","field":"sku","note":"x"}]}`, `unknown field "note"`},
		{"wrong fixed value", `{"steps":[{"op":"multiply","left":"cases","right":"units_per_case","into":"total"}]}`,
			`"into" must be "units"`},
		{"prefix with a space", `{"steps":[{"op":"strip_prefix","field":"sku","prefix":"SKU -"}]}`, "printable characters"},
		{"order not last", `{"steps":[{"op":"order","rejected":"first"},{"op":"reject_duplicates","field":"sku"}]}`,
			"must be the last step"},
		{"multiply twice", `{"steps":[` + grammarJSON(grammar.Multiply()) + `,` + grammarJSON(grammar.Multiply()) + `]}`,
			"can be used only once"},
		{"too many steps", `{"steps":[` + strings.Join(many, ",") + `]}`, "at most 16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeSender{reply: message(t, "end_turn", textBlock(tt.text))}
			_, err := New(f, "m").Plan(t.Context(), "do something", demoColumns)
			var pe *PlanError
			if !errors.As(err, &pe) {
				t.Fatalf("Plan error = %v (%T); want *PlanError", err, err)
			}
			if !strings.Contains(pe.Message, tt.contains) {
				t.Errorf("message %q does not contain %q", pe.Message, tt.contains)
			}
		})
	}
}

func grammarJSON(s grammar.Step) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestPlanStopReasons(t *testing.T) {
	for reason, want := range map[string]string{"refusal": "declined", "max_tokens": "cut off"} {
		f := &fakeSender{reply: message(t, reason, textBlock(demoPlan))}
		_, err := New(f, "m").Plan(t.Context(), "x", nil)
		var pe *PlanError
		if !errors.As(err, &pe) || !strings.Contains(pe.Message, want) {
			t.Errorf("stop_reason %s: error = %v; want a PlanError mentioning %q", reason, err, want)
		}
	}
	_, err := New(&fakeSender{}, "m").Plan(t.Context(), "x", nil)
	var pe *PlanError
	if !errors.As(err, &pe) || !strings.Contains(pe.Message, "empty response") {
		t.Errorf("nil reply: error = %v", err)
	}
}

func TestPlanUpstreamErrors(t *testing.T) {
	tests := []struct {
		err      error
		contains string
	}{
		{&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, "Could not reach the model API."},
		{&url.Error{Op: "Post", URL: "https://api.example.test/v1/messages", Err: errors.New("no such host")},
			"Could not reach the model API."},
		{context.DeadlineExceeded, "did not answer in time"},
		{&url.Error{Op: "Post", URL: "https://api.example.test/v1/messages", Err: context.DeadlineExceeded},
			"did not answer in time"},
		{context.Canceled, "cancelled before the model answered"},
		// Errors raised inside the SDK say what they are, not "could not reach".
		{errors.New("streaming is required for operations that may take longer than 10 minutes"),
			"The model request failed: streaming is required"},
		{fmt.Errorf("error parsing response json: %w", errors.New("unexpected end of JSON input")),
			"The model request failed: error parsing response json"},
	}
	for _, tt := range tests {
		_, err := New(&fakeSender{err: tt.err}, "m").Plan(t.Context(), "x", nil)
		var ue *UpstreamError
		if !errors.As(err, &ue) || !strings.Contains(ue.Message, tt.contains) {
			t.Errorf("sender error %v: got %v; want an UpstreamError mentioning %q", tt.err, err, tt.contains)
		}
		if !errors.Is(err, tt.err) {
			t.Errorf("UpstreamError does not unwrap to %v", tt.err)
		}
	}
}

// dataCells returns the demo file's cell values that are not column names
// and contain a letter, i.e. values that would reveal row data if sent.
func dataCells(t *testing.T) []string {
	t.Helper()
	records, err := csv.NewReader(strings.NewReader(demo.CSV)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var cells []string
	for _, rec := range records[1:] {
		for _, c := range rec {
			if strings.ContainsAny(strings.ToLower(c), "abcdefghijklmnopqrstuvwxyz") && !slices.Contains(records[0], c) {
				cells = append(cells, c)
			}
		}
	}
	if len(cells) < 10 {
		t.Fatalf("expected the demo rows to have text cells, got %q", cells)
	}
	return cells
}

func keys(m map[string]json.RawMessage) []string {
	k := make([]string, 0, len(m))
	for key := range m {
		k = append(k, key)
	}
	slices.Sort(k)
	return k
}

func mustObject(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, raw)
	}
	return m
}

// checkOutgoingBody asserts that a serialized Messages API request carries
// exactly the model, the token cap, the fixed system prompt and one user
// message holding the instruction, the column names and the allowed
// operations, and no row data.
func checkOutgoingBody(t *testing.T, body []byte, model, instruction string, columns []string) {
	t.Helper()
	req := mustObject(t, body)
	if got, want := keys(req), []string{"max_tokens", "messages", "model", "system"}; !slices.Equal(got, want) {
		t.Fatalf("request fields = %q; want exactly %q", got, want)
	}
	var gotModel string
	if err := json.Unmarshal(req["model"], &gotModel); err != nil || gotModel != model {
		t.Errorf("model = %s; want %q", req["model"], model)
	}
	var system []map[string]any
	if err := json.Unmarshal(req["system"], &system); err != nil || len(system) != 1 ||
		system[0]["text"] != SystemPrompt || system[0]["type"] != "text" || len(system[0]) != 2 {
		t.Errorf("system = %s; want only the fixed prompt", req["system"])
	}
	var messages []struct {
		Role    string                       `json:"role"`
		Content []map[string]json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(req["messages"], &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].Role != "user" || len(messages[0].Content) != 1 {
		t.Fatalf("messages = %s; want one user message with one block", req["messages"])
	}
	block := messages[0].Content[0]
	if got := keys(block); !slices.Equal(got, []string{"text", "type"}) {
		t.Fatalf("content block fields = %q; want text and type", got)
	}
	var text string
	if err := json.Unmarshal(block["text"], &text); err != nil {
		t.Fatal(err)
	}
	payload := mustObject(t, []byte(text))
	if got, want := keys(payload), []string{"allowed_operations", "columns", "instruction"}; !slices.Equal(got, want) {
		t.Fatalf("user message fields = %q; want exactly %q", got, want)
	}
	var gotInstruction string
	var gotColumns []string
	var gotOps []Operation
	if err := json.Unmarshal(payload["instruction"], &gotInstruction); err != nil || gotInstruction != instruction {
		t.Errorf("instruction = %s; want %q", payload["instruction"], instruction)
	}
	if err := json.Unmarshal(payload["columns"], &gotColumns); err != nil || !slices.Equal(gotColumns, columns) {
		t.Errorf("columns = %s; want %q", payload["columns"], columns)
	}
	if err := json.Unmarshal(payload["allowed_operations"], &gotOps); err != nil || !reflect.DeepEqual(gotOps, Operations()) {
		t.Errorf("allowed_operations = %s; want Operations()", payload["allowed_operations"])
	}
	for _, cell := range dataCells(t) {
		if strings.Contains(string(body), cell) {
			t.Errorf("the request contains row data %q", cell)
		}
	}
}

func TestRequestCarriesOnlyInstructionColumnsAndOperations(t *testing.T) {
	f := &fakeSender{reply: message(t, "end_turn", textBlock(demoPlan))}
	instruction := "Remove the SKU- prefix from Item Code, multiply cases by pack size, reject duplicates."
	if _, err := New(f, "test-model").Plan(t.Context(), instruction, demoColumns); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != 1 {
		t.Fatalf("sent %d requests; want 1", len(f.got))
	}
	body, err := json.Marshal(f.got[0])
	if err != nil {
		t.Fatal(err)
	}
	checkOutgoingBody(t, body, "test-model", instruction, demoColumns)
}

func TestRequestSendsEmptyColumnsAsList(t *testing.T) {
	params, err := New(&fakeSender{}, "m").Params("x", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(params)
	if !strings.Contains(string(body), `\"columns\":[]`) {
		t.Errorf("columns are not an empty list in %s", body)
	}
}

type capturedRequest struct {
	path, apiKey, authorization string
	body                        []byte
}

// TestAnthropicClientWireRequest drives the real SDK client against a local
// server and inspects the HTTP request it sends.
func TestAnthropicClientWireRequest(t *testing.T) {
	// Credentials in the environment must be ignored: only the configured key is used.
	t.Setenv("ANTHROPIC_API_KEY", "key-from-environment")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "token-from-environment")

	captured := make(chan capturedRequest, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured <- capturedRequest{r.URL.Path, r.Header.Get("X-Api-Key"), r.Header.Get("Authorization"), body}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(messageBody("end_turn", textBlock(demoPlan)))
	}))
	defer srv.Close()

	p := NewAnthropic("configured-key", "configured-model", option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	instruction := "strip the SKU- prefix and add up units"
	got, err := p.Plan(t.Context(), instruction, demoColumns)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, demoPreview) {
		t.Errorf("Plan = %+v; want %+v", got, demoPreview)
	}
	req := <-captured
	if req.path != "/v1/messages" {
		t.Errorf("path = %q; want /v1/messages", req.path)
	}
	if req.apiKey != "configured-key" || req.authorization != "" {
		t.Errorf("x-api-key = %q, authorization = %q; want only the configured key", req.apiKey, req.authorization)
	}
	checkOutgoingBody(t, req.body, "configured-model", instruction, demoColumns)
}

func TestAnthropicClientAPIErrors(t *testing.T) {
	tests := []struct {
		status    int
		errorType string
		contains  []string
	}{
		{http.StatusUnauthorized, "authentication_error", []string{"HTTP 401", "authentication_error", "Check ANTHROPIC_API_KEY."}},
		{http.StatusNotFound, "not_found_error", []string{"HTTP 404", "Check FIRST_GOOD_FILE_MODEL."}},
		{http.StatusBadRequest, "invalid_request_error", []string{"HTTP 400", "invalid_request_error"}},
	}
	for _, tt := range tests {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tt.status)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"`+tt.errorType+`","message":"nope"}}`)
		}))
		p := NewAnthropic("k", "m", option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
		_, err := p.Plan(t.Context(), "x", nil)
		srv.Close()
		var ue *UpstreamError
		if !errors.As(err, &ue) {
			t.Errorf("HTTP %d: error = %v (%T); want *UpstreamError", tt.status, err, err)
			continue
		}
		for _, want := range tt.contains {
			if !strings.Contains(ue.Message, want) {
				t.Errorf("HTTP %d: message %q does not contain %q", tt.status, ue.Message, want)
			}
		}
	}
}

func TestParsePlanDirect(t *testing.T) {
	got, err := ParsePlan(" \n" + demoPlan + "\n ")
	if err != nil || !reflect.DeepEqual(got, demoPreview) {
		t.Errorf("ParsePlan = %+v, %v", got, err)
	}
}

func TestMaxTokensNeedsNoStreamingForAnyModel(t *testing.T) {
	// The SDK refuses non-streaming requests above a per-model limit; the
	// smallest limit it knows is 8192 tokens.
	for model := range constant.ModelNonStreamingTokens {
		if _, err := anthropic.CalculateNonStreamingTimeout(MaxTokens, model, nil); err != nil {
			t.Errorf("model %s: %v", model, err)
		}
	}
	// FIRST_GOOD_FILE_MODEL may name a model the SDK has no limit for.
	if _, err := anthropic.CalculateNonStreamingTimeout(MaxTokens, "a-model-the-sdk-does-not-list", nil); err != nil {
		t.Errorf("unlisted model: %v", err)
	}
}
