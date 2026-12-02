// Command firstgoodfile runs the First Good File server.
//
// Usage:
//
//	firstgoodfile [serve]            start the server (the default)
//	firstgoodfile healthcheck [url]  check a running server's /healthz
//
// Environment:
//
//	PORT                   port to listen on (default 8080)
//	HOST                   address to listen on (default: all interfaces)
//	STATIC_DIR             directory of the built web app (default ../web/dist)
//	ANTHROPIC_API_KEY      together with FIRST_GOOD_FILE_MODEL, enables AI plans
//	FIRST_GOOD_FILE_MODEL  model used for AI plans
//	FIRST_GOOD_FILE_AI_PLANS_PER_HOUR
//	                       AI plans allowed per hour for all users together
//	                       (default 60; at most 2 run at once)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Nicod3mo/First-Good-File/server/internal/api"
	"github.com/Nicod3mo/First-Good-File/server/internal/planner"
)

const usage = `Usage:
  firstgoodfile [serve]            start the server (default)
  firstgoodfile healthcheck [url]  check /healthz of a running server
                                   (default http://127.0.0.1:$PORT, or $HOST when set)

Environment:
  PORT                   port to listen on (default 8080)
  HOST                   address to listen on (default: all interfaces;
                         127.0.0.1 keeps a local run private)
  STATIC_DIR             directory of the built web app (default ../web/dist)
  ANTHROPIC_API_KEY      with FIRST_GOOD_FILE_MODEL, enables AI plans
  FIRST_GOOD_FILE_MODEL  model used for AI plans
  FIRST_GOOD_FILE_AI_PLANS_PER_HOUR
                         AI plans allowed per hour for all users together
                         (default 60, at most 3600; at most 2 run at once)
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		if len(args) > 0 {
			fmt.Fprintf(stderr, "firstgoodfile: serve takes no arguments\n\n%s", usage)
			return 2
		}
		return serve(ctx, getenv, stderr)
	case "healthcheck":
		return healthcheck(args, getenv, stdout, stderr)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "firstgoodfile: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

type config struct {
	Host      string
	Port      int
	StaticDir string
	APIKey    string
	Model     string
	// AIPlansPerHour caps AI plans for all users together.
	AIPlansPerHour int
}

func loadConfig(getenv func(string) string) (config, error) {
	c := config{
		Host:      strings.Trim(strings.TrimSpace(getenv("HOST")), "[]"),
		Port:      8080,
		StaticDir: "../web/dist",
		APIKey:    strings.TrimSpace(getenv("ANTHROPIC_API_KEY")),
		Model:     strings.TrimSpace(getenv("FIRST_GOOD_FILE_MODEL")),

		AIPlansPerHour: api.DefaultAIPlansPerHour,
	}
	if p := strings.TrimSpace(getenv("PORT")); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return config{}, fmt.Errorf("PORT must be a number from 1 to 65535, got %q", p)
		}
		c.Port = n
	}
	if d := strings.TrimSpace(getenv("STATIC_DIR")); d != "" {
		c.StaticDir = d
	}
	if v := strings.TrimSpace(getenv("FIRST_GOOD_FILE_AI_PLANS_PER_HOUR")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > api.MaxAIPlansPerHour {
			return config{}, fmt.Errorf("FIRST_GOOD_FILE_AI_PLANS_PER_HOUR must be a whole number from 1 to %d, got %q",
				api.MaxAIPlansPerHour, v)
		}
		c.AIPlansPerHour = n
	}
	return c, nil
}

// localHost is the address a local health check should call: HOST when it
// names one interface, otherwise the loopback address.
func (c config) localHost() string {
	switch c.Host {
	case "", "0.0.0.0", "::":
		return "127.0.0.1"
	}
	return c.Host
}

// aiEnabled reports whether AI plans are configured: both the API key and
// the model must be set.
func (c config) aiEnabled() bool { return c.APIKey != "" && c.Model != "" }

func serve(ctx context.Context, getenv func(string) string, stderr io.Writer) int {
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	cfg, err := loadConfig(getenv)
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		return 2
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	if err != nil {
		logger.Error("cannot listen", "host", cfg.Host, "port", cfg.Port, "error", err)
		return 1
	}
	return serveOn(ctx, ln, cfg, logger)
}

// serveOn serves the app on ln until ctx is done, then shuts down gracefully.
func serveOn(ctx context.Context, ln net.Listener, cfg config, logger *slog.Logger) int {
	var pl api.Planner
	if cfg.aiEnabled() {
		pl = planner.NewAnthropic(cfg.APIKey, cfg.Model)
		logger.Info("AI plans enabled", "model", cfg.Model, "plans_per_hour", cfg.AIPlansPerHour,
			"at_once", api.MaxAIInFlight)
	} else {
		logger.Info("AI plans disabled; set ANTHROPIC_API_KEY and FIRST_GOOD_FILE_MODEL to enable them")
	}
	if _, err := os.Stat(filepath.Join(cfg.StaticDir, "index.html")); err != nil {
		logger.Warn("web app not found; serving the API only", "static_dir", cfg.StaticDir)
	}

	srv := &http.Server{
		Handler: api.New(api.Config{StaticDir: cfg.StaticDir, Planner: pl,
			AIPlansPerHour: cfg.AIPlansPerHour, Logger: logger}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      api.AITimeout + 30*time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	logger.Info("First Good File listening", "addr", ln.Addr().String(), "static_dir", cfg.StaticDir)

	select {
	case err := <-errc:
		logger.Error("server stopped", "error", err)
		return 1
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown failed", "error", err)
		return 1
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server stopped", "error", err)
		return 1
	}
	return 0
}

func healthcheck(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	var base string
	switch len(args) {
	case 0:
		cfg, err := loadConfig(getenv)
		if err != nil {
			fmt.Fprintln(stderr, "healthcheck:", err)
			return 2
		}
		base = "http://" + net.JoinHostPort(cfg.localHost(), strconv.Itoa(cfg.Port))
	case 1:
		base = strings.TrimRight(args[0], "/")
	default:
		fmt.Fprintf(stderr, "firstgoodfile: healthcheck takes at most one URL\n\n%s", usage)
		return 2
	}
	if err := checkHealth(base, 3*time.Second); err != nil {
		fmt.Fprintln(stderr, "healthcheck:", err)
		return 1
	}
	fmt.Fprintln(stdout, "healthcheck: ok")
	return 0
}

// checkHealth requires GET base/healthz to answer 200 {"status":"ok"}.
func checkHealth(base string, timeout time.Duration) error {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(base + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body); err != nil {
		return fmt.Errorf("%s/healthz answered HTTP %d without the expected JSON", base, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || body.Status != "ok" {
		return fmt.Errorf("%s/healthz answered HTTP %d with status %q", base, resp.StatusCode, body.Status)
	}
	return nil
}
