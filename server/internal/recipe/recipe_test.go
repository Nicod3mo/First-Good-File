package recipe

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Nicod3mo/First-Good-File/server/internal/demo"
	"github.com/Nicod3mo/First-Good-File/server/internal/grammar"
)

var demoHeaders = []string{"Item Code", "Description", "Cases", "Pack Size", "Warehouse"}

var defaultInstructions = []string{
	"strip SKU- from SKU",
	"multiply cases by units per case",
	"reject duplicate SKUs",
	"show rejected rows first",
}

var demoRecipe = Recipe{
	Version:      Version,
	Bindings:     Bindings{SKU: "Item Code", Cases: "Cases", UnitsPerCase: "Pack Size"},
	Instructions: defaultInstructions,
	Steps: []grammar.Step{
		grammar.StripPrefix("SKU-"),
		grammar.Multiply(),
		grammar.RejectDuplicates(),
		grammar.Order(grammar.RejectedFirst),
	},
}

const demoBindings = `{"sku":"Item Code","cases":"Cases","units_per_case":"Pack Size"}`

// demoDoc returns the demo recipe as a generic document to mutate.
func demoDoc(t *testing.T) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(demo.Recipe, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func docSteps(doc map[string]any) []any                { return doc["steps"].([]any) }
func docStep(doc map[string]any, i int) map[string]any { return docSteps(doc)[i].(map[string]any) }
func docBindings(doc map[string]any) map[string]any    { return doc["bindings"].(map[string]any) }

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func asError(t *testing.T, err error) *Error {
	t.Helper()
	var re *Error
	if !errors.As(err, &re) {
		t.Fatalf("error = %v (%T); want *recipe.Error", err, err)
	}
	return re
}

func TestValidateDemoRecipe(t *testing.T) {
	got, err := Validate(demo.Recipe, demoHeaders)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, demoRecipe) {
		t.Errorf("Validate(demo) = %+v\nwant %+v", got, demoRecipe)
	}
	// The normalized form is the demo file itself, compacted.
	var want bytes.Buffer
	if err := json.Compact(&want, demo.Recipe); err != nil {
		t.Fatal(err)
	}
	if out := marshal(t, got); !bytes.Equal(out, want.Bytes()) {
		t.Errorf("normalized JSON\n%s\nwant\n%s", out, want.Bytes())
	}
}

func TestValidateIsIdempotent(t *testing.T) {
	first, err := Validate(demo.Recipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Validate(marshal(t, first), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("revalidating changed the recipe:\n%+v\n%+v", first, second)
	}
}

func TestValidateAcceptsVariants(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(map[string]any)
		headers []string
		check   func(*testing.T, Recipe)
	}{
		{
			name:   "instructions absent are filled in canonically",
			mutate: func(d map[string]any) { delete(d, "instructions") },
			check: func(t *testing.T, r Recipe) {
				if !reflect.DeepEqual(r.Instructions, defaultInstructions) {
					t.Errorf("instructions = %q", r.Instructions)
				}
			},
		},
		{
			name:   "instructions null are filled in canonically",
			mutate: func(d map[string]any) { d["instructions"] = nil },
			check: func(t *testing.T, r Recipe) {
				if len(r.Instructions) != 4 {
					t.Errorf("instructions = %q", r.Instructions)
				}
			},
		},
		{
			name: "instruction variants, spacing and empty lines",
			mutate: func(d map[string]any) {
				d["instructions"] = []any{"  STRIP SKU- FROM sku.  ", "", "Multiply cases by pack size", "   ",
					"reject duplicate SKUs", "show rejected rows first."}
			},
			check: func(t *testing.T, r Recipe) {
				want := []string{"STRIP SKU- FROM sku.", "Multiply cases by pack size", "reject duplicate SKUs",
					"show rejected rows first."}
				if !reflect.DeepEqual(r.Instructions, want) {
					t.Errorf("instructions = %q; want %q", r.Instructions, want)
				}
			},
		},
		{
			name: "any three headers can be bound",
			mutate: func(d map[string]any) {
				d["bindings"] = map[string]any{"sku": "Artikel", "cases": "Kartons", "units_per_case": "Stück je Karton"}
			},
			headers: []string{"Kartons", "Artikel", "Stück je Karton", "Lager"},
		},
		{
			name:    "headers omitted skips the header check",
			mutate:  func(d map[string]any) { docBindings(d)["sku"] = "Not In File" },
			headers: nil,
		},
		{
			name:   "binding of exactly 128 characters (counted as characters, not bytes)",
			mutate: func(d map[string]any) { docBindings(d)["sku"] = strings.Repeat("é", MaxHeaderChars) },
		},
		{
			name: "only an order step",
			mutate: func(d map[string]any) {
				d["steps"] = []any{map[string]any{"op": "order", "rejected": "last"}}
				d["instructions"] = []any{"show rejected rows last"}
			},
		},
		{
			name: "several strip_prefix steps",
			mutate: func(d map[string]any) {
				d["steps"] = []any{
					map[string]any{"op": "strip_prefix", "field": "sku", "prefix": "SKU-"},
					map[string]any{"op": "strip_prefix", "field": "sku", "prefix": "00"},
				}
				d["instructions"] = []any{"strip SKU- from SKU", "strip 00 from SKU"}
			},
		},
		{
			name: "prefixes in any script",
			mutate: func(d map[string]any) {
				d["steps"] = []any{
					map[string]any{"op": "strip_prefix", "field": "sku", "prefix": "SKÜ-"},
					map[string]any{"op": "strip_prefix", "field": "sku", "prefix": "品番-"},
				}
				d["instructions"] = []any{"strip SKÜ- from SKU", "strip 品番- from SKU"}
			},
		},
		{
			name: "prefix of exactly 32 characters, counted as characters",
			mutate: func(d map[string]any) {
				p := strings.Repeat("Ü", 32)
				docStep(d, 0)["prefix"] = p
				d["instructions"].([]any)[0] = "strip " + p + " from SKU"
			},
		},
		{
			name: "prefix of exactly 32 printable characters",
			mutate: func(d map[string]any) {
				p := strings.Repeat("A", 31) + "~"
				docStep(d, 0)["prefix"] = p
				d["instructions"].([]any)[0] = "strip " + p + " from SKU"
			},
		},
		{
			name: "16 steps",
			mutate: func(d map[string]any) {
				var s []any
				for range MaxSteps {
					s = append(s, map[string]any{"op": "strip_prefix", "field": "sku", "prefix": "X-"})
				}
				d["steps"] = s
				delete(d, "instructions")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := demoDoc(t)
			tt.mutate(doc)
			got, err := Validate(marshal(t, doc), tt.headers)
			if err != nil {
				t.Fatalf("Validate: %v", err)
			}
			if tt.check != nil {
				tt.check(t, got)
			}
		})
	}
}

func TestValidateRejects(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(map[string]any)
		headers  []string
		code     string
		path     string
		contains string
		line     int
	}{
		// Top level and version.
		{"unknown top-level field", func(d map[string]any) { d["notes"] = "hi" },
			nil, CodeInvalidRecipe, "notes", `Unknown field "notes"`, 0},
		{"field names are case-sensitive", func(d map[string]any) { d["Version"] = d["version"]; delete(d, "version") },
			nil, CodeInvalidRecipe, "Version", `Unknown field "Version"`, 0},
		{"version missing", func(d map[string]any) { delete(d, "version") },
			nil, CodeInvalidRecipe, "version", `has no "version"`, 0},
		{"version wrong", func(d map[string]any) { d["version"] = "first-good-file.recipe.v2" },
			nil, CodeInvalidRecipe, "version", "Unsupported recipe version", 0},
		{"version not text", func(d map[string]any) { d["version"] = 1 },
			nil, CodeInvalidRecipe, "version", "must be the text", 0},

		// Bindings.
		{"bindings missing", func(d map[string]any) { delete(d, "bindings") },
			nil, CodeInvalidBindings, "bindings", `has no "bindings"`, 0},
		{"bindings null", func(d map[string]any) { d["bindings"] = nil },
			nil, CodeInvalidBindings, "bindings", `has no "bindings"`, 0},
		{"bindings not an object", func(d map[string]any) { d["bindings"] = []any{"Item Code"} },
			nil, CodeInvalidBindings, "bindings", "must be an object", 0},
		{"unknown binding", func(d map[string]any) { docBindings(d)["warehouse"] = "Warehouse" },
			nil, CodeInvalidBindings, "bindings.warehouse", `Unknown binding "warehouse"`, 0},
		{"binding missing", func(d map[string]any) { delete(docBindings(d), "cases") },
			nil, CodeInvalidBindings, "bindings.cases", "is missing", 0},
		{"binding not text", func(d map[string]any) { docBindings(d)["sku"] = 5 },
			nil, CodeInvalidBindings, "bindings.sku", "must be a header name", 0},
		{"binding empty", func(d map[string]any) { docBindings(d)["units_per_case"] = "" },
			nil, CodeInvalidBindings, "bindings.units_per_case", "is empty", 0},
		{"binding blank", func(d map[string]any) { docBindings(d)["cases"] = "   " },
			nil, CodeInvalidBindings, "bindings.cases", "is empty", 0},
		{"binding too long", func(d map[string]any) { docBindings(d)["sku"] = strings.Repeat("a", MaxHeaderChars+1) },
			nil, CodeInvalidBindings, "bindings.sku", "longer than 128", 0},
		{"bindings not distinct", func(d map[string]any) { docBindings(d)["cases"] = "Item Code" },
			nil, CodeInvalidBindings, "bindings.cases", `"sku" and "cases" both use "Item Code"`, 0},
		{"bindings not distinct (last)", func(d map[string]any) { docBindings(d)["units_per_case"] = "Cases" },
			nil, CodeInvalidBindings, "bindings.units_per_case", `"cases" and "units_per_case" both use`, 0},
		{"binding names a header the file does not have", func(d map[string]any) { docBindings(d)["cases"] = "Qty" },
			demoHeaders, CodeUnknownHeader, "bindings.cases", `names "Qty", which is not a header`, 0},
		{"header match is exact", func(d map[string]any) { docBindings(d)["sku"] = "item code" },
			demoHeaders, CodeUnknownHeader, "bindings.sku", "not a header", 0},

		// Steps: shape.
		{"steps missing", func(d map[string]any) { delete(d, "steps") },
			nil, CodeInvalidRecipe, "steps", `has no "steps"`, 0},
		{"steps not a list", func(d map[string]any) { d["steps"] = map[string]any{} },
			nil, CodeInvalidRecipe, "steps", "must be a list", 0},
		{"no steps", func(d map[string]any) { d["steps"] = []any{}; delete(d, "instructions") },
			nil, CodeInvalidRecipe, "steps", "at least one step", 0},
		{"17 steps", func(d map[string]any) {
			var s []any
			for range MaxSteps + 1 {
				s = append(s, map[string]any{"op": "strip_prefix", "field": "sku", "prefix": "X-"})
			}
			d["steps"] = s
			delete(d, "instructions")
		}, nil, CodeInvalidRecipe, "steps", "at most 16", 0},
		{"step not an object", func(d map[string]any) { docSteps(d)[0] = "strip" },
			nil, CodeInvalidRecipe, "steps[0]", "must be an object", 0},
		{"op missing", func(d map[string]any) { delete(docStep(d, 1), "op") },
			nil, CodeInvalidRecipe, "steps[1].op", `has no "op"`, 0},
		{"op unknown", func(d map[string]any) { docStep(d, 1)["op"] = "explode" },
			nil, CodeInvalidRecipe, "steps[1].op", `unknown op "explode"`, 0},
		{"op not text", func(d map[string]any) { docStep(d, 1)["op"] = 7 },
			nil, CodeInvalidRecipe, "steps[1].op", "unknown op 7", 0},
		{"op case-sensitive", func(d map[string]any) { docStep(d, 2)["op"] = "Reject_Duplicates" },
			nil, CodeInvalidRecipe, "steps[2].op", "unknown op", 0},
		{"unknown field in a step", func(d map[string]any) { docStep(d, 0)["into"] = "units" },
			nil, CodeInvalidRecipe, "steps[0].into", `unknown field "into"`, 0},
		{"field of another op", func(d map[string]any) { docStep(d, 3)["field"] = "sku" },
			nil, CodeInvalidRecipe, "steps[3].field", `unknown field "field"`, 0},
		{"step field missing", func(d map[string]any) { delete(docStep(d, 1), "into") },
			nil, CodeInvalidRecipe, "steps[1].into", `is missing "into"`, 0},
		{"step value not text", func(d map[string]any) { docStep(d, 2)["field"] = true },
			nil, CodeInvalidRecipe, "steps[2].field", "must be text", 0},

		// Steps: values.
		{"strip_prefix field", func(d map[string]any) { docStep(d, 0)["field"] = "name" },
			nil, CodeInvalidRecipe, "steps[0].field", `must be "sku"`, 0},
		{"multiply left", func(d map[string]any) { docStep(d, 1)["left"] = "boxes" },
			nil, CodeInvalidRecipe, "steps[1].left", `must be "cases"`, 0},
		{"multiply right", func(d map[string]any) { docStep(d, 1)["right"] = "cases" },
			nil, CodeInvalidRecipe, "steps[1].right", `must be "units_per_case"`, 0},
		{"multiply into", func(d map[string]any) { docStep(d, 1)["into"] = "total" },
			nil, CodeInvalidRecipe, "steps[1].into", `must be "units"`, 0},
		{"reject_duplicates field", func(d map[string]any) { docStep(d, 2)["field"] = "cases" },
			nil, CodeInvalidRecipe, "steps[2].field", `must be "sku"`, 0},
		{"order rejected", func(d map[string]any) { docStep(d, 3)["rejected"] = "middle" },
			nil, CodeInvalidRecipe, "steps[3].rejected", `must be "first" or "last"`, 0},
		{"order rejected is case-sensitive", func(d map[string]any) { docStep(d, 3)["rejected"] = "First" },
			nil, CodeInvalidRecipe, "steps[3].rejected", `"first" or "last"`, 0},
		{"prefix empty", func(d map[string]any) { docStep(d, 0)["prefix"] = "" },
			nil, CodeInvalidRecipe, "steps[0].prefix", "1 to 32 printable characters", 0},
		{"prefix too long", func(d map[string]any) { docStep(d, 0)["prefix"] = strings.Repeat("A", MaxPrefixChars+1) },
			nil, CodeInvalidRecipe, "steps[0].prefix", "1 to 32 printable characters", 0},
		{"prefix with a space", func(d map[string]any) { docStep(d, 0)["prefix"] = "SKU -" },
			nil, CodeInvalidRecipe, "steps[0].prefix", "no spaces", 0},
		{"prefix too long in characters", func(d map[string]any) { docStep(d, 0)["prefix"] = strings.Repeat("Ü", MaxPrefixChars+1) },
			nil, CodeInvalidRecipe, "steps[0].prefix", "1 to 32 printable characters", 0},
		{"prefix with a zero-width space", func(d map[string]any) { docStep(d, 0)["prefix"] = "SKU\u200b-" },
			nil, CodeInvalidRecipe, "steps[0].prefix", "printable characters", 0},
		{"prefix with a no-break space", func(d map[string]any) { docStep(d, 0)["prefix"] = "SKU\u00a0-" },
			nil, CodeInvalidRecipe, "steps[0].prefix", "no spaces", 0},
		{"prefix wrapped in curly quotes", func(d map[string]any) { docStep(d, 0)["prefix"] = "\u201cSKU-\u201d" },
			nil, CodeInvalidRecipe, "steps[0].prefix", "surrounding quotes", 0},
		{"prefix wrapped in double quotes", func(d map[string]any) { docStep(d, 0)["prefix"] = `"SKU-"` },
			nil, CodeInvalidRecipe, "steps[0].prefix", "surrounding quotes", 0},
		{"prefix wrapped in single quotes", func(d map[string]any) { docStep(d, 0)["prefix"] = "'SKU-'" },
			nil, CodeInvalidRecipe, "steps[0].prefix", "surrounding quotes", 0},
		{"prefix with a control character", func(d map[string]any) { docStep(d, 0)["prefix"] = "SKU\t" },
			nil, CodeInvalidRecipe, "steps[0].prefix", "printable characters", 0},

		// Steps: rules across steps.
		{"multiply twice", func(d map[string]any) {
			d["steps"] = append(docSteps(d)[:3:3], docStep(d, 1), docSteps(d)[3])
			delete(d, "instructions")
		}, nil, CodeInvalidRecipe, "steps[3]", "repeats step 2; multiply can be used only once", 0},
		{"reject_duplicates twice", func(d map[string]any) {
			d["steps"] = append(docSteps(d)[:3:3], docStep(d, 2), docSteps(d)[3])
			delete(d, "instructions")
		}, nil, CodeInvalidRecipe, "steps[3]", "reject_duplicates can be used only once", 0},
		{"order twice", func(d map[string]any) {
			d["steps"] = append(docSteps(d), map[string]any{"op": "order", "rejected": "last"})
			delete(d, "instructions")
		}, nil, CodeInvalidRecipe, "steps[4]", "order can be used only once", 0},
		{"order not last", func(d map[string]any) {
			s := docSteps(d)
			d["steps"] = []any{s[3], s[0], s[1], s[2]}
			delete(d, "instructions")
		}, nil, CodeInvalidRecipe, "steps[0]", "must be the last step", 0},

		// Instructions: shape.
		{"instructions not a list", func(d map[string]any) { d["instructions"] = "strip SKU- from SKU" },
			nil, CodeInvalidRecipe, "instructions", "must be a list", 0},
		{"instruction not text", func(d map[string]any) { d["instructions"].([]any)[1] = 2 },
			nil, CodeInvalidRecipe, "instructions[1]", "Instruction 2 must be text", 0},
		{"17 instructions", func(d map[string]any) {
			lines := d["instructions"].([]any)
			for len(lines) <= MaxInstructions {
				lines = append(lines, "")
			}
			d["instructions"] = lines
		}, nil, CodeInvalidRecipe, "instructions", "at most 16", 0},
		{"instruction too long", func(d map[string]any) { d["instructions"].([]any)[2] = strings.Repeat("x", 201) },
			nil, CodeInvalidRecipe, "instructions[2]", "longer than 200", 0},
		{"instruction with a line break", func(d map[string]any) {
			d["instructions"].([]any)[0] = "strip SKU- from SKU\nmultiply cases by units per case"
		}, nil, CodeInvalidRecipe, "instructions[0]", "single line", 0},

		// Instructions against steps.
		{"unknown instruction", func(d map[string]any) { d["instructions"].([]any)[1] = "add the units up" },
			nil, CodeUnknownInstruction, "instructions[1]", `Line 2: "add the units up" is not a supported instruction`, 2},
		{"line does not match its step", func(d map[string]any) { docStep(d, 0)["prefix"] = "ITEM-" },
			nil, CodeInstructionsMismatch, "instructions[0]", `which reads "strip ITEM- from SKU"`, 1},
		{"line order does not match", func(d map[string]any) {
			l := d["instructions"].([]any)
			l[1], l[2] = l[2], l[1]
		}, nil, CodeInstructionsMismatch, "instructions[1]", `Line 2 "reject duplicate SKUs" does not match step 2`, 2},
		{"different order direction", func(d map[string]any) { d["instructions"].([]any)[3] = "show rejected rows last" },
			nil, CodeInstructionsMismatch, "instructions[3]", "does not match step 4", 4},
		{"extra line", func(d map[string]any) {
			s := docSteps(d)
			d["steps"] = s[:3]
		}, nil, CodeInstructionsMismatch, "instructions[3]", "has no matching step", 4},
		{"missing line", func(d map[string]any) { d["instructions"] = d["instructions"].([]any)[:3] },
			nil, CodeInstructionsMismatch, "instructions", `add "show rejected rows first" as line 4`, 4},
		{"only empty lines", func(d map[string]any) { d["instructions"] = []any{"", " "} },
			nil, CodeInstructionsMismatch, "instructions", "Step 1 has no matching instruction line", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := demoDoc(t)
			tt.mutate(doc)
			_, err := Validate(marshal(t, doc), tt.headers)
			if err == nil {
				t.Fatal("Validate succeeded; want an error")
			}
			re := asError(t, err)
			if re.Code != tt.code || re.Path != tt.path || !strings.Contains(re.Message, tt.contains) || re.Line != tt.line {
				t.Errorf("got code=%s path=%q line=%d message=%q\nwant code=%s path=%q line=%d message containing %q",
					re.Code, re.Path, re.Line, re.Message, tt.code, tt.path, tt.line, tt.contains)
			}
		})
	}
}

func TestValidateRejectsNonObjects(t *testing.T) {
	for _, raw := range []string{"", "null", "[]", `"recipe"`, "42", "{", `{"version":}`} {
		_, err := Validate([]byte(raw), nil)
		re := asError(t, err)
		if re.Code != CodeInvalidRecipe || !strings.Contains(re.Message, "must be a JSON object") {
			t.Errorf("Validate(%q) = %+v", raw, re)
		}
	}
}

func TestErrorDetailFields(t *testing.T) {
	doc := demoDoc(t)
	docBindings(doc)["cases"] = "Qty"
	_, err := Validate(marshal(t, doc), demoHeaders)
	if re := asError(t, err); re.Header != "Qty" {
		t.Errorf("unknown_header error has Header %q; want %q", re.Header, "Qty")
	}

	doc = demoDoc(t)
	doc["instructions"].([]any)[1] = "  add the units up "
	_, err = Validate(marshal(t, doc), nil)
	if re := asError(t, err); re.Instruction != "add the units up" {
		t.Errorf("unknown_instruction error has Instruction %q", re.Instruction)
	}
}

func TestFromInstructionsBuildsTheDemoRecipe(t *testing.T) {
	got, err := FromInstructions(defaultInstructions, json.RawMessage(demoBindings), demoHeaders)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Validate(demo.Recipe, demoHeaders)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FromInstructions = %+v\nwant %+v", got, want)
	}
}

func TestFromInstructionsResultAlwaysValidates(t *testing.T) {
	for _, lines := range [][]string{
		defaultInstructions,
		{"", "  Strip ITEM- from sku.  ", "", "multiply cases by pack size", "show rejected rows last"},
		{"reject duplicate SKUs"},
		{"strip A from SKU", "strip B from SKU", "strip C from SKU"},
	} {
		r, err := FromInstructions(lines, json.RawMessage(demoBindings), nil)
		if err != nil {
			t.Fatalf("FromInstructions(%q): %v", lines, err)
		}
		again, err := Validate(marshal(t, r), nil)
		if err != nil {
			t.Fatalf("recipe from %q does not validate: %v", lines, err)
		}
		if !reflect.DeepEqual(r, again) {
			t.Errorf("recipe from %q changed when revalidated:\n%+v\n%+v", lines, r, again)
		}
	}
}

func TestQuotedPrefixMeansTheSameStep(t *testing.T) {
	r, err := FromInstructions([]string{`strip "SKU-" from SKU`, "reject duplicate SKUs"}, json.RawMessage(demoBindings), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Steps[0] != grammar.StripPrefix("SKU-") || r.Instructions[0] != `strip "SKU-" from SKU` {
		t.Errorf("recipe = %+v", r)
	}
	if _, err := Validate(marshal(t, r), nil); err != nil {
		t.Errorf("a recipe with a quoted instruction does not validate: %v", err)
	}
	// An unbalanced quote is an ordinary prefix character.
	doc := demoDoc(t)
	docStep(doc, 0)["prefix"] = `"SKU-`
	doc["instructions"].([]any)[0] = `strip "SKU- from SKU`
	if _, err := Validate(marshal(t, doc), nil); err != nil {
		t.Errorf("unbalanced quote rejected: %v", err)
	}
}

func TestFromInstructionsKeepsLinesAsTyped(t *testing.T) {
	r, err := FromInstructions([]string{"", "  Strip SKU- from sku.  ", "MULTIPLY cases by pack size"},
		json.RawMessage(demoBindings), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Strip SKU- from sku.", "MULTIPLY cases by pack size"}
	if !reflect.DeepEqual(r.Instructions, want) {
		t.Errorf("instructions = %q; want %q", r.Instructions, want)
	}
	if !reflect.DeepEqual(r.Steps, []grammar.Step{grammar.StripPrefix("SKU-"), grammar.Multiply()}) {
		t.Errorf("steps = %+v", r.Steps)
	}
}

func TestFromInstructionsErrors(t *testing.T) {
	var seventeen []string
	for range MaxInstructions + 1 {
		seventeen = append(seventeen, "strip X- from SKU")
	}
	tests := []struct {
		name     string
		lines    []string
		bindings string
		headers  []string
		code     string
		line     int
		text     string
		contains string
	}{
		{"unknown line", []string{"strip SKU- from SKU", "", "sum the units"}, demoBindings, nil,
			CodeUnknownInstruction, 3, "sum the units", `Line 3: "sum the units" is not a supported instruction`},
		{"no instructions", nil, demoBindings, nil,
			CodeInvalidInstruction, 0, "", "Enter at least one instruction"},
		{"only empty lines", []string{"", "   "}, demoBindings, nil,
			CodeInvalidInstruction, 0, "", "Enter at least one instruction"},
		{"line too long", []string{"strip SKU- from SKU", strings.Repeat("y", 201)}, demoBindings, nil,
			CodeInvalidInstruction, 2, strings.Repeat("y", 201), "longer than 200"},
		{"too many instructions", seventeen, demoBindings, nil,
			CodeInvalidInstruction, 17, "strip X- from SKU", "at most 16 instructions"},
		{"prefix outside the allowed characters", []string{"strip SKU\u200b- from SKU"}, demoBindings, nil,
			CodeInvalidInstruction, 1, "strip SKU\u200b- from SKU", "the prefix in"},
		{"empty quoted prefix", []string{`strip "" from SKU`}, demoBindings, nil,
			CodeInvalidInstruction, 1, `strip "" from SKU`, "the prefix in"},
		{"prefix too long", []string{"strip " + strings.Repeat("P", 33) + " from SKU"}, demoBindings, nil,
			CodeInvalidInstruction, 1, "strip " + strings.Repeat("P", 33) + " from SKU", "1 to 32 printable characters"},
		{"repeated instruction", []string{"multiply cases by units per case", "", "multiply cases by pack size"},
			demoBindings, nil, CodeInvalidInstruction, 3, "multiply cases by pack size", "repeats line 1"},
		{"order not last", []string{"show rejected rows first", "reject duplicate SKUs"}, demoBindings, nil,
			CodeInvalidInstruction, 1, "show rejected rows first", "must be the last instruction"},
		{"two order lines", []string{"show rejected rows first", "show rejected rows last"}, demoBindings, nil,
			CodeInvalidInstruction, 2, "show rejected rows last", "can be used only once"},
		{"bindings missing", defaultInstructions, "", nil,
			CodeInvalidBindings, 0, "", `has no "bindings"`},
		{"bindings incomplete", defaultInstructions, `{"sku":"Item Code","cases":"Cases"}`, nil,
			CodeInvalidBindings, 0, "", `"units_per_case" is missing`},
		{"binding not in the file", defaultInstructions, `{"sku":"SKU","cases":"Cases","units_per_case":"Pack Size"}`,
			demoHeaders, CodeUnknownHeader, 0, "", `"SKU", which is not a header`},
		{"binding to a header that two columns share", defaultInstructions, demoBindings,
			[]string{"Item Code", "Cases", "Pack Size", "Cases"}, CodeUnknownHeader, 0, "",
			`"cases" names "Cases", which heads more than one column (columns 2 and 4)`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := FromInstructions(tt.lines, json.RawMessage(tt.bindings), tt.headers)
			if err == nil {
				t.Fatal("FromInstructions succeeded; want an error")
			}
			re := asError(t, err)
			if re.Code != tt.code || re.Line != tt.line || re.Instruction != tt.text || !strings.Contains(re.Message, tt.contains) {
				t.Errorf("got code=%s line=%d instruction=%q message=%q\nwant code=%s line=%d instruction=%q message containing %q",
					re.Code, re.Line, re.Instruction, re.Message, tt.code, tt.line, tt.text, tt.contains)
			}
		})
	}
}

func TestCheckStepsRejectsStrayFields(t *testing.T) {
	// Steps built in code (e.g. from an AI plan) must not carry fields of
	// another op either.
	s := grammar.Multiply()
	s.Field = "sku"
	err := CheckSteps([]grammar.Step{s})
	var se *StepError
	if !errors.As(err, &se) || se.Kind != KindValue || !strings.Contains(se.Message, "does not use") {
		t.Errorf("CheckSteps = %v; want a KindValue error about unused fields", err)
	}
	err = CheckSteps([]grammar.Step{{Op: "explode"}})
	if !errors.As(err, &se) || se.Kind != KindValue || se.Path != "steps[0].op" {
		t.Errorf("CheckSteps(unknown op) = %v", err)
	}
}

func TestDecodeStepIsStrict(t *testing.T) {
	got, err := DecodeStep(json.RawMessage(` {"rejected":"last","op":"order"} `), 0)
	if err != nil || got != grammar.Order(grammar.RejectedLast) {
		t.Errorf("DecodeStep = %+v, %v", got, err)
	}
	for _, raw := range []string{
		`{"op":"order","rejected":"last","Rejected":"first"}`,
		`{"op":"order","rejected":null}`,
		`{"op":"order"}`,
		`["order"]`,
		`null`,
	} {
		if _, err := DecodeStep(json.RawMessage(raw), 0); err == nil {
			t.Errorf("DecodeStep(%s) succeeded; want an error", raw)
		}
	}
}

func TestCheckHeadersNeedsEachBindingToNameOneColumn(t *testing.T) {
	b := Bindings{SKU: "Item Code", Cases: "Qty", UnitsPerCase: "Pack"}
	if err := CheckHeaders(b, []string{"Item Code", "Qty", "Pack", "Qty "}); err != nil {
		t.Errorf("headers that differ by a space are different columns: %v", err)
	}
	err := CheckHeaders(b, []string{"Qty", "Item Code", "Pack", "Notes", "Qty"})
	re := asError(t, err)
	if re.Code != CodeUnknownHeader || re.Path != "bindings.cases" || re.Header != "Qty" ||
		!strings.Contains(re.Message, "columns 1 and 5") || !strings.Contains(re.Message, "rename one of them") {
		t.Errorf("CheckHeaders = %+v", re)
	}
	// Columns nobody binds may repeat their names.
	if err := CheckHeaders(b, []string{"Item Code", "Qty", "Pack", "Notes", "Notes"}); err != nil {
		t.Errorf("an unbound repeated header was refused: %v", err)
	}
}
