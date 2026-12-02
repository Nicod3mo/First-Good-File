package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/Nicod3mo/First-Good-File/server/internal/demo"
	"github.com/Nicod3mo/First-Good-File/server/internal/grammar"
	"github.com/Nicod3mo/First-Good-File/server/internal/planner"
	"github.com/Nicod3mo/First-Good-File/server/internal/recipe"
)

const (
	demoBindings        = `{"sku":"Item Code","cases":"Cases","units_per_case":"Pack Size"}`
	demoHeaders         = `["Item Code","Description","Cases","Pack Size","Warehouse"]`
	defaultInstructions = `["strip SKU- from SKU","multiply cases by units per case","reject duplicate SKUs","show rejected rows first"]`
)

type errBody struct {
	Error struct {
		Code        string         `json:"code"`
		Message     string         `json:"message"`
		Line        int            `json:"line"`
		Instruction string         `json:"instruction"`
		Path        string         `json:"path"`
		Header      string         `json:"header"`
		Supported   []grammar.Form `json:"supported"`
	} `json:"error"`
}

// do sends one request; header holds name/value pairs.
func do(t *testing.T, h http.Handler, method, target, body string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("response is not the expected JSON: %v\n%s", err, rec.Body)
	}
	return v
}

func fieldNames(t *testing.T, raw []byte) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, raw)
	}
	var k []string
	for key := range m {
		k = append(k, key)
	}
	slices.Sort(k)
	return k
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d; want %d\n%s", rec.Code, status, rec.Body)
	}
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) errBody {
	t.Helper()
	wantStatus(t, rec, status)
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if got := fieldNames(t, rec.Body.Bytes()); !slices.Equal(got, []string{"error"}) {
		t.Errorf("error response fields = %q; want only error", got)
	}
	e := decode[errBody](t, rec)
	if e.Error.Code != code {
		t.Errorf("code = %q; want %q (%s)", e.Error.Code, code, e.Error.Message)
	}
	if e.Error.Message == "" {
		t.Error("error has no message")
	}
	return e
}

func compact(t *testing.T, raw []byte) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// fakeSender stands in for the Messages API.
type fakeSender struct {
	reply string // text of the model's answer
	err   error
	calls int
}

func (f *fakeSender) New(_ context.Context, _ anthropic.MessageNewParams, _ ...option.RequestOption) (*anthropic.Message, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	raw, _ := json.Marshal(map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": "test-model",
		"content":     []any{map[string]any{"type": "text", "text": f.reply}},
		"stop_reason": "end_turn", "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
	})
	var m anthropic.Message
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

const demoPlan = `{"steps":[{"op":"strip_prefix","field":"sku","prefix":"SKU-"},` +
	`{"op":"multiply","left":"cases","right":"units_per_case","into":"units"},` +
	`{"op":"reject_duplicates","field":"sku"},{"op":"order","rejected":"first"}]}`

func TestHealth(t *testing.T) {
	h := New(Config{})
	rec := do(t, h, http.MethodGet, "/healthz", "")
	wantStatus(t, rec, http.StatusOK)
	if got := rec.Body.String(); got != "{\"status\":\"ok\"}\n" {
		t.Errorf("body = %q", got)
	}
	for name, want := range map[string]string{
		"Content-Type":           "application/json; charset=utf-8",
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "no-store",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q; want %q", name, got, want)
		}
	}
	wantStatus(t, do(t, h, http.MethodHead, "/healthz", ""), http.StatusOK)
}

func TestCapabilities(t *testing.T) {
	tests := []struct {
		name    string
		planner Planner
		ai      bool
	}{
		{"AI disabled", nil, false},
		{"AI enabled", planner.New(&fakeSender{}, "test-model"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, New(Config{Planner: tt.planner}), http.MethodGet, "/api/capabilities", "")
			wantStatus(t, rec, http.StatusOK)
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q; want no-store", got)
			}
			if got := fieldNames(t, rec.Body.Bytes()); !slices.Equal(got, []string{"ai", "grammar", "recipe_version"}) {
				t.Errorf("fields = %q", got)
			}
			caps := decode[capabilitiesResponse](t, rec)
			if caps.AI != tt.ai || caps.RecipeVersion != "first-good-file.recipe.v1" {
				t.Errorf("ai = %v, recipe_version = %q", caps.AI, caps.RecipeVersion)
			}
			if !reflect.DeepEqual(caps.Grammar, grammar.Forms()) {
				t.Errorf("grammar = %+v", caps.Grammar)
			}
			if f := caps.Grammar[0]; f.Form != "strip <prefix> from SKU" || f.Example != "strip SKU- from SKU" {
				t.Errorf("first form = %+v", f)
			}
		})
	}
}

func TestDemo(t *testing.T) {
	rec := do(t, New(Config{}), http.MethodGet, "/api/demo", "")
	wantStatus(t, rec, http.StatusOK)
	if got := fieldNames(t, rec.Body.Bytes()); !slices.Equal(got, []string{"csv", "filename", "recipe"}) {
		t.Errorf("fields = %q", got)
	}
	got := decode[struct {
		Filename string          `json:"filename"`
		CSV      string          `json:"csv"`
		Recipe   json.RawMessage `json:"recipe"`
	}](t, rec)
	if got.Filename != "stock.csv" || got.CSV != demo.CSV {
		t.Errorf("filename = %q, csv = %q", got.Filename, got.CSV)
	}
	if strings.Count(got.CSV, "\n") != 7 || !strings.HasPrefix(got.CSV, "Item Code,Description,Cases,Pack Size,Warehouse\n") {
		t.Errorf("csv is not the six-row demo:\n%s", got.CSV)
	}
	if compact(t, got.Recipe) != compact(t, demo.Recipe) {
		t.Errorf("recipe = %s", got.Recipe)
	}
}

func TestInstructionsBuildTheDemoRecipe(t *testing.T) {
	body := `{"instructions":` + defaultInstructions + `,"bindings":` + demoBindings + `,"headers":` + demoHeaders + `}`
	rec := do(t, New(Config{}), http.MethodPost, "/api/instructions", body)
	wantStatus(t, rec, http.StatusOK)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	got := decode[struct {
		Recipe json.RawMessage `json:"recipe"`
	}](t, rec)
	if compact(t, got.Recipe) != compact(t, demo.Recipe) {
		t.Errorf("recipe = %s\nwant %s", got.Recipe, demo.Recipe)
	}
}

func TestInstructionsAcceptOneTextBlock(t *testing.T) {
	h := New(Config{})
	body := `{"instructions":["strip SKU- from SKU\nMultiply cases by pack size.\r\n\nreject duplicate SKUs\nshow rejected rows first"],` +
		`"bindings":` + demoBindings + `}`
	rec := do(t, h, http.MethodPost, "/api/instructions", body)
	wantStatus(t, rec, http.StatusOK)
	got := decode[struct {
		Recipe recipe.Recipe `json:"recipe"`
	}](t, rec)
	if len(got.Recipe.Steps) != 4 || got.Recipe.Instructions[1] != "Multiply cases by pack size." {
		t.Errorf("recipe = %+v", got.Recipe)
	}

	body = `{"instructions":["strip SKU- from SKU\n\nfrobnicate"],"bindings":` + demoBindings + `}`
	e := wantError(t, do(t, h, http.MethodPost, "/api/instructions", body), http.StatusUnprocessableEntity, "unknown_instruction")
	if e.Error.Line != 3 {
		t.Errorf("line = %d; want 3", e.Error.Line)
	}
}

func TestInstructionsUnknownInstructionListsSupportedForms(t *testing.T) {
	body := `{"instructions":["strip SKU- from SKU","sum all the units"],"bindings":` + demoBindings + `}`
	e := wantError(t, do(t, New(Config{}), http.MethodPost, "/api/instructions", body),
		http.StatusUnprocessableEntity, "unknown_instruction")
	if e.Error.Line != 2 || e.Error.Instruction != "sum all the units" {
		t.Errorf("line = %d, instruction = %q", e.Error.Line, e.Error.Instruction)
	}
	if !reflect.DeepEqual(e.Error.Supported, grammar.Forms()) {
		t.Errorf("supported = %+v", e.Error.Supported)
	}
	for _, want := range []string{"Line 2", "not a supported instruction", "strip SKU- from SKU", "show rejected rows last"} {
		if !strings.Contains(e.Error.Message, want) {
			t.Errorf("message %q does not contain %q", e.Error.Message, want)
		}
	}
}

func TestInstructionsValidationErrors(t *testing.T) {
	tests := []struct {
		name, body, code string
		line             int
		path, header     string
		supported        bool
	}{
		{"order not last", `{"instructions":["show rejected rows first","reject duplicate SKUs"],"bindings":` + demoBindings + `}`,
			"invalid_instruction", 1, "", "", true},
		{"no instructions", `{"instructions":[],"bindings":` + demoBindings + `}`,
			"invalid_instruction", 0, "", "", true},
		{"instructions omitted", `{"bindings":` + demoBindings + `}`,
			"invalid_instruction", 0, "", "", true},
		{"bindings omitted", `{"instructions":` + defaultInstructions + `}`,
			"invalid_bindings", 0, "bindings", "", false},
		{"duplicate binding", `{"instructions":` + defaultInstructions +
			`,"bindings":{"sku":"Cases","cases":"Cases","units_per_case":"Pack Size"}}`,
			"invalid_bindings", 0, "bindings.cases", "", false},
		{"binding not in the file", `{"instructions":` + defaultInstructions +
			`,"bindings":{"sku":"Item Code","cases":"Qty","units_per_case":"Pack Size"},"headers":` + demoHeaders + `}`,
			"unknown_header", 0, "bindings.cases", "Qty", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := wantError(t, do(t, New(Config{}), http.MethodPost, "/api/instructions", tt.body),
				http.StatusUnprocessableEntity, tt.code)
			if e.Error.Line != tt.line || e.Error.Path != tt.path || e.Error.Header != tt.header ||
				(len(e.Error.Supported) > 0) != tt.supported {
				t.Errorf("got %+v", e.Error)
			}
		})
	}
}

func TestValidateRecipes(t *testing.T) {
	h := New(Config{})
	post := func(body string) *httptest.ResponseRecorder {
		return do(t, h, http.MethodPost, "/api/recipes/validate", body)
	}

	for _, body := range []string{
		`{"recipe":` + string(demo.Recipe) + `,"headers":` + demoHeaders + `}`,
		`{"recipe":` + string(demo.Recipe) + `}`,
		`{"recipe":` + string(demo.Recipe) + `,"headers":[]}`,
	} {
		rec := post(body)
		wantStatus(t, rec, http.StatusOK)
		got := decode[struct {
			Recipe json.RawMessage `json:"recipe"`
		}](t, rec)
		if compact(t, got.Recipe) != compact(t, demo.Recipe) {
			t.Errorf("normalized recipe = %s", got.Recipe)
		}
	}

	var doc map[string]any
	if err := json.Unmarshal(demo.Recipe, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "instructions")
	noInstructions, _ := json.Marshal(map[string]any{"recipe": doc})
	rec := post(string(noInstructions))
	wantStatus(t, rec, http.StatusOK)
	filled := decode[struct {
		Recipe recipe.Recipe `json:"recipe"`
	}](t, rec)
	if filled.Recipe.Instructions[3] != "show rejected rows first" {
		t.Errorf("instructions = %q", filled.Recipe.Instructions)
	}

	edited := strings.Replace(string(demo.Recipe), `"prefix": "SKU-"`, `"prefix": "ITEM-"`, 1)
	e := wantError(t, post(`{"recipe":`+edited+`}`), http.StatusUnprocessableEntity, "instructions_mismatch")
	if e.Error.Line != 1 || e.Error.Instruction != "strip SKU- from SKU" || e.Error.Path != "instructions[0]" {
		t.Errorf("mismatch error = %+v", e.Error)
	}

	v2 := strings.Replace(string(demo.Recipe), "recipe.v1", "recipe.v2", 1)
	e = wantError(t, post(`{"recipe":`+v2+`}`), http.StatusUnprocessableEntity, "invalid_recipe")
	if e.Error.Path != "version" {
		t.Errorf("path = %q", e.Error.Path)
	}

	e = wantError(t, post(`{"recipe":`+string(demo.Recipe)+`,"headers":["SKU","Qty","Size"]}`),
		http.StatusUnprocessableEntity, "unknown_header")
	if e.Error.Header != "Item Code" || e.Error.Path != "bindings.sku" {
		t.Errorf("unknown_header error = %+v", e.Error)
	}

	unknown := strings.Replace(string(demo.Recipe), `"reject duplicate SKUs"`, `"drop duplicates"`, 1)
	e = wantError(t, post(`{"recipe":`+unknown+`}`), http.StatusUnprocessableEntity, "unknown_instruction")
	if e.Error.Line != 3 || len(e.Error.Supported) != 4 {
		t.Errorf("unknown_instruction error = %+v", e.Error)
	}

	for _, body := range []string{`{}`, `{"recipe":null}`, `{"recipe":"recipe"}`, `{"recipe":[]}`} {
		wantError(t, post(body), http.StatusUnprocessableEntity, "invalid_recipe")
	}
}

func TestMalformedRequests(t *testing.T) {
	h := New(Config{})
	tests := []struct {
		target, body, contains string
	}{
		{"/api/instructions", "", "must be a JSON object"},
		{"/api/instructions", "[]", "must be a JSON object"},
		{"/api/instructions", "null", "must be a JSON object"},
		{"/api/instructions", `{"instructions": [}`, "malformed JSON"},
		{"/api/instructions", `{"instructions": ["a"`, "ends too early"},
		{"/api/instructions", `{"instructions":[],"rows":[["SKU-1001"]]}`, `unknown field "rows"`},
		{"/api/instructions", `{"instructions":"strip SKU- from SKU"}`, `"instructions" must be a list of text values`},
		{"/api/instructions", `{"instructions":[]} {"again":true}`, "single JSON object"},
		{"/api/recipes/validate", `{"recipe":{},"headers":"Item Code"}`, `"headers" must be a list of text values`},
		{"/api/recipes/validate", `{"recipe":{},"csv":"Item Code\nSKU-1"}`, `unknown field "csv"`},
	}
	for _, tt := range tests {
		e := wantError(t, do(t, h, http.MethodPost, tt.target, tt.body), http.StatusBadRequest, "invalid_json")
		if !strings.Contains(e.Error.Message, tt.contains) {
			t.Errorf("%s %q: message %q does not contain %q", tt.target, tt.body, e.Error.Message, tt.contains)
		}
	}
}

func TestBodyCap(t *testing.T) {
	h := New(Config{Planner: planner.New(&fakeSender{reply: demoPlan}, "m")})
	valid := `{"instructions":["reject duplicate SKUs"],"bindings":` + demoBindings + `}`
	atCap := valid + strings.Repeat(" ", MaxBodyBytes-len(valid))
	if len(atCap) != MaxBodyBytes {
		t.Fatalf("test body is %d bytes", len(atCap))
	}
	wantStatus(t, do(t, h, http.MethodPost, "/api/instructions", atCap), http.StatusOK)

	over := atCap + " "
	for _, target := range []string{"/api/instructions", "/api/recipes/validate", "/api/instructions/ai"} {
		wantError(t, do(t, h, http.MethodPost, target, over), http.StatusRequestEntityTooLarge, "too_large")

		// Without a Content-Length the cap still applies while reading.
		req := httptest.NewRequest(http.MethodPost, target, io.MultiReader(strings.NewReader(over)))
		req.ContentLength = -1
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		wantError(t, rec, http.StatusRequestEntityTooLarge, "too_large")
	}
}

func TestMethodNotAllowed(t *testing.T) {
	h := New(Config{})
	tests := []struct{ method, target, allow string }{
		{http.MethodGet, "/api/instructions", "POST"},
		{http.MethodGet, "/api/instructions/ai", "POST"},
		{http.MethodPut, "/api/recipes/validate", "POST"},
		{http.MethodPost, "/api/capabilities", "GET, HEAD"},
		{http.MethodDelete, "/api/demo", "GET, HEAD"},
		{http.MethodPost, "/healthz", "GET, HEAD"},
		{http.MethodDelete, "/", "GET, HEAD"},
	}
	for _, tt := range tests {
		rec := do(t, h, tt.method, tt.target, "")
		wantError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != tt.allow {
			t.Errorf("%s %s: Allow = %q; want %q", tt.method, tt.target, got, tt.allow)
		}
	}
	wantStatus(t, do(t, h, http.MethodHead, "/api/capabilities", ""), http.StatusOK)
}

func TestUnknownAPIPaths(t *testing.T) {
	h := New(Config{})
	for _, target := range []string{"/api", "/api/", "/api/nope", "/api/instructions/ai/extra", "/api/recipes"} {
		rec := do(t, h, http.MethodGet, target, "")
		wantError(t, rec, http.StatusNotFound, "not_found")
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q", target, got)
		}
	}
}

func TestAIDisabled(t *testing.T) {
	h := New(Config{})
	for _, body := range []string{`{"instruction":"reject duplicates","columns":["Item Code"]}`, `not json`} {
		e := wantError(t, do(t, h, http.MethodPost, "/api/instructions/ai", body), http.StatusNotFound, "ai_disabled")
		if len(e.Error.Supported) != 4 {
			t.Errorf("supported = %+v", e.Error.Supported)
		}
	}
	caps := decode[capabilitiesResponse](t, do(t, h, http.MethodGet, "/api/capabilities", ""))
	if caps.AI {
		t.Error("capabilities.ai = true with AI disabled")
	}
}

func TestAIEnabledReturnsAPreviewThatApplies(t *testing.T) {
	f := &fakeSender{reply: demoPlan}
	h := New(Config{Planner: planner.New(f, "test-model")})
	rec := do(t, h, http.MethodPost, "/api/instructions/ai",
		`{"instruction":"Drop SKU- from Item Code, add up units, reject duplicates, rejected first","columns":["Item Code","Cases","Pack Size"]}`)
	wantStatus(t, rec, http.StatusOK)
	if got := fieldNames(t, rec.Body.Bytes()); !slices.Equal(got, []string{"preview"}) {
		t.Fatalf("fields = %q", got)
	}
	got := decode[struct {
		Preview json.RawMessage `json:"preview"`
	}](t, rec)
	if fields := fieldNames(t, got.Preview); !slices.Equal(fields, []string{"instructions", "steps"}) {
		t.Fatalf("preview fields = %q", fields)
	}
	var preview planner.Preview
	if err := json.Unmarshal(got.Preview, &preview); err != nil {
		t.Fatal(err)
	}
	wantLines := []string{"strip SKU- from SKU", "multiply cases by units per case", "reject duplicate SKUs", "show rejected rows first"}
	if !slices.Equal(preview.Instructions, wantLines) || len(preview.Steps) != 4 || f.calls != 1 {
		t.Errorf("preview = %+v (calls %d)", preview, f.calls)
	}

	// Applying the preview through the grammar gives the same steps.
	lines, _ := json.Marshal(preview.Instructions)
	applied := do(t, h, http.MethodPost, "/api/instructions", `{"instructions":`+string(lines)+`,"bindings":`+demoBindings+`}`)
	wantStatus(t, applied, http.StatusOK)
	rec2 := decode[struct {
		Recipe recipe.Recipe `json:"recipe"`
	}](t, applied)
	if !reflect.DeepEqual(rec2.Recipe.Steps, preview.Steps) {
		t.Errorf("applied steps = %+v; preview steps = %+v", rec2.Recipe.Steps, preview.Steps)
	}
}

func TestAIErrors(t *testing.T) {
	tests := []struct {
		name   string
		sender *fakeSender
		body   string
		status int
		code   string
	}{
		{"plan breaks a rule", &fakeSender{reply: `{"steps":[{"op":"order","rejected":"first"},{"op":"reject_duplicates","field":"sku"}]}`},
			`{"instruction":"x"}`, http.StatusUnprocessableEntity, "ai_invalid_plan"},
		{"unsupported request", &fakeSender{reply: `{"steps":[],"reason":"Currency conversion is not supported."}`},
			`{"instruction":"convert prices to EUR"}`, http.StatusUnprocessableEntity, "ai_invalid_plan"},
		{"model API down", &fakeSender{err: errors.New("connection refused")},
			`{"instruction":"x"}`, http.StatusBadGateway, "ai_unavailable"},
		{"blank instruction", &fakeSender{}, `{"instruction":"   "}`, http.StatusUnprocessableEntity, "invalid_request"},
		{"instruction too long", &fakeSender{}, `{"instruction":"` + strings.Repeat("x", MaxAIInstructionChars+1) + `"}`,
			http.StatusUnprocessableEntity, "invalid_request"},
		{"too many columns", &fakeSender{}, `{"instruction":"x","columns":[` + strings.Repeat(`"c",`, MaxColumns) + `"c"]}`,
			http.StatusUnprocessableEntity, "invalid_request"},
		{"column too long", &fakeSender{}, `{"instruction":"x","columns":["` + strings.Repeat("c", MaxColumnChars+1) + `"]}`,
			http.StatusUnprocessableEntity, "invalid_request"},
		{"rows are refused", &fakeSender{}, `{"instruction":"x","columns":["Item Code"],"rows":[["SKU-1001"]]}`,
			http.StatusBadRequest, "invalid_json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := New(Config{Planner: planner.New(tt.sender, "m")})
			e := wantError(t, do(t, h, http.MethodPost, "/api/instructions/ai", tt.body), tt.status, tt.code)
			if tt.code == "ai_invalid_plan" && len(e.Error.Supported) != 4 {
				t.Errorf("supported = %+v", e.Error.Supported)
			}
			if tt.status != http.StatusBadGateway && tt.code != "ai_invalid_plan" && tt.sender.calls != 0 {
				t.Errorf("the model was called %d times for a rejected request", tt.sender.calls)
			}
		})
	}
}

func TestCrossOriginPostsAreRejected(t *testing.T) {
	h := New(Config{})
	body := `{"instructions":["reject duplicate SKUs"],"bindings":` + demoBindings + `}`
	rec := do(t, h, http.MethodPost, "/api/instructions", body, "Sec-Fetch-Site", "cross-site")
	wantError(t, rec, http.StatusForbidden, "cross_origin")
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("403 response lacks nosniff")
	}
	wantError(t, do(t, h, http.MethodPost, "/api/instructions", body, "Origin", "https://elsewhere.example"),
		http.StatusForbidden, "cross_origin")

	wantStatus(t, do(t, h, http.MethodPost, "/api/instructions", body, "Sec-Fetch-Site", "same-origin"), http.StatusOK)
	wantStatus(t, do(t, h, http.MethodPost, "/api/instructions", body), http.StatusOK) // curl and other non-browser clients
	wantStatus(t, do(t, h, http.MethodGet, "/api/capabilities", "", "Sec-Fetch-Site", "cross-site"), http.StatusOK)
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStaticApp(t *testing.T) {
	root := t.TempDir()
	dist := filepath.Join(root, "dist")
	const index = "<!doctype html><title>First Good File</title><div id=root></div>"
	writeFile(t, filepath.Join(dist, "index.html"), index)
	writeFile(t, filepath.Join(dist, "assets", "index-abc123.js"), "console.log('app')")
	writeFile(t, filepath.Join(dist, "assets", "engine_bg-def456.wasm"), "\x00asm\x01\x00\x00\x00")
	writeFile(t, filepath.Join(dist, "favicon.svg"), "<svg xmlns='http://www.w3.org/2000/svg'/>")
	writeFile(t, filepath.Join(root, "secret.txt"), "top secret")
	h := New(Config{StaticDir: dist})

	tests := []struct {
		target, body, contentType, cache string
	}{
		{"/", index, "text/html; charset=utf-8", "no-cache"},
		{"/review", index, "text/html; charset=utf-8", "no-cache"},
		{"/rows/7/edit", index, "text/html; charset=utf-8", "no-cache"},
		{"/assets", index, "text/html; charset=utf-8", "no-cache"}, // a directory is never listed
		{"/assets/index-abc123.js", "console.log('app')", "text/javascript; charset=utf-8", "public, max-age=31536000, immutable"},
		{"/assets/engine_bg-def456.wasm", "\x00asm\x01\x00\x00\x00", "application/wasm", "public, max-age=31536000, immutable"},
		{"/favicon.svg", "<svg xmlns='http://www.w3.org/2000/svg'/>", "image/svg+xml", ""},
	}
	for _, tt := range tests {
		rec := do(t, h, http.MethodGet, tt.target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != tt.body {
			t.Errorf("GET %s = %d %q; want 200 %q", tt.target, rec.Code, rec.Body, tt.body)
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != tt.contentType {
			t.Errorf("GET %s: Content-Type = %q; want %q", tt.target, got, tt.contentType)
		}
		if got := rec.Header().Get("Cache-Control"); got != tt.cache {
			t.Errorf("GET %s: Cache-Control = %q; want %q", tt.target, got, tt.cache)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("GET %s: missing security headers", tt.target)
		}
	}

	if rec := do(t, h, http.MethodGet, "/assets/missing.js", ""); rec.Code != http.StatusNotFound {
		t.Errorf("missing asset: status %d", rec.Code)
	}
	for _, target := range []string{"/../secret.txt", "/%2e%2e/secret.txt", "/assets/../../secret.txt"} {
		rec := do(t, h, http.MethodGet, target, "")
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "top secret") {
			t.Errorf("GET %s escaped the static directory: %d %q", target, rec.Code, rec.Body)
		}
	}
	if rec := do(t, h, http.MethodHead, "/", ""); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD / = %d with %d body bytes", rec.Code, rec.Body.Len())
	}
	wantStatus(t, do(t, h, http.MethodGet, "/api/capabilities", ""), http.StatusOK)
}

func TestStaticAppNotBuilt(t *testing.T) {
	for _, dir := range []string{"", filepath.Join(t.TempDir(), "missing")} {
		h := New(Config{StaticDir: dir})
		rec := do(t, h, http.MethodGet, "/", "")
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not built") {
			t.Errorf("StaticDir %q: GET / = %d %q", dir, rec.Code, rec.Body)
		}
		wantStatus(t, do(t, h, http.MethodGet, "/api/capabilities", ""), http.StatusOK)
	}
}

func TestPanicsBecomeJSONErrors(t *testing.T) {
	s := &server{log: slog.New(slog.DiscardHandler)}
	h := s.recovered(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	wantError(t, do(t, h, http.MethodGet, "/api/anything", ""), http.StatusInternalServerError, "internal")
}

// blockingSender holds every model request until release is closed.
type blockingSender struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingSender) New(ctx context.Context, params anthropic.MessageNewParams, _ ...option.RequestOption) (*anthropic.Message, error) {
	b.started <- struct{}{}
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return (&fakeSender{reply: demoPlan}).New(ctx, params)
}

func TestAIPlansRunAtMostTwoAtOnce(t *testing.T) {
	b := &blockingSender{started: make(chan struct{}, MaxAIInFlight), release: make(chan struct{})}
	h := New(Config{Planner: planner.New(b, "m")})
	body := `{"instruction":"reject duplicates"}`
	var wg sync.WaitGroup
	codes := make([]int, MaxAIInFlight)
	for i := range MaxAIInFlight {
		wg.Go(func() { codes[i] = do(t, h, http.MethodPost, "/api/instructions/ai", body).Code })
	}
	for range MaxAIInFlight {
		<-b.started
	}
	rec := do(t, h, http.MethodPost, "/api/instructions/ai", body)
	e := wantError(t, rec, http.StatusTooManyRequests, "ai_busy")
	if rec.Header().Get("Retry-After") != "5" || !strings.Contains(e.Error.Message, "Try again in a few seconds") {
		t.Errorf("busy answer: Retry-After %q, message %q", rec.Header().Get("Retry-After"), e.Error.Message)
	}
	close(b.release)
	wg.Wait()
	for i, code := range codes {
		if code != http.StatusOK {
			t.Errorf("plan %d: status %d", i+1, code)
		}
	}
	// Once the plans are done, the next one runs.
	wantStatus(t, do(t, h, http.MethodPost, "/api/instructions/ai", body), http.StatusOK)
}

func TestAIPlansPerHourAreLimited(t *testing.T) {
	f := &fakeSender{reply: demoPlan}
	h := New(Config{Planner: planner.New(f, "m"), AIPlansPerHour: 1})
	// A request refused before planning does not use up the allowance.
	wantError(t, do(t, h, http.MethodPost, "/api/instructions/ai", `{"instruction":"  "}`),
		http.StatusUnprocessableEntity, "invalid_request")
	body := `{"instruction":"reject duplicates"}`
	wantStatus(t, do(t, h, http.MethodPost, "/api/instructions/ai", body), http.StatusOK)

	rec := do(t, h, http.MethodPost, "/api/instructions/ai", body)
	e := wantError(t, rec, http.StatusTooManyRequests, "ai_rate_limited")
	if secs, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || secs < 3500 || secs > 3600 {
		t.Errorf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	for _, want := range []string{"at most 1 AI plan per hour", "Try again in 60 minutes", "instruction bar"} {
		if !strings.Contains(e.Error.Message, want) {
			t.Errorf("message %q does not say %q", e.Error.Message, want)
		}
	}
	if f.calls != 1 {
		t.Errorf("the model was called %d times; want 1", f.calls)
	}
}

func TestPlanLimiterRefillsAtTheHourlyPace(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	l := newPlanLimiter(60, func() time.Time { return now })
	for i := range maxAIBurst {
		release, why, _ := l.acquire()
		if why != limitNone {
			t.Fatalf("plan %d of the burst refused (%v)", i+1, why)
		}
		release()
	}
	if _, why, wait := l.acquire(); why != limitRate || wait != time.Minute {
		t.Fatalf("after the burst: %v, wait %v; want the rate limit and a minute", why, wait)
	}
	now = now.Add(30 * time.Second)
	if _, why, wait := l.acquire(); why != limitRate || wait != 30*time.Second {
		t.Fatalf("half a minute later: %v, wait %v", why, wait)
	}
	now = now.Add(30 * time.Second)
	release, why, _ := l.acquire()
	if why != limitNone {
		t.Fatalf("a minute later: %v", why)
	}
	release()

	// A long pause earns back the burst and no more.
	now = now.Add(24 * time.Hour)
	for i := range maxAIBurst {
		release, why, _ := l.acquire()
		if why != limitNone {
			t.Fatalf("plan %d after a pause refused (%v)", i+1, why)
		}
		release()
	}
	if _, why, _ := l.acquire(); why != limitRate {
		t.Fatalf("plan %d after a pause: %v; want the rate limit", maxAIBurst+1, why)
	}
}

func TestPlanLimiterCapsPlansInFlight(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	l := newPlanLimiter(DefaultAIPlansPerHour, func() time.Time { return now })
	first, _, _ := l.acquire()
	second, _, _ := l.acquire()
	if _, why, wait := l.acquire(); why != limitBusy || wait != busyRetry {
		t.Fatalf("third plan at once: %v, wait %v", why, wait)
	}
	first()
	first() // releasing twice frees one slot only
	third, why, _ := l.acquire()
	if why != limitNone {
		t.Fatalf("after a release: %v", why)
	}
	if _, why, _ := l.acquire(); why != limitBusy {
		t.Fatalf("a double release freed two slots (%v)", why)
	}
	second()
	third()
	// Three plans ran; the two refused as busy did not count.
	for i := range maxAIBurst - 3 {
		release, why, _ := l.acquire()
		if why != limitNone {
			t.Fatalf("plan %d refused (%v)", i+4, why)
		}
		release()
	}
	if _, why, _ := l.acquire(); why != limitRate {
		t.Fatalf("plan %d: %v; want the rate limit", maxAIBurst+1, why)
	}
}

func TestPlanLimiterSettings(t *testing.T) {
	now := func() time.Time { return time.Time{} }
	if l := newPlanLimiter(0, now); l.perHour != DefaultAIPlansPerHour {
		t.Errorf("0 per hour gives %d", l.perHour)
	}
	if l := newPlanLimiter(MaxAIPlansPerHour+1, now); l.perHour != MaxAIPlansPerHour {
		t.Errorf("too many per hour gives %d", l.perHour)
	}
	if l := newPlanLimiter(3, now); l.burst != 3 {
		t.Errorf("3 per hour allows a burst of %v", l.burst)
	}
	for wait, want := range map[time.Duration]string{
		time.Millisecond:         "1 second",
		30 * time.Second:         "30 seconds",
		59500 * time.Millisecond: "1 minute",
		61 * time.Second:         "2 minutes",
		time.Hour:                "60 minutes",
	} {
		if got := waitText(wait); got != want {
			t.Errorf("waitText(%v) = %q; want %q", wait, got, want)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := New(Config{})
	for _, target := range []string{"/", "/healthz", "/api/capabilities", "/api/nope"} {
		rec := do(t, h, http.MethodGet, target, "")
		if got := rec.Header().Get("Content-Security-Policy"); got != ContentSecurityPolicy {
			t.Errorf("%s: Content-Security-Policy = %q", target, got)
		}
		if got := rec.Header().Get("Strict-Transport-Security"); got != "" {
			t.Errorf("%s over HTTP: Strict-Transport-Security = %q", target, got)
		}
	}
	for _, want := range []string{"script-src 'self' 'wasm-unsafe-eval'", "frame-ancestors 'none'", "object-src 'none'"} {
		if !strings.Contains(ContentSecurityPolicy, want) {
			t.Errorf("the policy lacks %q", want)
		}
	}
	if strings.Contains(ContentSecurityPolicy, "unsafe-inline") || strings.Contains(ContentSecurityPolicy, "'unsafe-eval'") {
		t.Errorf("the policy allows inline code or eval: %s", ContentSecurityPolicy)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"TLS":              do(t, h, http.MethodGet, "https://fgf.example/healthz", ""),
		"HTTPS at a proxy": do(t, h, http.MethodGet, "/healthz", "", "X-Forwarded-Proto", "https"),
	} {
		if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
			t.Errorf("%s: Strict-Transport-Security = %q", name, got)
		}
	}
}

func TestBindingToARepeatedHeaderIsRefused(t *testing.T) {
	h := New(Config{})
	body := `{"instructions":["reject duplicate SKUs"],"bindings":` + demoBindings +
		`,"headers":["Item Code","Cases","Pack Size","Cases"]}`
	e := wantError(t, do(t, h, http.MethodPost, "/api/instructions", body), http.StatusUnprocessableEntity, "unknown_header")
	if e.Error.Header != "Cases" || !strings.Contains(e.Error.Message, "columns 2 and 4") {
		t.Errorf("error = %+v", e.Error)
	}
}
