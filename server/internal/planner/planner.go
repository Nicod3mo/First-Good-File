// Package planner implements the "AI plan" feature for private
// installations: it turns one free-form instruction into recipe steps with
// the Anthropic Messages API, validates them with the recipe rules and
// returns a preview for the analyst to apply or discard.
//
// Only three things are sent: the operator's instruction, the column names
// and the allowed operations. Rows and file contents are never sent, and the
// system prompt is fixed text.
package planner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/Nicod3mo/First-Good-File/server/internal/grammar"
	"github.com/Nicod3mo/First-Good-File/server/internal/recipe"
)

// MaxTokens caps the model's answer, thinking included. Plans are tiny; the
// cap leaves room for the model to think before answering, and stays within
// the SDK's limit for non-streaming requests to every model (8192 for some
// older models; a larger cap makes the SDK refuse the request).
const MaxTokens = 8192

// SystemPrompt explains the task and the answer format. It is fixed text and
// carries nothing from the file or the request.
const SystemPrompt = `You turn one instruction from an inventory analyst into a plan for First Good File, a tool that checks supplier stock spreadsheets row by row.

The user message is a JSON object with three keys:
- "instruction": what the analyst wants, in their own words.
- "columns": the spreadsheet's column names, for context. You never see any rows.
- "allowed_operations": the only step types a plan may use, each with an example to copy and its rules.

Steps act on three logical fields that the analyst binds to columns separately: sku, cases and units_per_case. Steps never name columns; map any column the instruction mentions onto those fields.

Answer with one JSON object and nothing else (no prose, no code fences):
{"steps": [<steps in the order they should run>]}
Use only the allowed operations, written exactly like their examples with only the values changed. Use multiply, reject_duplicates and order at most once each, put order last when you use it, and use at most 16 steps.

If the instruction cannot be expressed with these operations, answer {"steps": [], "reason": "<one short sentence saying what is not supported>"}.`

// Operation describes one allowed step type to the model.
type Operation struct {
	Op      string       `json:"op"`
	Example grammar.Step `json:"example"`
	Rules   string       `json:"rules"`
}

var operations = []Operation{
	{
		Op:      grammar.OpStripPrefix,
		Example: grammar.StripPrefix("SKU-"),
		Rules: `Removes prefix from the start of each SKU that begins with it. field is always "sku". ` +
			`prefix is 1 to 32 printable characters with no spaces and is case-sensitive. May be used more than once.`,
	},
	{
		Op:      grammar.OpMultiply,
		Example: grammar.Multiply(),
		Rules:   "Computes units = cases × units_per_case for each row. All fields are fixed as in the example. At most once.",
	},
	{
		Op:      grammar.OpRejectDuplicates,
		Example: grammar.RejectDuplicates(),
		Rules:   `Rejects every row whose SKU, after prefixes are stripped, appears more than once. field is always "sku". At most once.`,
	},
	{
		Op:      grammar.OpOrder,
		Example: grammar.Order(grammar.RejectedFirst),
		Rules:   `Lists rejected rows before ("first") or after ("last") accepted rows. At most once, and it must be the last step.`,
	},
}

// Operations returns the allowed operations sent with every request.
func Operations() []Operation { return slices.Clone(operations) }

// Request is the user message, sent as JSON: the instruction, the column
// names and the allowed operations, and nothing else.
type Request struct {
	Instruction       string      `json:"instruction"`
	Columns           []string    `json:"columns"`
	AllowedOperations []Operation `json:"allowed_operations"`
}

// Preview is a validated plan: canonical instruction lines and the steps they
// stand for. Nothing is applied until the analyst accepts it.
type Preview struct {
	Instructions []string       `json:"instructions"`
	Steps        []grammar.Step `json:"steps"`
}

// Sender sends one Messages API request. *anthropic.MessageService
// implements it; tests use a fake.
type Sender interface {
	New(ctx context.Context, params anthropic.MessageNewParams, opts ...option.RequestOption) (*anthropic.Message, error)
}

// Planner asks a model for a plan and validates it.
type Planner struct {
	sender Sender
	model  string
}

// New returns a Planner that sends requests for model through sender.
func New(sender Sender, model string) *Planner {
	return &Planner{sender: sender, model: model}
}

// NewAnthropic returns a Planner backed by the official Anthropic Go SDK.
// It authenticates with apiKey only; credentials and settings from the
// environment are ignored. Extra options (such as a test base URL) apply last.
func NewAnthropic(apiKey, model string, opts ...option.RequestOption) *Planner {
	all := append([]option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithAPIKey(apiKey)}, opts...)
	client := anthropic.NewClient(all...)
	return New(&client.Messages, model)
}

// PlanError means the model answered but its answer is not a usable plan.
type PlanError struct{ Message string }

func (e *PlanError) Error() string { return e.Message }

// UpstreamError means the model API could not be used.
type UpstreamError struct {
	Message string
	Err     error
}

func (e *UpstreamError) Error() string { return e.Message + ": " + e.Err.Error() }
func (e *UpstreamError) Unwrap() error { return e.Err }

// Params builds the Messages API request for an instruction and the column
// names. It is the only place a request is assembled.
func (p *Planner) Params(instruction string, columns []string) (anthropic.MessageNewParams, error) {
	if columns == nil {
		columns = []string{}
	}
	var payload bytes.Buffer
	enc := json.NewEncoder(&payload)
	enc.SetEscapeHTML(false)
	err := enc.Encode(Request{Instruction: instruction, Columns: columns, AllowedOperations: operations})
	if err != nil {
		return anthropic.MessageNewParams{}, err
	}
	return anthropic.MessageNewParams{
		Model:     p.model,
		MaxTokens: MaxTokens,
		System:    []anthropic.TextBlockParam{{Text: SystemPrompt}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(strings.TrimSpace(payload.String()))),
		},
	}, nil
}

// Plan asks the model to turn instruction into steps and validates them.
// Errors are *PlanError (unusable answer) or *UpstreamError (API failure).
func (p *Planner) Plan(ctx context.Context, instruction string, columns []string) (Preview, error) {
	params, err := p.Params(instruction, columns)
	if err != nil {
		return Preview{}, err
	}
	msg, err := p.sender.New(ctx, params)
	if err != nil {
		return Preview{}, upstream(err)
	}
	if msg == nil {
		return Preview{}, &PlanError{Message: "The model returned an empty response. Try again."}
	}
	switch msg.StopReason {
	case anthropic.StopReasonRefusal:
		return Preview{}, &PlanError{Message: "The model declined to plan this instruction. Rephrase it or use the instruction bar."}
	case anthropic.StopReasonMaxTokens:
		return Preview{}, &PlanError{Message: "The model's answer was cut off before the plan was complete. Try a shorter instruction."}
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if b, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(b.Text)
		}
	}
	return ParsePlan(text.String())
}

// ParsePlan extracts the JSON plan from the model's text and validates it
// with the recipe step rules.
func ParsePlan(text string) (Preview, error) {
	start, end := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}')
	if start < 0 || end < start {
		return Preview{}, &PlanError{Message: "The model did not return a JSON plan. Try rephrasing the instruction."}
	}
	var doc struct {
		Steps  json.RawMessage `json:"steps"`
		Reason string          `json:"reason"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &doc); err != nil {
		return Preview{}, &PlanError{Message: "The model's plan is not valid JSON. Try again or rephrase the instruction."}
	}
	var items []json.RawMessage
	if len(bytes.TrimSpace(doc.Steps)) > 0 {
		if err := json.Unmarshal(doc.Steps, &items); err != nil {
			return Preview{}, &PlanError{Message: "The model's plan has no list of steps. Try again or rephrase the instruction."}
		}
	}
	if len(items) == 0 {
		msg := "The instruction can't be expressed with the supported operations."
		if reason := clip(strings.TrimSpace(doc.Reason), 300); reason != "" {
			msg += " " + reason
		}
		return Preview{}, &PlanError{Message: msg}
	}
	steps := make([]grammar.Step, len(items))
	for i, item := range items {
		s, err := recipe.DecodeStep(item, i)
		if err != nil {
			return Preview{}, &PlanError{Message: "The model's plan is invalid: " + err.Error()}
		}
		steps[i] = s
	}
	if err := recipe.CheckSteps(steps); err != nil {
		return Preview{}, &PlanError{Message: "The model's plan is invalid: " + err.Error()}
	}
	lines := make([]string, len(steps))
	for i, s := range steps {
		lines[i] = grammar.Canonical(s)
	}
	return Preview{Instructions: lines, Steps: steps}, nil
}

// upstream turns an error from the SDK into an UpstreamError whose message
// says what went wrong: an API error status, a timeout, a cancelled request,
// a network failure, or a problem inside the SDK itself.
func upstream(err error) error {
	var apiErr *anthropic.Error
	switch {
	case errors.As(err, &apiErr):
		msg := fmt.Sprintf("The model API returned HTTP %d", apiErr.StatusCode)
		if t := apiErr.Type(); t != "" {
			msg += fmt.Sprintf(" (%s)", t)
		}
		msg += "."
		switch apiErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			msg += " Check ANTHROPIC_API_KEY."
		case http.StatusNotFound:
			msg += " Check FIRST_GOOD_FILE_MODEL."
		case http.StatusTooManyRequests, 529:
			msg += " The API is busy; try again shortly."
		}
		return &UpstreamError{Message: msg, Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &UpstreamError{Message: "The model API did not answer in time.", Err: err}
	case errors.Is(err, context.Canceled):
		return &UpstreamError{Message: "The plan request was cancelled before the model answered.", Err: err}
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return &UpstreamError{Message: "Could not reach the model API.", Err: err}
	}
	// The SDK refused the request before sending it, or could not read the
	// answer; its message says why.
	return &UpstreamError{Message: "The model request failed: " + clip(err.Error(), 200), Err: err}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
