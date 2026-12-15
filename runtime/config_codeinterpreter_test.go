package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCodeInterpreterURLAndHeaders(t *testing.T) {
	cfg := NewConfig(WithDomain("gw.example.com:7788"))

	if got, want := cfg.CodeInterpreterURL("sbx"), "http://gw.example.com:7788"; got != want {
		t.Errorf("CodeInterpreterURL() = %q, want %q", got, want)
	}

	headers := cfg.CodeInterpreterHeaders("sbx")
	if got := headers["e2b-sandbox-port"]; got != "49999" {
		t.Errorf("e2b-sandbox-port = %q, want 49999", got)
	}
	if got := headers["e2b-sandbox-id"]; got != "sbx" {
		t.Errorf("e2b-sandbox-id = %q, want %q", got, "sbx")
	}
	if _, ok := headers["Authorization"]; !ok {
		t.Error("Authorization header missing")
	}
}

func TestCodeInterpreterHeadersCustomPort(t *testing.T) {
	cfg := NewConfig(WithCodeInterpreterPort(50001))
	if got := cfg.CodeInterpreterHeaders("sbx")["e2b-sandbox-port"]; got != "50001" {
		t.Errorf("custom port = %q, want 50001", got)
	}
	// Sandbox headers stay on the runtime port.
	if got := cfg.SandboxHeaders("sbx")["e2b-sandbox-port"]; got != "49983" {
		t.Errorf("runtime port = %q, want 49983", got)
	}
}

func TestCodeInterpreterHeadersInvalidPortFallback(t *testing.T) {
	cfg := NewConfig()
	cfg.CodeInterpreterPort = -1
	if got := cfg.CodeInterpreterHeaders("sbx")["e2b-sandbox-port"]; got != "49999" {
		t.Errorf("fallback port = %q, want 49999", got)
	}
}

// A custom header whose name differs from a sandbox header in case only must
// not produce a second header the gateway could route on: the names are
// unified, and the code-interpreter port is the single value on interpreter
// requests.
func TestSandboxHeadersUnifyHeaderNameCase(t *testing.T) {
	cfg := NewConfig(WithHeaders(map[string]string{
		"E2b-Sandbox-Port": "1234",
		"X-Custom":         "c",
		"authorization":    "Bearer custom",
		"x-api-key":        "custom-key",
		"X-Access-Token":   "custom-token",
	}))

	envd := cfg.SandboxHeaders("sbx")
	// On runtime requests the custom port still wins, like any other header.
	if got := envd["e2b-sandbox-port"]; got != "1234" {
		t.Errorf("runtime port with custom header = %q, want 1234", got)
	}
	if _, ok := envd["E2b-Sandbox-Port"]; ok {
		t.Errorf("runtime headers keep a second spelling of the port header: %v", envd)
	}
	if got := envd["x-custom"]; got != "c" {
		t.Errorf("x-custom = %q, want c", got)
	}
	// A custom header replaces the built-in one whatever its case, so each
	// authentication header is sent exactly once, with the custom value.
	for header, want := range map[string]string{
		"authorization":  "Bearer custom",
		"x-api-key":      "custom-key",
		"x-access-token": "custom-token",
	} {
		n := 0
		for k, v := range envd {
			if strings.EqualFold(k, header) {
				n++
				if v != want {
					t.Errorf("%s = %q, want the custom value %q", k, v, want)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s appears %d times in %v, want exactly one entry", header, n, envd)
		}
	}

	interpreter := cfg.CodeInterpreterHeaders("sbx")
	if got := interpreter["e2b-sandbox-port"]; got != "49999" {
		t.Errorf("interpreter port = %q, want 49999", got)
	}
	if len(interpreter) != len(envd) {
		t.Errorf("interpreter headers %v differ in size from runtime headers %v", interpreter, envd)
	}

	// A map assigned to Config.Headers directly may hold one name in two
	// spellings; like on the volume control plane, the spelling that sorts
	// last wins, on every call.
	direct := NewConfig()
	direct.Headers = map[string]string{"X-Custom": "upper", "x-custom": "lower"}
	for i := 0; i < 50; i++ {
		headers := direct.SandboxHeaders("sbx")
		if n, got := len(headers), headers["x-custom"]; n != 4 || got != "lower" {
			t.Fatalf("call %d: headers = %v, want 4 entries with x-custom lower", i, headers)
		}
	}
}

func TestWithConfigCopiesCodeInterpreterPort(t *testing.T) {
	src := NewConfig(WithCodeInterpreterPort(50010))
	dst := NewConfig(WithConfig(src))
	if dst.CodeInterpreterPort != 50010 {
		t.Errorf("CodeInterpreterPort = %d, want 50010", dst.CodeInterpreterPort)
	}
	if dst.RuntimePort != 49983 {
		t.Errorf("RuntimePort = %d, want 49983", dst.RuntimePort)
	}
}

func TestCodeInterpreterURLBaseURLOverride(t *testing.T) {
	// Default: code interpreter shares the runtime (gateway) URL.
	cfg := NewConfig(WithDomain("gw.example.com:7788"))
	if got, want := cfg.CodeInterpreterURL("sbx"), "http://gw.example.com:7788"; got != want {
		t.Errorf("default CodeInterpreterURL() = %q, want %q", got, want)
	}

	// Override: dedicated code-interpreter base URL wins (e.g. E2B NATIVE
	// protocol embeds the port in the URL).
	cfg = NewConfig(
		WithDomain("gw.example.com:7788"),
		WithCodeInterpreterBaseURL("https://49999-sbx.example.com"),
	)
	if got, want := cfg.CodeInterpreterURL("sbx"), "https://49999-sbx.example.com"; got != want {
		t.Errorf("overridden CodeInterpreterURL() = %q, want %q", got, want)
	}
	// The runtime URL is unaffected by the code-interpreter override.
	if got, want := cfg.SandboxURL("sbx"), "http://gw.example.com:7788"; got != want {
		t.Errorf("SandboxURL() = %q, want %q", got, want)
	}
}

func TestWithConfigCopiesCodeInterpreterBaseURL(t *testing.T) {
	src := NewConfig(WithCodeInterpreterBaseURL("https://49999-sbx.example.com"))
	dst := NewConfig(WithConfig(src))
	if dst.CodeInterpreterBaseURL != "https://49999-sbx.example.com" {
		t.Errorf("CodeInterpreterBaseURL = %q, want copied", dst.CodeInterpreterBaseURL)
	}
}

func TestBuildRunCodePayload(t *testing.T) {
	timeout := 90 * time.Second
	payload := buildRunCodePayload("print(1)", RunCodeOpts{
		Language: LanguageJavaScript,
		Cwd:      "/tmp",
		Envs:     map[string]string{"A": "1"},
		Timeout:  timeout,
	})

	if payload.Code != "print(1)" {
		t.Errorf("Code = %q", payload.Code)
	}
	if payload.Language != "javascript" {
		t.Errorf("Language = %q, want javascript", payload.Language)
	}
	if payload.ContextID != "" {
		t.Errorf("ContextID = %q, want empty", payload.ContextID)
	}
	if payload.Timeout == nil || *payload.Timeout != 90 {
		t.Errorf("Timeout = %v, want 90", payload.Timeout)
	}
}

func TestBuildRunCodePayloadDefaults(t *testing.T) {
	payload := buildRunCodePayload("print(1)", RunCodeOpts{})
	if payload.Language != "python" {
		t.Errorf("default Language = %q, want python", payload.Language)
	}
	if payload.Timeout != nil {
		t.Errorf("default Timeout = %v, want nil", payload.Timeout)
	}
}

func TestBuildRunCodePayloadContextOverridesLanguage(t *testing.T) {
	payload := buildRunCodePayload("print(1)", RunCodeOpts{
		Language:  LanguageBash,
		ContextID: "ctx-1",
	})
	if payload.ContextID != "ctx-1" {
		t.Errorf("ContextID = %q, want ctx-1", payload.ContextID)
	}
	if payload.Language != "" {
		t.Errorf("Language = %q, want empty when context is set", payload.Language)
	}
}

func TestClientCodeInterpreterUsesBaseURL(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`[]`)); err != nil {
			t.Errorf("failed to write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	// A Client built from a config with a dedicated code-interpreter base
	// URL must send code-interpreter requests there (not to the runtime URL).
	cfg := NewConfig(WithCodeInterpreterBaseURL(server.URL))
	client := NewWithConfig("sbx-1", cfg)
	if _, err := client.CodeInterpreter.ListContexts(context.Background()); err != nil {
		t.Fatalf("ListContexts() error = %v", err)
	}
	if gotPath != "/contexts" {
		t.Errorf("request path = %q, want /contexts", gotPath)
	}
}

func TestSandboxHeadersRuntimePortFallback(t *testing.T) {
	// An unset or invalid runtime port falls back to the default instead of
	// producing a bogus "e2b-sandbox-port: 0" header.
	cfg := &Config{}
	if got := cfg.SandboxHeaders("sbx")["e2b-sandbox-port"]; got != "49983" {
		t.Errorf("e2b-sandbox-port = %q, want 49983", got)
	}
}
