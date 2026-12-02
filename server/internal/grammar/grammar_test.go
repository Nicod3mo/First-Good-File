package grammar

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseLineEachForm(t *testing.T) {
	tests := []struct {
		in   string
		want Step
	}{
		{"strip SKU- from SKU", StripPrefix("SKU-")},
		{"multiply cases by units per case", Multiply()},
		{"multiply cases by pack size", Multiply()},
		{"reject duplicate SKUs", RejectDuplicates()},
		{"show rejected rows first", Order(RejectedFirst)},
		{"show rejected rows last", Order(RejectedLast)},
	}
	for _, tt := range tests {
		got, ok := ParseLine(tt.in)
		if !ok || got != tt.want {
			t.Errorf("ParseLine(%q) = %+v, %v; want %+v, true", tt.in, got, ok, tt.want)
		}
	}
}

func TestParseLineCaseSpacingAndPeriod(t *testing.T) {
	tests := []struct {
		in   string
		want Step
	}{
		{"STRIP SKU- FROM sku", StripPrefix("SKU-")},
		{"  strip   SKU-   from   SKU.  ", StripPrefix("SKU-")},
		{"Strip ITEM_ from Sku.", StripPrefix("ITEM_")},
		{"strip sku- from SKU", StripPrefix("sku-")},        // the prefix keeps its case
		{"strip SKU. from SKU.", StripPrefix("SKU.")},       // only the final period is optional
		{"strip from from SKU", StripPrefix("from")},        // the prefix is positional
		{"strip\tSKU-\tfrom\tSKU", StripPrefix("SKU-")},     // tabs are spaces
		{"Multiply Cases By Units Per Case.", Multiply()},   // title case
		{"multiply  cases by\u00a0pack   size", Multiply()}, // a no-break space counts as a space
		{"REJECT DUPLICATE skus.", RejectDuplicates()},
		{"Show Rejected Rows LAST", Order(RejectedLast)},
		{"show rejected rows first .", Order(RejectedFirst)},
		// One pair of matching quotes around the prefix is optional.
		{`strip "SKU-" from SKU`, StripPrefix("SKU-")},
		{"strip 'SKU-' from SKU", StripPrefix("SKU-")},
		{"strip \u201cSKU-\u201d from SKU", StripPrefix("SKU-")},
		{"strip \u2018SKU-\u2019 from SKU", StripPrefix("SKU-")},
		{`strip "SKU- from SKU`, StripPrefix(`"SKU-`)}, // unbalanced: kept as typed
		{`strip "" from SKU`, StripPrefix(`""`)},       // nothing inside: kept (and rejected by the recipe rules)
	}
	for _, tt := range tests {
		got, ok := ParseLine(tt.in)
		if !ok || got != tt.want {
			t.Errorf("ParseLine(%q) = %+v, %v; want %+v, true", tt.in, got, ok, tt.want)
		}
	}
}

func TestParseLineRejectsEverythingElse(t *testing.T) {
	for _, in := range []string{
		"",
		".",
		"strip from SKU",
		"strip SKU- from",
		"strip SKU- from item",
		"strip SKU- SKU- from SKU",
		"strip SKU- from SKU..",
		"strip SKU- from SKU please",
		"multiply cases by units",
		"multiply cases by pack sizes",
		"multiply units per case by cases",
		"multiply cases",
		"reject duplicates",
		"reject duplicate SKU",
		"show rejected rows",
		"show rejected rows middle",
		"show accepted rows first",
		"sort rejected rows first",
		"delete everything",
	} {
		if got, ok := ParseLine(in); ok {
			t.Errorf("ParseLine(%q) = %+v, true; want it rejected", in, got)
		}
	}
}

func TestParseSkipsEmptyLinesAndCountsThem(t *testing.T) {
	got, err := Parse([]string{"", "  strip SKU- from SKU  ", "   ", "reject duplicate SKUs."})
	if err != nil {
		t.Fatal(err)
	}
	want := []Line{
		{Number: 2, Text: "strip SKU- from SKU", Step: StripPrefix("SKU-")},
		{Number: 4, Text: "reject duplicate SKUs.", Step: RejectDuplicates()},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %+v\nwant %+v", got, want)
	}
}

func TestParseNamesTheUnknownLineAndListsTheForms(t *testing.T) {
	_, err := Parse([]string{"strip SKU- from SKU", "", "  frobnicate the SKUs  ", "reject duplicate SKUs"})
	var unknown *UnknownError
	if !errors.As(err, &unknown) {
		t.Fatalf("Parse error = %v; want *UnknownError", err)
	}
	if unknown.Line != 3 || unknown.Text != "frobnicate the SKUs" {
		t.Errorf("got line %d %q; want line 3 %q", unknown.Line, unknown.Text, "frobnicate the SKUs")
	}
	msg := err.Error()
	for _, want := range []string{
		`Line 3: "frobnicate the SKUs" is not a supported instruction.`,
		"strip <prefix> from SKU", "strip SKU- from SKU",
		"multiply cases by units per case", `"pack size" also works`,
		"reject duplicate SKUs",
		"show rejected rows first", "show rejected rows last",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q does not mention %q", msg, want)
		}
	}
}

func TestCanonicalRoundTrips(t *testing.T) {
	for _, s := range []Step{
		StripPrefix("SKU-"), StripPrefix("a.b"), StripPrefix("~!@#$%^&*()"), StripPrefix("from"),
		StripPrefix("SKÜ-"), StripPrefix("品番-"),
		StripPrefix(`"SKU-`), StripPrefix(`SKU-"`), StripPrefix("'"),
		Multiply(), RejectDuplicates(), Order(RejectedFirst), Order(RejectedLast),
	} {
		line := Canonical(s)
		got, ok := ParseLine(line)
		if !ok || got != s {
			t.Errorf("ParseLine(Canonical(%+v) = %q) = %+v, %v", s, line, got, ok)
		}
	}
	if got := Canonical(Step{Op: "explode"}); got != "" {
		t.Errorf("Canonical(unknown op) = %q; want empty", got)
	}
}

func TestFormsExamplesParse(t *testing.T) {
	forms := Forms()
	if len(forms) != 4 {
		t.Fatalf("got %d forms; want 4", len(forms))
	}
	for _, f := range forms {
		if f.Form == "" || f.Description == "" {
			t.Errorf("form %+v is incomplete", f)
		}
		if _, ok := ParseLine(f.Example); !ok {
			t.Errorf("example %q of %q does not parse", f.Example, f.Form)
		}
	}
	forms[0].Form = "changed"
	if Forms()[0].Form == "changed" {
		t.Error("Forms returned shared state")
	}
}

func TestStepJSONMatchesRecipeFormat(t *testing.T) {
	tests := []struct {
		step Step
		want string
	}{
		{StripPrefix("SKU-"), `{"op":"strip_prefix","field":"sku","prefix":"SKU-"}`},
		{Multiply(), `{"op":"multiply","left":"cases","right":"units_per_case","into":"units"}`},
		{RejectDuplicates(), `{"op":"reject_duplicates","field":"sku"}`},
		{Order(RejectedFirst), `{"op":"order","rejected":"first"}`},
	}
	for _, tt := range tests {
		got, err := json.Marshal(tt.step)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tt.want {
			t.Errorf("json.Marshal(%+v) = %s; want %s", tt.step, got, tt.want)
		}
	}
}

func TestNameOfEachOp(t *testing.T) {
	for _, op := range []string{OpStripPrefix, OpMultiply, OpRejectDuplicates, OpOrder} {
		if Name(op) == op {
			t.Errorf("Name(%q) has no human name", op)
		}
	}
	if Name("explode") != "explode" {
		t.Error("Name of an unknown op should be the op itself")
	}
}

func TestQuotedMatchesWhatAnInstructionLineUnwraps(t *testing.T) {
	for _, s := range []string{`"SKU-"`, "'SKU-'", "\u201cSKU-\u201d", "\u2018SKU-\u2019", `""`, "''"} {
		if !Quoted(s) {
			t.Errorf("Quoted(%q) = false", s)
		}
	}
	for _, s := range []string{"SKU-", `"SKU-`, `SKU-"`, `"`, "'", `"SKU-'`, "a\"b\"c"} {
		if Quoted(s) {
			t.Errorf("Quoted(%q) = true", s)
		}
		// What is not quoted comes back unchanged from an instruction line.
		if got, ok := ParseLine("strip " + s + " from SKU"); !ok || got.Prefix != s {
			t.Errorf("ParseLine(strip %s from SKU) = %+v, %v", s, got, ok)
		}
	}
}
