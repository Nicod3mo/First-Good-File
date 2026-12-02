// Package grammar owns First Good File's instruction language: it turns
// lines such as "strip SKU- from SKU" into recipe steps and renders steps
// back into canonical instruction lines.
//
// Matching ignores case, extra spaces and one trailing period. Empty lines
// are skipped. Anything else is rejected with the list of supported forms.
package grammar

import (
	"fmt"
	"slices"
	"strings"
)

// Operation names used in recipe steps.
const (
	OpStripPrefix      = "strip_prefix"
	OpMultiply         = "multiply"
	OpRejectDuplicates = "reject_duplicates"
	OpOrder            = "order"
)

// Values of an order step's "rejected" field.
const (
	RejectedFirst = "first"
	RejectedLast  = "last"
)

// Step is one recipe step. Only the fields that belong to Op are set, and the
// JSON field order matches the recipe format.
type Step struct {
	Op       string `json:"op"`
	Field    string `json:"field,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	Left     string `json:"left,omitempty"`
	Right    string `json:"right,omitempty"`
	Into     string `json:"into,omitempty"`
	Rejected string `json:"rejected,omitempty"`
}

// StripPrefix returns the step for "strip <prefix> from SKU".
func StripPrefix(prefix string) Step {
	return Step{Op: OpStripPrefix, Field: "sku", Prefix: prefix}
}

// Multiply returns the step for "multiply cases by units per case".
func Multiply() Step {
	return Step{Op: OpMultiply, Left: "cases", Right: "units_per_case", Into: "units"}
}

// RejectDuplicates returns the step for "reject duplicate SKUs".
func RejectDuplicates() Step {
	return Step{Op: OpRejectDuplicates, Field: "sku"}
}

// Order returns the step for "show rejected rows first" (RejectedFirst) or
// "show rejected rows last" (RejectedLast).
func Order(rejected string) Step {
	return Step{Op: OpOrder, Rejected: rejected}
}

// Form describes one supported instruction for people and for the UI.
type Form struct {
	Form        string `json:"form"`
	Example     string `json:"example"`
	Description string `json:"description"`
}

var forms = []Form{
	{
		Form:        "strip <prefix> from SKU",
		Example:     "strip SKU- from SKU",
		Description: "Removes <prefix> from the start of each SKU that has it. The prefix is one word with no spaces and keeps its case; quotes around it are optional.",
	},
	{
		Form:        "multiply cases by units per case",
		Example:     "multiply cases by units per case",
		Description: "Computes units = cases × units per case for every row. \"pack size\" works in place of \"units per case\".",
	},
	{
		Form:        "reject duplicate SKUs",
		Example:     "reject duplicate SKUs",
		Description: "Rejects every row whose SKU, after stripping, appears more than once.",
	},
	{
		Form:        "show rejected rows <first|last>",
		Example:     "show rejected rows first",
		Description: "Lists rejected rows before (first) or after (last) accepted rows. Must be the last instruction.",
	},
}

// Forms returns the supported instruction forms with examples.
func Forms() []Form {
	return slices.Clone(forms)
}

// Help is a one-paragraph summary of the supported forms, used in error
// messages so that they stand on their own.
const Help = `Supported instructions: "strip <prefix> from SKU" (e.g. "strip SKU- from SKU"), ` +
	`"multiply cases by units per case" ("pack size" also works), "reject duplicate SKUs", ` +
	`and "show rejected rows first" or "show rejected rows last". ` +
	`Case, extra spaces and a final period do not matter.`

// UnknownError reports a line that is not a supported instruction.
type UnknownError struct {
	Line int    // 1-based position of the line in the input
	Text string // the line without surrounding spaces
}

func (e *UnknownError) Error() string {
	return fmt.Sprintf("Line %d: %q is not a supported instruction. %s", e.Line, e.Text, Help)
}

// Line is one parsed, non-empty instruction line.
type Line struct {
	Number int    // 1-based position of the line in the input
	Text   string // the line without surrounding spaces
	Step   Step
}

// ParseLine parses a single non-empty instruction. It reports false when the
// text is not a supported instruction.
func ParseLine(text string) (Step, bool) {
	t := strings.TrimSpace(text)
	if strings.HasSuffix(t, ".") {
		t = strings.TrimSpace(strings.TrimSuffix(t, "."))
	}
	w := strings.Fields(t)
	switch {
	case len(w) == 4 && eq(w[0], "strip") && eq(w[2], "from") && eq(w[3], "sku"):
		return StripPrefix(unquote(w[1])), true
	case words(w, "multiply", "cases", "by", "units", "per", "case"),
		words(w, "multiply", "cases", "by", "pack", "size"):
		return Multiply(), true
	case words(w, "reject", "duplicate", "skus"):
		return RejectDuplicates(), true
	case words(w, "show", "rejected", "rows", "first"):
		return Order(RejectedFirst), true
	case words(w, "show", "rejected", "rows", "last"):
		return Order(RejectedLast), true
	}
	return Step{}, false
}

// Parse parses instruction lines in order, skipping empty ones. Line numbers
// count every input line, empty or not. The first unsupported line is
// reported as an *UnknownError.
func Parse(lines []string) ([]Line, error) {
	var out []Line
	for i, raw := range lines {
		text := strings.TrimSpace(raw)
		if text == "" {
			continue
		}
		step, ok := ParseLine(text)
		if !ok {
			return nil, &UnknownError{Line: i + 1, Text: text}
		}
		out = append(out, Line{Number: i + 1, Text: text, Step: step})
	}
	return out, nil
}

// Canonical returns the canonical instruction for a step; parsing it gives
// the step back. It returns "" for an unknown op.
func Canonical(s Step) string {
	switch s.Op {
	case OpStripPrefix:
		return "strip " + s.Prefix + " from SKU"
	case OpMultiply:
		return "multiply cases by units per case"
	case OpRejectDuplicates:
		return "reject duplicate SKUs"
	case OpOrder:
		return "show rejected rows " + s.Rejected
	}
	return ""
}

// Name is the human name of an operation, as it reads in the instruction bar.
func Name(op string) string {
	switch op {
	case OpStripPrefix:
		return "strip <prefix> from SKU"
	case OpMultiply:
		return "multiply cases by units per case"
	case OpRejectDuplicates:
		return "reject duplicate SKUs"
	case OpOrder:
		return "show rejected rows first/last"
	}
	return op
}

// quotePairs are the quotes a prefix may be wrapped in on an instruction line.
var quotePairs = [][2]string{{`"`, `"`}, {"'", "'"}, {"\u201c", "\u201d"}, {"\u2018", "\u2019"}}

// unquote removes one pair of matching quotes around a prefix, so that
// `strip "SKU-" from SKU` means the same as `strip SKU- from SKU`. Recipes
// never hold quote-wrapped prefixes (see Quoted), so canonical lines still
// round-trip.
func unquote(s string) string {
	for _, q := range quotePairs {
		if len(s) > len(q[0])+len(q[1]) && strings.HasPrefix(s, q[0]) && strings.HasSuffix(s, q[1]) {
			return s[len(q[0]) : len(s)-len(q[1])]
		}
	}
	return s
}

// Quoted reports whether s starts and ends with a pair of quotes that an
// instruction line would remove, or is just such a pair. A prefix like that
// could not be written as an instruction that parses back to it.
func Quoted(s string) bool {
	for _, q := range quotePairs {
		if len(s) >= len(q[0])+len(q[1]) && strings.HasPrefix(s, q[0]) && strings.HasSuffix(s, q[1]) {
			return true
		}
	}
	return false
}

func eq(word, want string) bool { return strings.EqualFold(word, want) }

func words(got []string, want ...string) bool {
	return slices.EqualFunc(got, want, eq)
}
