// Package recipe validates First Good File recipes: the versioned JSON file
// (first-good-file.recipe.v1) that an analyst downloads, edits and reapplies.
//
// A recipe binds three CSV headers to sku, cases and units_per_case, lists
// the human instructions and the steps they stand for. Validation is strict:
// unknown fields are errors, every value is checked, and the instructions
// must re-parse to exactly the steps so a hand-edited recipe stays coherent.
package recipe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Nicod3mo/First-Good-File/server/internal/grammar"
)

// Version is the only recipe version this server accepts.
const Version = "first-good-file.recipe.v1"

// Limits.
const (
	MaxSteps            = 16
	MaxInstructions     = 16
	MaxInstructionChars = 200
	MaxHeaderChars      = 128
	MaxPrefixChars      = 32
)

// Error codes carried by *Error.
const (
	CodeInvalidRecipe        = "invalid_recipe"
	CodeInvalidBindings      = "invalid_bindings"
	CodeUnknownHeader        = "unknown_header"
	CodeInstructionsMismatch = "instructions_mismatch"
	CodeUnknownInstruction   = "unknown_instruction"
	CodeInvalidInstruction   = "invalid_instruction"
)

// Recipe is a validated recipe. Marshaling it gives the normalized form, with
// fields in the order of the recipe format.
type Recipe struct {
	Version      string         `json:"version"`
	Bindings     Bindings       `json:"bindings"`
	Instructions []string       `json:"instructions"`
	Steps        []grammar.Step `json:"steps"`
}

// Bindings name the CSV headers that hold the SKU, the case count and the
// units per case.
type Bindings struct {
	SKU          string `json:"sku"`
	Cases        string `json:"cases"`
	UnitsPerCase string `json:"units_per_case"`
}

func (b Bindings) values() [3]string { return [3]string{b.SKU, b.Cases, b.UnitsPerCase} }

var bindingKeys = [3]struct{ key, holds string }{
	{"sku", "the SKU"},
	{"cases", "the case count"},
	{"units_per_case", "the units per case"},
}

// Error is a validation failure with enough detail for the UI to point at it.
type Error struct {
	Code        string // one of the Code* constants
	Message     string // a complete sentence for people
	Path        string // location in the JSON, e.g. "steps[1].prefix" (0-based)
	Line        int    // 1-based instruction line, when a line is involved
	Instruction string // that line's text
	Header      string // the header a binding names, for unknown_header
}

func (e *Error) Error() string { return e.Message }

// Kinds of step rule violations reported by CheckSteps.
const (
	KindCount        = "count"          // no steps, or more than MaxSteps
	KindValue        = "value"          // a field has a value its op does not allow
	KindPrefix       = "prefix"         // strip_prefix prefix outside the allowed characters or length
	KindRepeated     = "repeated"       // multiply, reject_duplicates or order used twice
	KindOrderNotLast = "order_not_last" // order is not the last step
)

// StepError reports a step that breaks a rule. Message is phrased for recipe
// JSON; FromInstructions rephrases it for instruction lines.
type StepError struct {
	Kind    string
	Index   int // 0-based index of the offending step (-1 when there are no steps)
	First   int // KindRepeated: 0-based index of the earlier step with the same op
	Path    string
	Message string
}

func (e *StepError) Error() string { return e.Message }

// Validate parses a recipe and checks every rule. When headers is not empty,
// each binding must name one of them. It returns the normalized recipe:
// canonical field order, instructions trimmed with empty lines dropped, and
// canonical instructions filled in when the recipe has none.
func Validate(raw []byte, headers []string) (Recipe, error) {
	fields, ok := object(raw)
	if !ok {
		return Recipe{}, invalid("", "The recipe must be a JSON object.")
	}
	for _, k := range sortedKeys(fields) {
		switch k {
		case "version", "bindings", "instructions", "steps":
		default:
			return Recipe{}, invalid(k, fmt.Sprintf(
				"Unknown field %q in the recipe; allowed: version, bindings, instructions, steps.", k))
		}
	}
	if err := checkVersion(fields["version"]); err != nil {
		return Recipe{}, err
	}
	bindings, err := ParseBindings(fields["bindings"])
	if err != nil {
		return Recipe{}, err
	}
	if err := CheckHeaders(bindings, headers); err != nil {
		return Recipe{}, err
	}
	steps, err := decodeSteps(fields["steps"])
	if err != nil {
		return Recipe{}, err
	}
	if err := CheckSteps(steps); err != nil {
		var se *StepError
		if errors.As(err, &se) {
			return Recipe{}, invalid(se.Path, se.Message)
		}
		return Recipe{}, err
	}
	instructions, err := checkInstructions(fields["instructions"], steps)
	if err != nil {
		return Recipe{}, err
	}
	return Recipe{Version: Version, Bindings: bindings, Instructions: instructions, Steps: steps}, nil
}

// FromInstructions builds a recipe from instruction-bar lines and a bindings
// object. Empty lines are skipped; line numbers in errors count every line so
// they match what the analyst sees. Instructions are kept as typed (trimmed).
func FromInstructions(lines []string, bindings json.RawMessage, headers []string) (Recipe, error) {
	var parsed []grammar.Line
	for i, raw := range lines {
		text := strings.TrimSpace(raw)
		if text == "" {
			continue
		}
		n := i + 1
		if utf8.RuneCountInString(text) > MaxInstructionChars {
			return Recipe{}, lineError(CodeInvalidInstruction, n, text,
				fmt.Sprintf("Line %d is longer than %d characters.", n, MaxInstructionChars))
		}
		step, ok := grammar.ParseLine(text)
		if !ok {
			unknown := &grammar.UnknownError{Line: n, Text: text}
			return Recipe{}, lineError(CodeUnknownInstruction, n, text, unknown.Error())
		}
		parsed = append(parsed, grammar.Line{Number: n, Text: text, Step: step})
	}
	steps := make([]grammar.Step, len(parsed))
	texts := make([]string, len(parsed))
	for i, l := range parsed {
		steps[i], texts[i] = l.Step, l.Text
	}
	if err := CheckSteps(steps); err != nil {
		var se *StepError
		if errors.As(err, &se) {
			return Recipe{}, rephrase(se, parsed)
		}
		return Recipe{}, err
	}
	b, err := ParseBindings(bindings)
	if err != nil {
		return Recipe{}, err
	}
	if err := CheckHeaders(b, headers); err != nil {
		return Recipe{}, err
	}
	return Recipe{Version: Version, Bindings: b, Instructions: texts, Steps: steps}, nil
}

// rephrase turns a step rule violation into an error about instruction lines.
func rephrase(se *StepError, parsed []grammar.Line) error {
	if se.Kind == KindCount && len(parsed) == 0 {
		return &Error{Code: CodeInvalidInstruction, Message: "Enter at least one instruction, one per line."}
	}
	l := parsed[se.Index]
	var msg string
	switch se.Kind {
	case KindCount:
		msg = fmt.Sprintf("Line %d: at most %d instructions are allowed.", l.Number, MaxInstructions)
	case KindPrefix:
		msg = fmt.Sprintf("Line %d: the prefix in %q must be 1 to %d printable characters with no spaces.",
			l.Number, l.Text, MaxPrefixChars)
	case KindRepeated:
		msg = fmt.Sprintf("Line %d: %q repeats line %d; %q can be used only once.",
			l.Number, l.Text, parsed[se.First].Number, grammar.Name(l.Step.Op))
	case KindOrderNotLast:
		msg = fmt.Sprintf("Line %d: %q must be the last instruction.", l.Number, l.Text)
	default:
		msg = fmt.Sprintf("Line %d: %s", l.Number, se.Message)
	}
	return lineError(CodeInvalidInstruction, l.Number, l.Text, msg)
}

func checkVersion(raw json.RawMessage) error {
	if absent(raw) {
		return invalid("version", fmt.Sprintf("The recipe has no \"version\"; expected %q.", Version))
	}
	v, ok := text(raw)
	if !ok {
		return invalid("version", fmt.Sprintf("\"version\" must be the text %q.", Version))
	}
	if v != Version {
		return invalid("version", fmt.Sprintf("Unsupported recipe version %q; expected %q.", v, Version))
	}
	return nil
}

// ParseBindings checks a bindings object: exactly sku, cases and
// units_per_case, each a distinct, non-empty header name of at most
// MaxHeaderChars characters. Names are kept exactly as given.
func ParseBindings(raw json.RawMessage) (Bindings, error) {
	if absent(raw) {
		return Bindings{}, bindingError("bindings",
			"The recipe has no \"bindings\"; bind sku, cases and units_per_case to headers.")
	}
	fields, ok := object(raw)
	if !ok {
		return Bindings{}, bindingError("bindings", "\"bindings\" must be an object with sku, cases and units_per_case.")
	}
	for _, k := range sortedKeys(fields) {
		if k != "sku" && k != "cases" && k != "units_per_case" {
			return Bindings{}, bindingError("bindings."+k, fmt.Sprintf(
				"Unknown binding %q; bind exactly sku, cases and units_per_case.", k))
		}
	}
	var vals [3]string
	for i, b := range bindingKeys {
		path := "bindings." + b.key
		raw, present := fields[b.key]
		if !present || absent(raw) {
			return Bindings{}, bindingError(path, fmt.Sprintf(
				"Binding %q is missing; choose the header that holds %s.", b.key, b.holds))
		}
		v, ok := text(raw)
		if !ok {
			return Bindings{}, bindingError(path, fmt.Sprintf("Binding %q must be a header name (text).", b.key))
		}
		if strings.TrimSpace(v) == "" {
			return Bindings{}, bindingError(path, fmt.Sprintf(
				"Binding %q is empty; choose the header that holds %s.", b.key, b.holds))
		}
		if utf8.RuneCountInString(v) > MaxHeaderChars {
			return Bindings{}, bindingError(path, fmt.Sprintf(
				"Binding %q is longer than %d characters.", b.key, MaxHeaderChars))
		}
		for j := range i {
			if vals[j] == v {
				return Bindings{}, bindingError(path, fmt.Sprintf(
					"Bindings %q and %q both use %q; choose three different headers.", bindingKeys[j].key, b.key, v))
			}
		}
		vals[i] = v
	}
	return Bindings{SKU: vals[0], Cases: vals[1], UnitsPerCase: vals[2]}, nil
}

// CheckHeaders reports the first binding that is not exactly one of headers:
// a name that no column has, or one that heads more than one column (the
// engine could not tell which to read). An empty headers list means the file
// is not known yet, so nothing is checked.
func CheckHeaders(b Bindings, headers []string) error {
	if len(headers) == 0 {
		return nil
	}
	for i, v := range b.values() {
		key := bindingKeys[i].key
		var columns []int
		for j, h := range headers {
			if h == v {
				columns = append(columns, j+1)
			}
		}
		switch len(columns) {
		case 1:
			continue
		case 0:
			return &Error{
				Code:    CodeUnknownHeader,
				Message: fmt.Sprintf("Binding %q names %q, which is not a header in this file.", key, v),
				Path:    "bindings." + key,
				Header:  v,
			}
		default:
			return &Error{
				Code: CodeUnknownHeader,
				Message: fmt.Sprintf("Binding %q names %q, which heads more than one column (columns %d and %d); "+
					"rename one of them so the binding is unambiguous.", key, v, columns[0], columns[1]),
				Path:   "bindings." + key,
				Header: v,
			}
		}
	}
	return nil
}

var stepKeys = map[string][]string{
	grammar.OpStripPrefix:      {"op", "field", "prefix"},
	grammar.OpMultiply:         {"op", "left", "right", "into"},
	grammar.OpRejectDuplicates: {"op", "field"},
	grammar.OpOrder:            {"op", "rejected"},
}

const opList = "strip_prefix, multiply, reject_duplicates or order"

// DecodeStep decodes one step strictly: an object whose keys are exactly the
// ones its op uses, each with a text value. index is the 0-based position
// used in messages. Values are checked by CheckSteps.
func DecodeStep(raw json.RawMessage, index int) (grammar.Step, error) {
	n, at := index+1, fmt.Sprintf("steps[%d]", index)
	fields, ok := object(raw)
	if !ok {
		return grammar.Step{}, invalid(at, fmt.Sprintf("Step %d must be an object with an \"op\".", n))
	}
	opRaw, present := fields["op"]
	if !present {
		return grammar.Step{}, invalid(at+".op", fmt.Sprintf("Step %d has no \"op\"; use %s.", n, opList))
	}
	op, _ := text(opRaw)
	keys, known := stepKeys[op]
	if !known {
		return grammar.Step{}, invalid(at+".op", fmt.Sprintf("Step %d has unknown op %s; use %s.", n, show(opRaw), opList))
	}
	for _, k := range sortedKeys(fields) {
		if !slices.Contains(keys, k) {
			return grammar.Step{}, invalid(at+"."+k, fmt.Sprintf(
				"Step %d (%s) has unknown field %q; allowed: %s.", n, op, k, strings.Join(keys, ", ")))
		}
	}
	vals := make(map[string]string, len(keys))
	for _, k := range keys[1:] {
		v, present := fields[k]
		if !present {
			return grammar.Step{}, invalid(at+"."+k, fmt.Sprintf("Step %d (%s) is missing %q.", n, op, k))
		}
		s, ok := text(v)
		if !ok {
			return grammar.Step{}, invalid(at+"."+k, fmt.Sprintf("Step %d (%s): %q must be text.", n, op, k))
		}
		vals[k] = s
	}
	return grammar.Step{
		Op:       op,
		Field:    vals["field"],
		Prefix:   vals["prefix"],
		Left:     vals["left"],
		Right:    vals["right"],
		Into:     vals["into"],
		Rejected: vals["rejected"],
	}, nil
}

// CheckSteps applies the step rules: 1 to MaxSteps steps; strip_prefix
// (field "sku", prefix of 1 to MaxPrefixChars printable characters without
// spaces; may repeat); multiply (cases × units_per_case into units),
// reject_duplicates (field "sku") and order (rejected "first" or "last") at
// most once each; order last. Violations are reported as *StepError.
func CheckSteps(steps []grammar.Step) error {
	if len(steps) == 0 {
		return &StepError{Kind: KindCount, Index: -1, Path: "steps", Message: "The recipe needs at least one step."}
	}
	if len(steps) > MaxSteps {
		return &StepError{Kind: KindCount, Index: MaxSteps, Path: "steps", Message: fmt.Sprintf(
			"The recipe has %d steps; at most %d are allowed.", len(steps), MaxSteps)}
	}
	first := make(map[string]int)
	for i, s := range steps {
		if err := checkStep(i, s); err != nil {
			return err
		}
		if s.Op == grammar.OpStripPrefix {
			continue
		}
		if j, seen := first[s.Op]; seen {
			return &StepError{Kind: KindRepeated, Index: i, First: j, Path: fmt.Sprintf("steps[%d]", i),
				Message: fmt.Sprintf("Step %d (%s) repeats step %d; %s can be used only once.", i+1, s.Op, j+1, s.Op)}
		}
		first[s.Op] = i
	}
	if j, ok := first[grammar.OpOrder]; ok && j != len(steps)-1 {
		return &StepError{Kind: KindOrderNotLast, Index: j, Path: fmt.Sprintf("steps[%d]", j),
			Message: fmt.Sprintf("Step %d (order) must be the last step.", j+1)}
	}
	return nil
}

func checkStep(i int, s grammar.Step) error {
	at := fmt.Sprintf("steps[%d]", i)
	bad := func(field, want, got string) error {
		return &StepError{Kind: KindValue, Index: i, Path: at + "." + field,
			Message: fmt.Sprintf("Step %d (%s): %q must be %s (got %q).", i+1, s.Op, field, want, got)}
	}
	var canonical grammar.Step
	switch s.Op {
	case grammar.OpStripPrefix:
		if s.Field != "sku" {
			return bad("field", `"sku"`, s.Field)
		}
		if !validPrefix(s.Prefix) {
			return &StepError{Kind: KindPrefix, Index: i, Path: at + ".prefix", Message: fmt.Sprintf(
				"Step %d (strip_prefix): \"prefix\" must be 1 to %d printable characters, with no spaces or surrounding quotes (got %q).",
				i+1, MaxPrefixChars, s.Prefix)}
		}
		canonical = grammar.StripPrefix(s.Prefix)
	case grammar.OpMultiply:
		switch {
		case s.Left != "cases":
			return bad("left", `"cases"`, s.Left)
		case s.Right != "units_per_case":
			return bad("right", `"units_per_case"`, s.Right)
		case s.Into != "units":
			return bad("into", `"units"`, s.Into)
		}
		canonical = grammar.Multiply()
	case grammar.OpRejectDuplicates:
		if s.Field != "sku" {
			return bad("field", `"sku"`, s.Field)
		}
		canonical = grammar.RejectDuplicates()
	case grammar.OpOrder:
		if s.Rejected != grammar.RejectedFirst && s.Rejected != grammar.RejectedLast {
			return bad("rejected", `"first" or "last"`, s.Rejected)
		}
		canonical = grammar.Order(s.Rejected)
	default:
		return &StepError{Kind: KindValue, Index: i, Path: at + ".op",
			Message: fmt.Sprintf("Step %d has unknown op %q; use %s.", i+1, s.Op, opList)}
	}
	if s != canonical {
		return &StepError{Kind: KindValue, Index: i, Path: at,
			Message: fmt.Sprintf("Step %d (%s) sets fields that %s does not use.", i+1, s.Op, s.Op)}
	}
	return nil
}

// validPrefix reports whether p is 1 to MaxPrefixChars characters, each a
// printable character of any script other than a space, and not wrapped in a
// pair of quotes. This keeps every valid step expressible as a one-word
// "strip <prefix> from SKU" line that parses back to the same step. (The
// engine also accepts plain spaces inside a prefix; this check is stricter.)
func validPrefix(p string) bool {
	n := utf8.RuneCountInString(p)
	if n == 0 || n > MaxPrefixChars || !utf8.ValidString(p) || grammar.Quoted(p) {
		return false
	}
	for _, c := range p {
		if !unicode.IsPrint(c) || unicode.IsSpace(c) {
			return false
		}
	}
	return true
}

func decodeSteps(raw json.RawMessage) ([]grammar.Step, error) {
	if absent(raw) {
		return nil, invalid("steps", "The recipe has no \"steps\"; add at least one step.")
	}
	items, ok := array(raw)
	if !ok {
		return nil, invalid("steps", "\"steps\" must be a list of steps.")
	}
	if len(items) > MaxSteps {
		return nil, invalid("steps", fmt.Sprintf("The recipe has %d steps; at most %d are allowed.", len(items), MaxSteps))
	}
	steps := make([]grammar.Step, 0, len(items))
	for i, item := range items {
		s, err := DecodeStep(item, i)
		if err != nil {
			return nil, err
		}
		steps = append(steps, s)
	}
	return steps, nil
}

// checkInstructions checks the human form against the steps and returns the
// normalized lines. Absent instructions are filled in canonically.
func checkInstructions(raw json.RawMessage, steps []grammar.Step) ([]string, error) {
	if absent(raw) {
		lines := make([]string, len(steps))
		for i, s := range steps {
			lines[i] = grammar.Canonical(s)
		}
		return lines, nil
	}
	items, ok := array(raw)
	if !ok {
		return nil, invalid("instructions", "\"instructions\" must be a list of text lines.")
	}
	if len(items) > MaxInstructions {
		return nil, invalid("instructions", fmt.Sprintf(
			"\"instructions\" has %d lines; at most %d are allowed.", len(items), MaxInstructions))
	}
	lines := make([]string, len(items))
	for i, item := range items {
		path := fmt.Sprintf("instructions[%d]", i)
		s, ok := text(item)
		switch {
		case !ok:
			return nil, invalid(path, fmt.Sprintf("Instruction %d must be text.", i+1))
		case strings.ContainsAny(s, "\r\n"):
			return nil, invalid(path, fmt.Sprintf("Instruction %d must be a single line.", i+1))
		case utf8.RuneCountInString(strings.TrimSpace(s)) > MaxInstructionChars:
			return nil, invalid(path, fmt.Sprintf("Instruction %d is longer than %d characters.", i+1, MaxInstructionChars))
		}
		lines[i] = s
	}
	parsed, err := grammar.Parse(lines)
	if err != nil {
		var unknown *grammar.UnknownError
		if errors.As(err, &unknown) {
			return nil, &Error{
				Code:        CodeUnknownInstruction,
				Message:     unknown.Error(),
				Path:        fmt.Sprintf("instructions[%d]", unknown.Line-1),
				Line:        unknown.Line,
				Instruction: unknown.Text,
			}
		}
		return nil, err
	}
	for k := range max(len(parsed), len(steps)) {
		switch {
		case k >= len(steps):
			l := parsed[k]
			return nil, mismatch(l, fmt.Sprintf(
				"Line %d %q has no matching step; the recipe has %d steps. Remove the line or add its step.",
				l.Number, l.Text, len(steps)))
		case k >= len(parsed):
			next := 1
			if len(parsed) > 0 {
				next = parsed[len(parsed)-1].Number + 1
			}
			want := grammar.Canonical(steps[k])
			return nil, &Error{
				Code:    CodeInstructionsMismatch,
				Message: fmt.Sprintf("Step %d has no matching instruction line; add %q as line %d.", k+1, want, next),
				Path:    "instructions",
				Line:    next,
			}
		case parsed[k].Step != steps[k]:
			l := parsed[k]
			return nil, mismatch(l, fmt.Sprintf(
				"Line %d %q does not match step %d, which reads %q. Edit the line or the step so they agree.",
				l.Number, l.Text, k+1, grammar.Canonical(steps[k])))
		}
	}
	out := make([]string, len(parsed))
	for i, l := range parsed {
		out[i] = l.Text
	}
	return out, nil
}

func mismatch(l grammar.Line, msg string) *Error {
	return &Error{
		Code:        CodeInstructionsMismatch,
		Message:     msg,
		Path:        fmt.Sprintf("instructions[%d]", l.Number-1),
		Line:        l.Number,
		Instruction: l.Text,
	}
}

func invalid(path, msg string) *Error {
	return &Error{Code: CodeInvalidRecipe, Message: msg, Path: path}
}

func bindingError(path, msg string) *Error {
	return &Error{Code: CodeInvalidBindings, Message: msg, Path: path}
}

func lineError(code string, line int, instruction, msg string) *Error {
	return &Error{Code: code, Message: msg, Line: line, Instruction: instruction}
}

// JSON helpers. Fields are compared exactly (encoding/json matches struct
// fields case-insensitively, so objects are decoded as maps instead).

func absent(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || string(t) == "null"
}

func object(raw []byte) (map[string]json.RawMessage, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil, false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return nil, false
	}
	return m, true
}

func array(raw json.RawMessage) ([]json.RawMessage, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(t, &items); err != nil {
		return nil, false
	}
	return items, true
}

func text(raw json.RawMessage) (string, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(t, &s); err != nil {
		return "", false
	}
	return s, true
}

// show renders a JSON value for a message, quoted when it is text.
func show(raw json.RawMessage) string {
	if s, ok := text(raw); ok {
		return fmt.Sprintf("%q", s)
	}
	t := []rune(string(bytes.TrimSpace(raw)))
	if len(t) > 40 {
		return string(t[:40]) + "…"
	}
	return string(t)
}

func sortedKeys(m map[string]json.RawMessage) []string {
	return slices.Sorted(maps.Keys(m))
}
