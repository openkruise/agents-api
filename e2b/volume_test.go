package e2b

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// newVolumeTestServer serves a fake E2B control plane under /volumes.
func newVolumeTestServer(t *testing.T) (*ConnectionConfig, *http.ServeMux) {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	cfg := NewConnectionConfig(
		WithAPIKey("test-key"),
		WithAPIURL(server.URL),
	)
	return cfg, mux
}

func respondJSON(t *testing.T, w http.ResponseWriter, status int, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write([]byte(body)); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func TestVolumeApiLifecycle(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var gotPath, gotMethod, gotBody, gotKey string

	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotKey = r.Header.Get("X-API-Key")
		if r.Method == http.MethodPost {
			data, _ := io.ReadAll(r.Body)
			gotBody = strings.TrimSpace(string(data))
			respondJSON(t, w, http.StatusCreated, `{"volumeID":"vol-1","name":"my-volume","token":"tok","domain":""}`)
			return
		}
		respondJSON(t, w, http.StatusOK, `[{"volumeID":"vol-1","name":"my-volume"}]`)
	})
	mux.HandleFunc("/volumes/vol-1", func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		switch r.Method {
		case http.MethodGet:
			respondJSON(t, w, http.StatusOK, `{"volumeID":"vol-1","name":"my-volume","token":"tok"}`)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("/volumes/missing", func(w http.ResponseWriter, r *http.Request) {
		respondJSON(t, w, http.StatusNotFound, `{"code":404,"message":"Volume not found: missing"}`)
	})

	ctx := context.Background()
	api := NewVolumeApi(cfg)

	vol, err := api.Create(ctx, "my-volume")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if gotMethod != http.MethodPost || gotBody != `{"name":"my-volume"}` || gotKey != "test-key" {
		t.Errorf("create request = %s %s key=%q", gotMethod, gotBody, gotKey)
	}
	if vol.VolumeID != "vol-1" || vol.Name != "my-volume" || vol.Token != "tok" {
		t.Errorf("Create returned %+v", vol)
	}

	info, err := api.GetInfo(ctx, "vol-1")
	if err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	if gotPath != "/volumes/vol-1" || info.Token != "tok" || info.Name != "my-volume" {
		t.Errorf("GetInfo path=%q info=%+v", gotPath, info)
	}

	// connect resolves the volume through the same GET /volumes/{id} lookup.
	gotPath, gotMethod = "", ""
	connected, err := api.Connect(ctx, "vol-1")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if gotPath != "/volumes/vol-1" || gotMethod != http.MethodGet {
		t.Errorf("Connect request = %s %s", gotMethod, gotPath)
	}
	if connected.VolumeID != "vol-1" || connected.Name != "my-volume" || connected.Token != "tok" {
		t.Errorf("Connect returned %+v", connected)
	}

	volumes, err := api.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(volumes) != 1 || volumes[0].VolumeID != "vol-1" {
		t.Errorf("List returned %+v", volumes)
	}

	ok, err := api.Destroy(ctx, "vol-1")
	if err != nil || !ok {
		t.Errorf("Destroy existing = %v, %v", ok, err)
	}

	// destroy: 404 maps to false, not an error.
	ok, err = api.Destroy(ctx, "missing")
	if err != nil || ok {
		t.Errorf("Destroy missing = %v, %v; want false, nil", ok, err)
	}

	// getInfo: 404 maps to VolumeNotFoundError.
	_, err = api.GetInfo(ctx, "missing")
	var notFound *VolumeNotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("GetInfo missing error = %v, want VolumeNotFoundError", err)
	}
	if notFound.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d", notFound.StatusCode)
	}
	if notFound.Message != "Volume missing not found" {
		t.Errorf("message = %q, want no \"404: \" prefix", notFound.Message)
	}
	if base, ok := AsVolumeError(err); !ok || base.StatusCode != http.StatusNotFound {
		t.Errorf("AsVolumeError = %v, %v", base, ok)
	}

	// connect: 404 maps to VolumeNotFoundError as well.
	_, err = api.Connect(ctx, "missing")
	if !errors.As(err, &notFound) {
		t.Fatalf("Connect missing error = %v, want VolumeNotFoundError", err)
	}
	if notFound.Message != "Volume missing not found" {
		t.Errorf("message = %q, want no \"404: \" prefix", notFound.Message)
	}
}

// Create sends the Agents storage options passed through WithHeaders as the
// raw x-e2b-kruise-volume-* headers and omits the ones left unset.
func TestVolumeApiCreateHeaders(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var got http.Header
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		respondJSON(t, w, http.StatusCreated, `{"volumeID":"vol-1","name":"my-volume"}`)
	})

	if _, err := NewVolumeApi(cfg).Create(context.Background(), "my-volume"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	for _, name := range []string{"x-e2b-kruise-volume-storage-class", "x-e2b-kruise-volume-access-mode", "x-e2b-kruise-volume-size", "x-e2b-kruise-volume-wait-success-seconds"} {
		if got.Get(name) != "" {
			t.Errorf("unset option %s sent as %q", name, got.Get(name))
		}
	}

	// The Agents storage options are the raw x-e2b-kruise-volume-* headers.
	_, err := NewVolumeApi(cfg).Create(context.Background(), "my-volume", WithHeaders(map[string]string{
		"x-e2b-kruise-volume-storage-class":        "standard",
		"x-e2b-kruise-volume-access-mode":          "ReadWriteMany",
		"x-e2b-kruise-volume-size":                 "10Gi",
		"x-e2b-kruise-volume-wait-success-seconds": "30",
	}))
	if err != nil {
		t.Fatalf("Create with headers: %v", err)
	}
	want := map[string]string{
		"x-e2b-kruise-volume-storage-class":        "standard",
		"x-e2b-kruise-volume-access-mode":          "ReadWriteMany",
		"x-e2b-kruise-volume-size":                 "10Gi",
		"x-e2b-kruise-volume-wait-success-seconds": "30",
	}
	for name, value := range want {
		if got.Get(name) != value {
			t.Errorf("%s = %q, want %q", name, got.Get(name), value)
		}
	}
}

// The per-call options are applied exactly once by Connect, and the request
// and the returned Volume share that derived config.
func TestVolumeApiConnectAppliesOptionsOnce(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var gotKey string
	mux.HandleFunc("/volumes/vol-1", func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		respondJSON(t, w, http.StatusOK, `{"volumeID":"vol-1","name":"my-volume","token":"tok"}`)
	})
	calls := 0
	opt := func(c *ConnectionConfig) {
		calls++
		c.APIKey = "per-call-key"
	}
	ctx := context.Background()

	vol, err := NewVolumeApi(cfg).Connect(ctx, "vol-1", opt)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if calls != 1 {
		t.Errorf("Connect applied the option %d times, want 1", calls)
	}
	if gotKey != "per-call-key" {
		t.Errorf("request sent X-API-Key %q, want the per-call key", gotKey)
	}
	if vol.config.APIKey != "per-call-key" {
		t.Errorf("returned Volume carries X-API-Key %q, want the per-call key", vol.config.APIKey)
	}

	calls = 0
	if _, err := NewVolumeApi(cfg).GetInfo(ctx, "vol-1", opt); err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	if calls != 1 {
		t.Errorf("GetInfo applied the option %d times, want 1", calls)
	}
}

func TestVolumeApiListEmptyBody(t *testing.T) {
	// A truly empty 200 body is an empty list, not a decode error.
	cfg, mux := newVolumeTestServer(t)
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	volumes, err := NewVolumeApi(cfg).List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if volumes == nil || len(volumes) != 0 {
		t.Errorf("List returned %#v, want empty non-nil slice", volumes)
	}
}

// Any empty 2xx body is an empty list, not only a 200.
func TestVolumeApiListEmptyBodyOther2xx(t *testing.T) {
	for _, status := range []int{http.StatusAccepted, http.StatusNoContent} {
		cfg, mux := newVolumeTestServer(t)
		mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		})
		volumes, err := NewVolumeApi(cfg).List(context.Background())
		if err != nil {
			t.Errorf("List with an empty %d body: %v", status, err)
			continue
		}
		if volumes == nil || len(volumes) != 0 {
			t.Errorf("List with an empty %d body returned %#v, want empty non-nil slice", status, volumes)
		}
	}
}

// A per-call option changes only the derived config: the request uses it and
// the base config, including its Headers map, is left untouched.
func TestVolumePerCallConfigOverride(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var gotKey, gotHeader string
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		gotHeader = r.Header.Get("x-custom")
		respondJSON(t, w, http.StatusOK, `[]`)
	})
	opt := func(c *ConnectionConfig) {
		c.APIKey = "other-key"
		// withOptions cloned Headers, so this touches the derived copy only.
		c.Headers["x-custom"] = "per-call"
	}
	if _, err := NewVolumeApi(cfg).List(context.Background(), opt); err != nil {
		t.Fatalf("List: %v", err)
	}
	if gotKey != "other-key" || gotHeader != "per-call" {
		t.Errorf("per-call request sent X-API-Key %q x-custom %q, want other-key / per-call", gotKey, gotHeader)
	}
	if cfg.APIKey != "test-key" || len(cfg.Headers) != 0 {
		t.Errorf("per-call option leaked into the base config: key=%q headers=%v", cfg.APIKey, cfg.Headers)
	}

	// Headers configured on the base config are sent.
	cfg.Headers = map[string]string{"x-custom": "base"}
	if _, err := NewVolumeApi(cfg).List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	if gotHeader != "base" {
		t.Errorf("config header x-custom sent as %q, want base", gotHeader)
	}
}

// A custom HTTPClient is used untouched, so its own timeout wins over the
// connection's RequestTimeout for control-plane requests.
func TestVolumeCustomHTTPClientTimeout(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	cfg.HTTPClient = &http.Client{Timeout: 50 * time.Millisecond}
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		respondJSON(t, w, http.StatusOK, `[]`)
	})

	start := time.Now()
	if _, err := NewVolumeApi(cfg).List(context.Background()); err == nil {
		t.Errorf("List with a 50ms custom client: want timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("control-plane request did not honour the custom client timeout: %v", elapsed)
	}
}

// Authentication headers are applied last: neither a configured header nor a
// per-call WithHeaders header can override X-API-Key.
func TestVolumeCustomHeadersDoNotOverrideAuth(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var gotKey string
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		if r.Method == http.MethodPost {
			respondJSON(t, w, http.StatusCreated, `{"volumeID":"vol-1","name":"v"}`)
			return
		}
		respondJSON(t, w, http.StatusOK, `[]`)
	})
	cfg.Headers = map[string]string{"X-API-Key": "evil-config"}
	ctx := context.Background()

	if _, err := NewVolumeApi(cfg).List(ctx); err != nil {
		t.Fatalf("List: %v", err)
	}
	if gotKey != "test-key" {
		t.Errorf("config header overrode X-API-Key: %q", gotKey)
	}
	if _, err := NewVolumeApi(cfg).Create(ctx, "v", WithHeaders(map[string]string{"X-API-Key": "evil-create"})); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if gotKey != "test-key" {
		t.Errorf("Create header overrode X-API-Key: %q", gotKey)
	}
}

// A nil config defaults to NewConnectionConfig() for both the API and a
// locally built Volume.
func TestVolumeNilConfigDefaults(t *testing.T) {
	want := NewConnectionConfig()
	api := NewVolumeApi(nil)
	if api.config == nil || api.config.RequestTimeout != want.RequestTimeout || api.config.Headers == nil {
		t.Errorf("NewVolumeApi(nil) config = %#v, want the defaults %#v", api.config, want)
	}
	vol := NewVolume("vol-1", "v", "tok", "", nil)
	if vol.config == nil || vol.config.RequestTimeout != want.RequestTimeout {
		t.Errorf("NewVolume(..., nil) config = %#v, want the defaults %#v", vol.config, want)
	}
}

// The mapping of the official Python SDK (handle_api_exception, e2b 2.68.0).
func TestVolumeApiErrorMapping(t *testing.T) {
	volumeError := func(want string) func(error) bool {
		return func(err error) bool {
			var e *VolumeError
			var notFound *VolumeNotFoundError
			return errors.As(err, &e) && e.Message == want && !errors.As(err, &notFound)
		}
	}
	cases := []struct {
		status int
		body   string
		check  func(error) bool
	}{
		{http.StatusUnauthorized, `{"code":401,"message":"bad key"}`, func(err error) bool {
			var e *AuthenticationError
			return errors.As(err, &e) && e.Message == "401: Unauthorized, please check your credentials. - bad key"
		}},
		// An absent, null or falsy message leaves the fixed text alone.
		{http.StatusUnauthorized, ``, func(err error) bool {
			var e *AuthenticationError
			return errors.As(err, &e) && e.Message == "401: Unauthorized, please check your credentials."
		}},
		{http.StatusUnauthorized, `{"message":null}`, func(err error) bool {
			var e *AuthenticationError
			return errors.As(err, &e) && e.Message == "401: Unauthorized, please check your credentials."
		}},
		{http.StatusUnauthorized, `{"message":""}`, func(err error) bool {
			var e *AuthenticationError
			return errors.As(err, &e) && e.Message == "401: Unauthorized, please check your credentials."
		}},
		{http.StatusTooManyRequests, ``, func(err error) bool {
			var e *RateLimitError
			return errors.As(err, &e) && e.Message == "429: Rate limit exceeded, please try again later."
		}},
		{http.StatusTooManyRequests, `{"message":"slow down"}`, func(err error) bool {
			var e *RateLimitError
			return errors.As(err, &e) && e.Message == "429: Rate limit exceeded, please try again later. - slow down"
		}},
		// 503 maps to a dedicated type, with a fixed text like 401 and 429.
		{http.StatusServiceUnavailable, `{"message":"busy"}`, func(err error) bool {
			var e *ServiceBusyError
			return errors.As(err, &e) && e.Message == "503: Service temporarily unavailable, please retry. - busy"
		}},
		{http.StatusServiceUnavailable, ``, func(err error) bool {
			var e *ServiceBusyError
			return errors.As(err, &e) && e.Message == "503: Service temporarily unavailable, please retry."
		}},
		{http.StatusServiceUnavailable, `{"message":null}`, func(err error) bool {
			var e *ServiceBusyError
			return errors.As(err, &e) && e.Message == "503: Service temporarily unavailable, please retry."
		}},
		{http.StatusInternalServerError, `{"message":"boom"}`, volumeError("500: boom")},
		// Without a message the raw body is used, with no status text fallback.
		{http.StatusInternalServerError, ``, volumeError("500: ")},
		{http.StatusInternalServerError, `{"message":null}`, volumeError(`500: {"message":null}`)},
		{http.StatusBadRequest, `not json`, volumeError("400: not json")},
		// A present message is rendered whatever its value.
		{http.StatusBadRequest, `{"message":""}`, volumeError("400: ")},
		{http.StatusBadRequest, `{"message":42}`, volumeError("400: 42")},
		{http.StatusBadRequest, `{"message":true}`, volumeError("400: True")},
		{http.StatusBadRequest, `{"message":{"a":1}}`, volumeError(`400: {"a":1}`)},
		// Object keys are sorted and "<" is not escaped.
		{http.StatusBadRequest, `{"message":{"b":"<","a":1}}`, volumeError(`400: {"a":1,"b":"<"}`)},
		{http.StatusBadRequest, `{"message":[1,2]}`, volumeError("400: [1,2]")},
	}
	for _, tc := range cases {
		cfg, mux := newVolumeTestServer(t)
		status, body := tc.status, tc.body
		mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
			respondJSON(t, w, status, body)
		})
		_, err := NewVolumeApi(cfg).Create(context.Background(), "v")
		if err == nil || !tc.check(err) {
			t.Errorf("status %d body %s: error = %v", tc.status, tc.body, err)
		}
	}
}

// Only the routes addressed by a volume ID report a 404 as
// VolumeNotFoundError; on Create and List it is a plain VolumeError.
func TestVolumeApiNotFoundOffIDRoutes(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		respondJSON(t, w, http.StatusNotFound, `{"message":"no route"}`)
	})
	api := NewVolumeApi(cfg)
	for name, call := range map[string]func() error{
		"Create": func() error { _, err := api.Create(context.Background(), "v"); return err },
		"List":   func() error { _, err := api.List(context.Background()); return err },
	} {
		err := call()
		var e *VolumeError
		var notFound *VolumeNotFoundError
		if !errors.As(err, &e) || e.StatusCode != 404 || e.Message != "404: no route" {
			t.Errorf("%s: error = %v, want *VolumeError 404: no route", name, err)
		}
		if errors.As(err, &notFound) {
			t.Errorf("%s: error = %v, want no *VolumeNotFoundError", name, err)
		}
	}
}

// WithHeaders adds to the configured headers without touching the caller's
// or the base config's map, and a per-call header wins over a configured one.
func TestWithHeaders(t *testing.T) {
	base := map[string]string{"x-base": "base", "x-shared": "base"}
	extra := map[string]string{"x-extra": "extra", "x-shared": "extra"}
	cfg := NewConnectionConfig(WithHeaders(base))
	derived := cfg.withOptions(WithHeaders(extra))

	// Keys are canonicalized, so they are stored under the canonical name.
	want := map[string]string{"X-Base": "base", "X-Extra": "extra", "X-Shared": "extra"}
	if len(derived.Headers) != len(want) {
		t.Errorf("derived headers = %v, want %v", derived.Headers, want)
	}
	for k, v := range want {
		if derived.Headers[k] != v {
			t.Errorf("derived header %s = %q, want %q", k, derived.Headers[k], v)
		}
	}
	if cfg.Headers["X-Shared"] != "base" || len(cfg.Headers) != 2 {
		t.Errorf("WithHeaders changed the base config headers: %v", cfg.Headers)
	}
	if len(extra) != 2 || base["x-extra"] != "" {
		t.Errorf("WithHeaders changed the caller's maps: base=%v extra=%v", base, extra)
	}
}

// The Create timeout covers the server-side PVC wait on top of the request
// timeout, following the server's own resolution: 60s when the wait header is
// omitted, empty or not positive (Go strips spaces and tabs from header
// values on the wire, so the SDK trims them before parsing), the header value
// when positive, nothing when the server rejects the value before waiting.
func TestVolumeApiCreateTimeoutCoversWait(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		respondJSON(t, w, http.StatusCreated, `{"volumeID":"vol-1","name":"v"}`)
	})
	short := NewConnectionConfig(WithAPIKey("test-key"), WithAPIURL(cfg.GetAPIURL()), WithRequestTimeout(100*time.Millisecond))

	// Omitted: the server waits its default 60s, so does the client.
	if _, err := NewVolumeApi(short).Create(context.Background(), "v"); err != nil {
		t.Errorf("Create without wait header: %v", err)
	}
	// Empty or not positive: the server treats the value like an omitted
	// header and waits its default 60s, so does the client.
	for _, value := range []string{"", " ", "\t", "0", "-5"} {
		if _, err := NewVolumeApi(short).Create(context.Background(), "v", WithHeaders(map[string]string{"x-e2b-kruise-volume-wait-success-seconds": value})); err != nil {
			t.Errorf("Create with wait header %q: %v", value, err)
		}
	}
	// A positive value, with or without the spaces Go strips on the wire.
	for _, value := range []string{"1", " 1 "} {
		if _, err := NewVolumeApi(short).Create(context.Background(), "v", WithHeaders(map[string]string{"x-e2b-kruise-volume-wait-success-seconds": value})); err != nil {
			t.Errorf("Create with a %q wait: %v", value, err)
		}
	}
	// A value the server rejects with 400 is not waited for, so the timeout
	// stays at the request timeout.
	if _, err := NewVolumeApi(short).Create(context.Background(), "v", WithHeaders(map[string]string{"x-e2b-kruise-volume-wait-success-seconds": "soon"})); err == nil {
		t.Error("Create with a non-numeric wait header succeeded beyond the request timeout")
	}
}

// Only a positive RequestTimeout is extended by the server-side wait: 0 keeps
// the Create client without a timeout, as for the other requests, so a caller
// that relies on its context alone is not cut off after the server default.
func TestVolumeCreateClientTimeout(t *testing.T) {
	wait := func(value string) ConnectionConfigOption {
		return WithHeaders(map[string]string{"x-e2b-kruise-volume-wait-success-seconds": value})
	}
	for _, tc := range []struct {
		name string
		opts []ConnectionConfigOption
		want time.Duration
	}{
		{"request timeout", []ConnectionConfigOption{WithRequestTimeout(5 * time.Second)}, 65 * time.Second},
		{"zero request timeout", []ConnectionConfigOption{WithRequestTimeout(0)}, 0},
		{"negative request timeout", []ConnectionConfigOption{WithRequestTimeout(-time.Second)}, -time.Second},
		{"zero request timeout, wait header", []ConnectionConfigOption{WithRequestTimeout(0), wait("30")}, 0},
		{"positive wait", []ConnectionConfigOption{WithRequestTimeout(5 * time.Second), wait(" 30 ")}, 35 * time.Second},
		{"empty wait", []ConnectionConfigOption{WithRequestTimeout(5 * time.Second), wait("")}, 65 * time.Second},
		{"rejected wait", []ConnectionConfigOption{WithRequestTimeout(5 * time.Second), wait("soon")}, 5 * time.Second},
	} {
		if got := NewConnectionConfig(tc.opts...).volumeCreateClient().Timeout; got != tc.want {
			t.Errorf("%s: Create client timeout = %v, want %v", tc.name, got, tc.want)
		}
	}

	custom := &http.Client{Timeout: 7 * time.Second}
	if got := NewConnectionConfig(WithHTTPClient(custom), wait("30")).volumeCreateClient(); got != custom {
		t.Errorf("Create with a custom HTTP client = %p, want the custom client %p", got, custom)
	}
}

// A per-call header overrides a configured one whatever the case of its name:
// the two must not be sent as two headers whose order on the wire is random.
func TestWithHeadersCaseInsensitiveOverride(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var got http.Header
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		respondJSON(t, w, http.StatusCreated, `{"volumeID":"vol-1","name":"v"}`)
	})
	base := NewConnectionConfig(WithAPIKey("test-key"), WithAPIURL(cfg.GetAPIURL()),
		WithHeaders(map[string]string{"X-E2b-Kruise-Volume-Size": "10Gi"}))

	derived := base.withOptions(WithHeaders(map[string]string{"x-e2b-kruise-volume-size": "1Gi"}))
	if len(derived.Headers) != 1 || derived.Headers["X-E2b-Kruise-Volume-Size"] != "1Gi" {
		t.Fatalf("derived headers = %v, want only X-E2b-Kruise-Volume-Size: 1Gi", derived.Headers)
	}
	if _, err := NewVolumeApi(base).Create(context.Background(), "v", WithHeaders(map[string]string{"x-e2b-kruise-volume-size": "1Gi"})); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if values := got.Values("X-E2b-Kruise-Volume-Size"); len(values) != 1 || values[0] != "1Gi" {
		t.Errorf("size header on the request = %v, want [1Gi]", values)
	}

	// A map assigned to Headers directly may hold one name in two spellings;
	// the request must be the same for every call rather than random, and an
	// unrelated per-call header must not change which spelling wins.
	base.Headers = map[string]string{"X-E2b-Kruise-Volume-Size": "10Gi", "x-e2b-kruise-volume-size": "1Gi"}
	var first []string
	for i := 0; i < 2; i++ {
		opts := []ConnectionConfigOption{}
		if i == 1 {
			opts = append(opts, WithHeaders(map[string]string{"x-trace": "t"}))
		}
		if _, err := NewVolumeApi(base).Create(context.Background(), "v", opts...); err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
		values := got.Values("X-E2b-Kruise-Volume-Size")
		if len(values) != 1 {
			t.Fatalf("Create %d: size header on the request = %v, want exactly one value", i, values)
		}
		if i == 0 {
			first = values
		} else if values[0] != first[0] {
			t.Errorf("size header differs with an unrelated per-call header: %q then %q", first[0], values[0])
		}
	}
	// The documented rule: within one map the spelling that sorts last wins.
	if first[0] != "1Gi" {
		t.Errorf("size header = %q, want the value of the spelling that sorts last (1Gi)", first[0])
	}
	if got.Get("X-Trace") != "t" {
		t.Errorf("x-trace header on the request = %q, want t", got.Get("X-Trace"))
	}
}
