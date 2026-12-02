// Package api serves First Good File over net/http: the instruction grammar,
// recipe validation, the optional AI plan endpoint, the seeded demo and the
// static single-page app. Request bodies are small JSON documents of at most
// 64 KiB; the CSV itself never leaves the browser.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Nicod3mo/First-Good-File/server/internal/demo"
	"github.com/Nicod3mo/First-Good-File/server/internal/grammar"
	"github.com/Nicod3mo/First-Good-File/server/internal/planner"
	"github.com/Nicod3mo/First-Good-File/server/internal/recipe"
)

// MaxBodyBytes caps every request body.
const MaxBodyBytes = 64 << 10

// AITimeout bounds one AI plan request, retries included.
const AITimeout = 90 * time.Second

// Limits for the AI endpoint's request.
const (
	MaxAIInstructionChars = 1000
	MaxColumns            = 256
	MaxColumnChars        = 1000
)

// Planner turns a free-form instruction into a validated preview.
// *planner.Planner implements it.
type Planner interface {
	Plan(ctx context.Context, instruction string, columns []string) (planner.Preview, error)
}

// Config configures the handler.
type Config struct {
	StaticDir      string       // directory with the built web app (index.html); "" serves no app
	Planner        Planner      // nil disables the AI endpoint
	AIPlansPerHour int          // AI plans allowed per hour; 0 means DefaultAIPlansPerHour
	Logger         *slog.Logger // nil discards logs
}

type server struct {
	static  fs.FS
	planner Planner
	aiLimit *planLimiter
	log     *slog.Logger
}

// New returns the handler for the whole app.
func New(cfg Config) http.Handler {
	s := &server{planner: cfg.Planner, aiLimit: newPlanLimiter(cfg.AIPlansPerHour, time.Now), log: cfg.Logger}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if cfg.StaticDir != "" {
		s.static = os.DirFS(cfg.StaticDir)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", only(http.MethodGet, s.health))
	mux.HandleFunc("/api/capabilities", only(http.MethodGet, s.capabilities))
	mux.HandleFunc("/api/demo", only(http.MethodGet, s.demo))
	mux.HandleFunc("/api/instructions", only(http.MethodPost, s.instructions))
	mux.HandleFunc("/api/instructions/ai", only(http.MethodPost, s.aiPlan))
	mux.HandleFunc("/api/recipes/validate", only(http.MethodPost, s.validate))
	mux.HandleFunc("/api", apiNotFound)
	mux.HandleFunc("/api/", apiNotFound)
	mux.HandleFunc("/", s.app)

	// Reject cross-site browser POSTs (Sec-Fetch-Site / Origin checks), so a
	// foreign page cannot drive the API, in particular the paid AI endpoint.
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, &apiError{status: http.StatusForbidden, Code: "cross_origin",
			Message: "Cross-origin requests are not accepted."})
	}))
	return s.logged(s.recovered(secured(csrf.Handler(mux))))
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type capabilitiesResponse struct {
	Grammar       []grammar.Form `json:"grammar"`
	AI            bool           `json:"ai"`
	RecipeVersion string         `json:"recipe_version"`
}

func (s *server) capabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, capabilitiesResponse{
		Grammar:       grammar.Forms(),
		AI:            s.planner != nil,
		RecipeVersion: recipe.Version,
	})
}

type demoResponse struct {
	Filename string          `json:"filename"`
	CSV      string          `json:"csv"`
	Recipe   json.RawMessage `json:"recipe"`
}

func (s *server) demo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, demoResponse{Filename: demo.Filename, CSV: demo.CSV, Recipe: demo.Recipe})
}

type recipeResponse struct {
	Recipe recipe.Recipe `json:"recipe"`
}

type instructionsRequest struct {
	Instructions []string        `json:"instructions"`
	Bindings     json.RawMessage `json:"bindings"`
	Headers      []string        `json:"headers"`
}

func (s *server) instructions(w http.ResponseWriter, r *http.Request) {
	var req instructionsRequest
	if e := readJSON(w, r, &req); e != nil {
		writeError(w, e)
		return
	}
	rec, err := recipe.FromInstructions(splitLines(req.Instructions), req.Bindings, req.Headers)
	if err != nil {
		writeError(w, s.fromRecipeError(err))
		return
	}
	writeJSON(w, http.StatusOK, recipeResponse{Recipe: rec})
}

type validateRequest struct {
	Recipe  json.RawMessage `json:"recipe"`
	Headers []string        `json:"headers"`
}

func (s *server) validate(w http.ResponseWriter, r *http.Request) {
	var req validateRequest
	if e := readJSON(w, r, &req); e != nil {
		writeError(w, e)
		return
	}
	if t := bytes.TrimSpace(req.Recipe); len(t) == 0 || string(t) == "null" {
		writeError(w, &apiError{status: http.StatusUnprocessableEntity, Code: recipe.CodeInvalidRecipe,
			Message: `The request has no recipe; send {"recipe": {...}, "headers": [...]}.`})
		return
	}
	rec, err := recipe.Validate(req.Recipe, req.Headers)
	if err != nil {
		writeError(w, s.fromRecipeError(err))
		return
	}
	writeJSON(w, http.StatusOK, recipeResponse{Recipe: rec})
}

type aiRequest struct {
	Instruction string   `json:"instruction"`
	Columns     []string `json:"columns"`
}

type previewResponse struct {
	Preview planner.Preview `json:"preview"`
}

func (s *server) aiPlan(w http.ResponseWriter, r *http.Request) {
	if s.planner == nil {
		writeError(w, &apiError{status: http.StatusNotFound, Code: "ai_disabled",
			Message: "Free-form instructions are not enabled on this server. " +
				"Use the instruction bar with the supported forms.",
			Supported: grammar.Forms()})
		return
	}
	var req aiRequest
	if e := readJSON(w, r, &req); e != nil {
		writeError(w, e)
		return
	}
	instruction := strings.TrimSpace(req.Instruction)
	if msg := checkAIRequest(instruction, req.Columns); msg != "" {
		writeError(w, &apiError{status: http.StatusUnprocessableEntity, Code: "invalid_request", Message: msg})
		return
	}
	release, why, wait := s.aiLimit.acquire()
	switch why {
	case limitBusy:
		writeLimited(w, wait, "ai_busy",
			"Other AI plans are being made on this server right now. Try again in a few seconds.")
		return
	case limitRate:
		s.log.Warn("AI plan limit reached", "plans_per_hour", s.aiLimit.perHour)
		writeLimited(w, wait, "ai_rate_limited", fmt.Sprintf(
			"This server makes at most %s per hour, and that limit is reached. "+
				"Try again in %s, or use the instruction bar.", plural(s.aiLimit.perHour, "AI plan"), waitText(wait)))
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), AITimeout)
	defer cancel()
	preview, err := s.planner.Plan(ctx, instruction, req.Columns)
	if err != nil {
		var planErr *planner.PlanError
		var upErr *planner.UpstreamError
		switch {
		case errors.As(err, &planErr):
			writeError(w, &apiError{status: http.StatusUnprocessableEntity, Code: "ai_invalid_plan",
				Message: planErr.Message, Supported: grammar.Forms()})
		case errors.As(err, &upErr):
			if r.Context().Err() != nil {
				s.log.Info("AI plan cancelled by the client")
			} else {
				s.log.Warn("AI plan request failed", "error", err)
			}
			writeError(w, &apiError{status: http.StatusBadGateway, Code: "ai_unavailable", Message: upErr.Message})
		default:
			s.log.Error("AI plan failed", "error", err)
			writeError(w, errInternal())
		}
		return
	}
	writeJSON(w, http.StatusOK, previewResponse{Preview: preview})
}

func checkAIRequest(instruction string, columns []string) string {
	switch {
	case instruction == "":
		return "Describe what you want done in the instruction."
	case utf8.RuneCountInString(instruction) > MaxAIInstructionChars:
		return fmt.Sprintf("The instruction is longer than %d characters.", MaxAIInstructionChars)
	case len(columns) > MaxColumns:
		return fmt.Sprintf("Send at most %d column names.", MaxColumns)
	}
	for i, c := range columns {
		if utf8.RuneCountInString(c) > MaxColumnChars {
			return fmt.Sprintf("Column %d is longer than %d characters.", i+1, MaxColumnChars)
		}
	}
	return ""
}

func apiNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, &apiError{status: http.StatusNotFound, Code: "not_found",
		Message: fmt.Sprintf("There is no API endpoint at %s.", r.URL.Path)})
}

// splitLines accepts the instruction bar line by line or as one text block,
// so line numbers in errors always match what the analyst sees.
func splitLines(in []string) []string {
	var out []string
	for _, s := range in {
		out = append(out, strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")...)
	}
	return out
}

// only restricts a handler to one method (GET also allows HEAD).
func only(method string, h http.HandlerFunc) http.HandlerFunc {
	allow := method
	if method == http.MethodGet {
		allow = "GET, HEAD"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == method || (method == http.MethodGet && r.Method == http.MethodHead) {
			h(w, r)
			return
		}
		w.Header().Set("Allow", allow)
		writeError(w, &apiError{status: http.StatusMethodNotAllowed, Code: "method_not_allowed",
			Message: fmt.Sprintf("%s is not supported on %s; use %s.", r.Method, r.URL.Path, method)})
	}
}

// Errors.

type apiError struct {
	status      int
	Code        string         `json:"code"`
	Message     string         `json:"message"`
	Line        int            `json:"line,omitempty"`
	Instruction string         `json:"instruction,omitempty"`
	Path        string         `json:"path,omitempty"`
	Header      string         `json:"header,omitempty"`
	Supported   []grammar.Form `json:"supported,omitempty"`
}

func errInternal() *apiError {
	return &apiError{status: http.StatusInternalServerError, Code: "internal", Message: "Something went wrong on the server."}
}

func (s *server) fromRecipeError(err error) *apiError {
	var re *recipe.Error
	if !errors.As(err, &re) {
		s.log.Error("unexpected validation failure", "error", err)
		return errInternal()
	}
	e := &apiError{status: http.StatusUnprocessableEntity, Code: re.Code, Message: re.Message,
		Line: re.Line, Instruction: re.Instruction, Path: re.Path, Header: re.Header}
	if re.Code == recipe.CodeUnknownInstruction || re.Code == recipe.CodeInvalidInstruction {
		e.Supported = grammar.Forms()
	}
	return e
}

func writeError(w http.ResponseWriter, e *apiError) {
	writeJSON(w, e.status, struct {
		Error *apiError `json:"error"`
	}{e})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		buf.Reset()
		buf.WriteString(`{"error":{"code":"internal","message":"Could not encode the response."}}` + "\n")
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// readJSON reads a JSON object of at most MaxBodyBytes into dst, rejecting
// unknown fields and trailing data.
func readJSON(w http.ResponseWriter, r *http.Request, dst any) *apiError {
	tooLarge := &apiError{status: http.StatusRequestEntityTooLarge, Code: "too_large",
		Message: fmt.Sprintf("The request body is larger than %d KiB.", MaxBodyBytes>>10)}
	if r.ContentLength > MaxBodyBytes {
		return tooLarge
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return tooLarge
		}
		return badJSON("The request body could not be read.")
	}
	t := bytes.TrimSpace(body)
	if len(t) == 0 || t[0] != '{' {
		return badJSON("The request body must be a JSON object.")
	}
	dec := json.NewDecoder(bytes.NewReader(t))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return badJSON("The request body is not valid: " + jsonProblem(err))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return badJSON("The request body must hold a single JSON object.")
	}
	return nil
}

func badJSON(msg string) *apiError {
	return &apiError{status: http.StatusBadRequest, Code: "invalid_json", Message: msg}
}

func jsonProblem(err error) string {
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return fmt.Sprintf("malformed JSON at byte %d.", syntax.Offset)
	case errors.As(err, &typ) && typ.Field != "":
		want := typ.Type.String()
		switch want {
		case "string":
			want = "text"
		case "[]string":
			want = "a list of text values"
		}
		return fmt.Sprintf("%q must be %s.", typ.Field, want)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "the JSON ends too early."
	}
	return strings.TrimPrefix(err.Error(), "json: ") + "."
}

// Static app.

const notBuilt = "The web app is not built: STATIC_DIR has no index.html. " +
	"Build web/ (npm run build) or point STATIC_DIR at the build. The API is under /api/.\n"

// contentTypes is set explicitly so module scripts and WebAssembly are served
// correctly everywhere (the OS MIME table can differ, and nosniff is on).
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".map":         "application/json",
	".wasm":        "application/wasm",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".ico":         "image/x-icon",
	".txt":         "text/plain; charset=utf-8",
	".csv":         "text/csv; charset=utf-8",
	".webmanifest": "application/manifest+json",
	".woff2":       "font/woff2",
}

// app serves files from STATIC_DIR and falls back to index.html for app
// routes (paths without a file extension).
func (s *server) app(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, &apiError{status: http.StatusMethodNotAllowed, Code: "method_not_allowed",
			Message: fmt.Sprintf("%s is not supported on %s; use GET.", r.Method, r.URL.Path)})
		return
	}
	if name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/"); name != "" {
		if s.serveFile(w, r, name) {
			return
		}
		if path.Ext(name) != "" {
			http.Error(w, "404 page not found", http.StatusNotFound)
			return
		}
	}
	if !s.serveFile(w, r, "index.html") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, notBuilt)
	}
}

// serveFile serves name from STATIC_DIR when it is a regular file.
func (s *server) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	if s.static == nil {
		return false
	}
	info, err := fs.Stat(s.static, name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if ct, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
		w.Header().Set("Content-Type", ct)
	}
	switch {
	case name == "index.html":
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasPrefix(name, "assets/"):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, s.static, name)
	return true
}

// Middleware.

// ContentSecurityPolicy lets pages load scripts, styles, images and data
// from this server only. 'wasm-unsafe-eval' lets the engine's WebAssembly
// compile; nothing else may evaluate code, frame the app or submit forms.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; " +
	"img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; " +
	"form-action 'none'; object-src 'none'"

// secured sets the security headers, and no-store on the API and health.
// Strict-Transport-Security is sent only over HTTPS: when the server
// terminates TLS itself, or when a proxy in front says the client used
// HTTPS (X-Forwarded-Proto). Browsers ignore it over plain HTTP anyway.
func secured(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
		if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if p := r.URL.Path; p == "/api" || strings.HasPrefix(p, "/api/") || p == "/healthz" {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) recovered(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic while serving request", "path", r.URL.Path, "panic", fmt.Sprint(v))
				writeError(w, errInternal())
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		level := slog.LevelInfo
		if r.URL.Path == "/healthz" {
			level = slog.LevelDebug
		}
		s.log.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path,
			"status", sw.status, "duration", time.Since(start).Round(time.Microsecond))
	})
}
