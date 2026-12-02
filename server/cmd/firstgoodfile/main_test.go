package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Nicod3mo/First-Good-File/server/internal/api"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfigDefaults(t *testing.T) {
	c, err := loadConfig(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 8080 || c.StaticDir != "../web/dist" || c.aiEnabled() {
		t.Errorf("defaults = %+v (ai %v)", c, c.aiEnabled())
	}
}

func TestLoadConfigReadsEnvironment(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"PORT": " 9090 ", "STATIC_DIR": "/app/web"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 9090 || c.StaticDir != "/app/web" {
		t.Errorf("config = %+v", c)
	}
}

func TestHostSetting(t *testing.T) {
	tests := []struct{ host, listen, local string }{
		{"", "", "127.0.0.1"},
		{"0.0.0.0", "0.0.0.0", "127.0.0.1"},
		{"::", "::", "127.0.0.1"},
		{" 127.0.0.1 ", "127.0.0.1", "127.0.0.1"},
		{"[::1]", "::1", "::1"},
	}
	for _, tt := range tests {
		c, err := loadConfig(env(map[string]string{"HOST": tt.host}))
		if err != nil {
			t.Fatal(err)
		}
		if c.Host != tt.listen || c.localHost() != tt.local {
			t.Errorf("HOST=%q: listen host %q, health check host %q; want %q, %q", tt.host, c.Host, c.localHost(), tt.listen, tt.local)
		}
	}
}

func TestLoadConfigRejectsBadPorts(t *testing.T) {
	for _, p := range []string{"abc", "0", "65536", "-1", "80a", "8080.0"} {
		if _, err := loadConfig(env(map[string]string{"PORT": p})); err == nil {
			t.Errorf("PORT=%q accepted", p)
		}
	}
}

func TestAIRequiresBothKeyAndModel(t *testing.T) {
	tests := []struct {
		key, model string
		want       bool
	}{
		{"", "", false},
		{"sk-test", "", false},
		{"", "some-model", false},
		{"   ", "some-model", false},
		{"sk-test", "  ", false},
		{"sk-test", "some-model", true},
	}
	for _, tt := range tests {
		c, err := loadConfig(env(map[string]string{"ANTHROPIC_API_KEY": tt.key, "FIRST_GOOD_FILE_MODEL": tt.model}))
		if err != nil {
			t.Fatal(err)
		}
		if c.aiEnabled() != tt.want {
			t.Errorf("key %q, model %q: aiEnabled = %v; want %v", tt.key, tt.model, c.aiEnabled(), tt.want)
		}
	}
}

func TestHealthcheckCommand(t *testing.T) {
	healthy := httptest.NewServer(api.New(api.Config{}))
	defer healthy.Close()
	ctx := t.Context()

	var out, errOut bytes.Buffer
	if code := run(ctx, []string{"healthcheck", healthy.URL + "/"}, env(nil), &out, &errOut); code != 0 {
		t.Errorf("healthcheck <url> = %d; stderr %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "ok") {
		t.Errorf("stdout = %q", out.String())
	}

	u, err := url.Parse(healthy.URL)
	if err != nil {
		t.Fatal(err)
	}
	if code := run(ctx, []string{"healthcheck"}, env(map[string]string{"PORT": u.Port()}), io.Discard, io.Discard); code != 0 {
		t.Errorf("healthcheck with PORT = %d", code)
	}

	unhealthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"status":"starting"}`)
	}))
	if code := run(ctx, []string{"healthcheck", unhealthy.URL}, env(nil), io.Discard, io.Discard); code != 1 {
		t.Errorf("healthcheck against an unhealthy server = %d; want 1", code)
	}
	unhealthy.Close()
	if code := run(ctx, []string{"healthcheck", unhealthy.URL}, env(nil), io.Discard, io.Discard); code != 1 {
		t.Errorf("healthcheck with nothing listening = %d; want 1", code)
	}
	if code := run(ctx, []string{"healthcheck", "a", "b"}, env(nil), io.Discard, io.Discard); code != 2 {
		t.Errorf("healthcheck with two URLs = %d; want 2", code)
	}
	if code := run(ctx, []string{"healthcheck"}, env(map[string]string{"PORT": "nope"}), io.Discard, io.Discard); code != 2 {
		t.Errorf("healthcheck with a bad PORT = %d; want 2", code)
	}
}

func TestCommandLine(t *testing.T) {
	ctx := t.Context()
	var out, errOut bytes.Buffer
	if code := run(ctx, []string{"bogus"}, env(nil), &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "Usage:") {
		t.Errorf("unknown command = %d, stderr %q", code, errOut.String())
	}
	out.Reset()
	if code := run(ctx, []string{"help"}, env(nil), &out, io.Discard); code != 0 || !strings.Contains(out.String(), "healthcheck") {
		t.Errorf("help = %d, stdout %q", code, out.String())
	}
	if code := run(ctx, []string{"serve", "extra"}, env(nil), io.Discard, io.Discard); code != 2 {
		t.Errorf("serve with an argument = %d; want 2", code)
	}
	if code := run(ctx, nil, env(map[string]string{"PORT": "99999"}), io.Discard, io.Discard); code != 2 {
		t.Errorf("serve with a bad PORT = %d; want 2", code)
	}
}

// syncBuffer collects logs written by the server goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestServeAnswersAndShutsDown(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  config
		ai   bool
	}{
		{"public demo", config{StaticDir: t.TempDir()}, false},
		{"private install", config{StaticDir: t.TempDir(), APIKey: "sk-test", Model: "test-model"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			base := "http://" + ln.Addr().String()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var logs syncBuffer
			done := make(chan int, 1)
			go func() { done <- serveOn(ctx, ln, tt.cfg, slog.New(slog.NewTextHandler(&logs, nil))) }()

			if err := checkHealth(base, 5*time.Second); err != nil {
				t.Fatalf("server not healthy: %v\n%s", err, logs.String())
			}
			resp, err := http.Get(base + "/api/capabilities")
			if err != nil {
				t.Fatal(err)
			}
			var caps struct {
				AI bool `json:"ai"`
			}
			err = json.NewDecoder(resp.Body).Decode(&caps)
			resp.Body.Close()
			if err != nil || caps.AI != tt.ai {
				t.Errorf("capabilities.ai = %v (%v); want %v", caps.AI, err, tt.ai)
			}

			cancel()
			select {
			case code := <-done:
				if code != 0 {
					t.Errorf("serveOn returned %d\n%s", code, logs.String())
				}
			case <-time.After(15 * time.Second):
				t.Fatal("server did not shut down")
			}
			if strings.Contains(logs.String(), "sk-test") {
				t.Error("the API key appeared in the logs")
			}
		})
	}
}

func TestAIPlansPerHourSetting(t *testing.T) {
	c, err := loadConfig(env(nil))
	if err != nil || c.AIPlansPerHour != api.DefaultAIPlansPerHour {
		t.Errorf("default: %d, %v", c.AIPlansPerHour, err)
	}
	c, err = loadConfig(env(map[string]string{"FIRST_GOOD_FILE_AI_PLANS_PER_HOUR": " 120 "}))
	if err != nil || c.AIPlansPerHour != 120 {
		t.Errorf("120: %d, %v", c.AIPlansPerHour, err)
	}
	for _, v := range []string{"0", "-5", "abc", "1.5", "3601"} {
		if _, err := loadConfig(env(map[string]string{"FIRST_GOOD_FILE_AI_PLANS_PER_HOUR": v})); err == nil {
			t.Errorf("FIRST_GOOD_FILE_AI_PLANS_PER_HOUR=%q accepted", v)
		}
	}
}
