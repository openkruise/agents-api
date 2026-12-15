package e2b

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// newVolumeTestServer serves a fake E2B API: the control plane under
// /volumes and the content plane under /volumecontent.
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

const volumeStatJSON = `{"name":"hello.txt","type":"file","path":"/hello.txt","size":12,` +
	`"mode":420,"uid":9090,"gid":9090,"atime":"2026-12-14T01:02:03Z","mtime":"2026-12-14T01:02:04Z","ctime":"2026-12-14T01:02:05Z"}`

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
	if base, ok := AsVolumeError(err); !ok || base.StatusCode != http.StatusNotFound {
		t.Errorf("AsVolumeError = %v, %v", base, ok)
	}

	// connect: 404 maps to VolumeNotFoundError as well.
	_, err = api.Connect(ctx, "missing")
	if !errors.As(err, &notFound) {
		t.Fatalf("Connect missing error = %v, want VolumeNotFoundError", err)
	}
}

// Create maps the Agents storage options to the x-e2b-kruise-volume-*
// headers and omits the ones left unset.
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

	_, err := NewVolumeApi(cfg).Create(context.Background(), "my-volume",
		WithVolumeStorageClass("standard"), WithVolumeAccessMode("ReadWriteMany"),
		WithVolumeSize("10Gi"), WithVolumeWaitSuccessSeconds(30))
	if err != nil {
		t.Fatalf("Create with options: %v", err)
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
	// Per-call options must not leak into the shared config.
	if cfg.VolumeStorageClass != "" || cfg.VolumeSize != "" {
		t.Errorf("options leaked into the base config: %+v", cfg)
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

func TestVolumeApiErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		check  func(error) bool
	}{
		{http.StatusUnauthorized, `{"code":401,"message":"bad key"}`, func(err error) bool {
			var e *AuthenticationError
			return errors.As(err, &e) && e.Message == "Unauthorized, please check your credentials. - bad key"
		}},
		{http.StatusTooManyRequests, ``, func(err error) bool {
			var e *RateLimitError
			return errors.As(err, &e)
		}},
		{http.StatusServiceUnavailable, ``, func(err error) bool {
			var e *ServiceBusyError
			return errors.As(err, &e)
		}},
		{http.StatusInternalServerError, `{"message":"boom"}`, func(err error) bool {
			var e *VolumeError
			return errors.As(err, &e) && e.Message == "500: boom" && e.StatusCode == 500
		}},
		{http.StatusBadRequest, `not json`, func(err error) bool {
			var e *VolumeError
			return errors.As(err, &e) && e.Message == "400: not json"
		}},
	}
	for _, tc := range cases {
		cfg, mux := newVolumeTestServer(t)
		status, body := tc.status, tc.body
		mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
			respondJSON(t, w, status, body)
		})
		_, err := NewVolumeApi(cfg).Create(context.Background(), "v")
		if err == nil || !tc.check(err) {
			t.Errorf("status %d: error = %v", tc.status, err)
		}
	}
}

func TestVolumeContentOperations(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var gotAuth string

	mux.HandleFunc("/volumecontent/vol-1/path", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Get("path") != "/hello.txt" {
				respondJSON(t, w, http.StatusNotFound, `{"code":"not_found","message":"nope"}`)
				return
			}
			respondJSON(t, w, http.StatusOK, volumeStatJSON)
		case http.MethodPatch:
			data, _ := io.ReadAll(r.Body)
			if string(data) != `{"mode":511}` {
				t.Errorf("patch body = %s", data)
			}
			respondJSON(t, w, http.StatusOK, volumeStatJSON)
		case http.MethodDelete:
			if r.URL.Query().Get("path") != "/hello.txt" {
				respondJSON(t, w, http.StatusNotFound, `{"code":"not_found","message":"nope"}`)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("/volumecontent/vol-1/dir", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method == http.MethodPost {
			if q.Get("path") != "/work" || q.Get("uid") != "1000" || q.Get("force") != "true" {
				t.Errorf("makeDir query = %v", q)
			}
			respondJSON(t, w, http.StatusCreated, volumeStatJSON)
			return
		}
		if q.Get("path") != "/" || q.Get("depth") != "2" {
			t.Errorf("list query = %v", q)
		}
		respondJSON(t, w, http.StatusOK, `[`+volumeStatJSON+`]`)
	})
	mux.HandleFunc("/volumecontent/vol-1/file", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			data, _ := io.ReadAll(r.Body)
			if string(data) != "hello world!" || r.Header.Get("Content-Type") != "application/octet-stream" {
				t.Errorf("write body = %q type = %q", data, r.Header.Get("Content-Type"))
			}
			if r.URL.Query().Get("force") != "true" || r.URL.Query().Get("gid") != "" {
				t.Errorf("write query = %v", r.URL.Query())
			}
			respondJSON(t, w, http.StatusCreated, volumeStatJSON)
			return
		}
		if r.URL.Query().Get("path") == "/empty" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("hello world!"))
	})

	ctx := context.Background()
	vol := NewVolume("vol-1", "my-volume", "tok", "", cfg)

	stat, err := vol.GetInfo(ctx, "/hello.txt")
	if err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	if gotAuth != "Bearer tok" || stat.Type != VolumeFileTypeFile || stat.Size != 12 || stat.Mode != 420 {
		t.Errorf("GetInfo auth=%q stat=%+v", gotAuth, stat)
	}
	if stat.Mtime.UTC() != time.Date(2026, 12, 14, 1, 2, 4, 0, time.UTC) {
		t.Errorf("mtime = %v", stat.Mtime)
	}

	exists, err := vol.Exists(ctx, "/hello.txt")
	if err != nil || !exists {
		t.Errorf("Exists = %v, %v", exists, err)
	}
	exists, err = vol.Exists(ctx, "/nope")
	if err != nil || exists {
		t.Errorf("Exists missing = %v, %v; want false, nil", exists, err)
	}
	_, err = vol.GetInfo(ctx, "/nope")
	var pathNotFound *VolumePathNotFoundError
	if !errors.As(err, &pathNotFound) || pathNotFound.Message != "Path /nope not found" {
		t.Errorf("GetInfo missing = %v", err)
	}

	entries, err := vol.List(ctx, "/", 2)
	if err != nil || len(entries) != 1 || entries[0].Name != "hello.txt" {
		t.Errorf("List = %+v, %v", entries, err)
	}

	force := true
	uid := uint32(1000)
	if _, err := vol.MakeDir(ctx, "/work", &VolumeWriteOpts{VolumeMetadataOpts: VolumeMetadataOpts{UID: &uid}, Force: &force}); err != nil {
		t.Errorf("MakeDir: %v", err)
	}

	mode := uint32(511)
	if _, err := vol.UpdateMetadata(ctx, "/hello.txt", VolumeMetadataOpts{Mode: &mode}); err != nil {
		t.Errorf("UpdateMetadata: %v", err)
	}

	if _, err := vol.WriteFile(ctx, "/hello.txt", []byte("hello world!"), &VolumeWriteOpts{Force: &force}); err != nil {
		t.Errorf("WriteFile: %v", err)
	}
	data, err := vol.ReadFile(ctx, "/hello.txt")
	if err != nil || string(data) != "hello world!" {
		t.Errorf("ReadFile = %q, %v", data, err)
	}
	data, err = vol.ReadFile(ctx, "/empty")
	if err != nil || len(data) != 0 {
		t.Errorf("ReadFile empty = %q, %v", data, err)
	}
	if err := vol.Remove(ctx, "/hello.txt"); err != nil {
		t.Errorf("Remove: %v", err)
	}
	if err := vol.Remove(ctx, "/nope"); !errors.As(err, &pathNotFound) {
		t.Errorf("Remove missing = %v, want VolumePathNotFoundError", err)
	}
}

func TestVolumeContentErrorMapping(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	mux.HandleFunc("/volumecontent/vol-1/path", func(w http.ResponseWriter, r *http.Request) {
		respondJSON(t, w, http.StatusForbidden, `{"code":"forbidden","message":"denied"}`)
	})
	_, err := NewVolume("vol-1", "v", "tok", "", cfg).GetInfo(context.Background(), "/x")
	var volumeErr *VolumeError
	var pathNotFound *VolumePathNotFoundError
	if !errors.As(err, &volumeErr) || volumeErr.Message != "403: denied" || errors.As(err, &pathNotFound) {
		t.Errorf("403 error = %v", err)
	}
}

func TestVolumeContentBaseURLResolution(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()

	// No explicit URL and no volume domain: the content API shares the API URL.
	cfg := NewConnectionConfig(WithAPIURL(server.URL + "/api"))
	if got := NewVolume("v", "v", "t", "", cfg).contentBaseURL(cfg); got != server.URL+"/api" {
		t.Errorf("base URL = %q", got)
	}

	// The volume's own domain (BYOC) replaces the API host.
	if got := NewVolume("v", "v", "t", "custom.example.com", cfg).contentBaseURL(cfg); got != "https://api.custom.example.com" {
		t.Errorf("BYOC base URL = %q", got)
	}

	// An explicit URL (E2B_VOLUME_API_URL / WithVolumeAPIURL) wins over both.
	override := cfg.withOptions(WithVolumeAPIURL("http://volume.local"))
	if got := NewVolume("v", "v", "t", "custom.example.com", override).contentBaseURL(override); got != "http://volume.local" {
		t.Errorf("override base URL = %q", got)
	}
	// Per-call overrides do not leak into the base config.
	if cfg.VolumeAPIURL != "" {
		t.Errorf("override leaked into base config: %q", cfg.VolumeAPIURL)
	}
}

func TestVolumePerCallConfigOverride(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var gotKey, gotHeader string
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		gotHeader = r.Header.Get("x-custom")
		respondJSON(t, w, http.StatusOK, `[]`)
	})
	if _, err := NewVolumeApi(cfg).List(context.Background(), WithAPIKey("other-key")); err != nil {
		t.Fatalf("List: %v", err)
	}
	if gotKey != "other-key" || cfg.APIKey != "test-key" {
		t.Errorf("per-call key = %q (base %q)", gotKey, cfg.APIKey)
	}

	cfg.Headers = map[string]string{"x-custom": "1"}
	if _, err := NewVolumeApi(cfg).List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	if gotHeader != "1" {
		t.Errorf("config headers not sent: %q", gotHeader)
	}
}

// A custom HTTPClient keeps its own timeout for metadata requests (control
// plane and content info), like the sandbox operations; file requests still
// force the official file timeout.
func TestVolumeCustomHTTPClientTimeout(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	cfg.HTTPClient = &http.Client{Timeout: 50 * time.Millisecond}
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		respondJSON(t, w, http.StatusOK, `[]`)
	})
	mux.HandleFunc("/volumecontent/vol-1/path", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		respondJSON(t, w, http.StatusOK, volumeStatJSON)
	})

	start := time.Now()
	if _, err := NewVolumeApi(cfg).List(context.Background()); err == nil {
		t.Errorf("List with a 50ms custom client: want timeout error")
	}
	vol := NewVolume("vol-1", "v", "tok", "", cfg)
	if _, err := vol.GetInfo(context.Background(), "hello.txt"); err == nil {
		t.Errorf("GetInfo with a 50ms custom client: want timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("metadata requests did not honour the custom client timeout: %v", elapsed)
	}
}

// A per-call WithRequestTimeout overrides the 1-hour file timeout, including
// when the value equals the connection-wide request timeout.
func TestVolumeFileTimeoutPerCallOverride(t *testing.T) {
	cfg := NewConnectionConfig()
	if got := volumeFileTimeoutFor(cfg); got != time.Hour {
		t.Errorf("default file timeout = %v, want 1h", got)
	}
	// 60s per-call override -> 60s, not the 1-hour default.
	derived := cfg.withOptions(WithRequestTimeout(60 * time.Second))
	if got := volumeFileTimeoutFor(derived); got != 60*time.Second {
		t.Errorf("per-call file timeout = %v, want 60s", got)
	}
	// A value equal to the connection timeout is still a per-call override.
	cfg.RequestTimeout = 60 * time.Second
	derived = cfg.withOptions(WithRequestTimeout(60 * time.Second))
	if got := volumeFileTimeoutFor(derived); got != 60*time.Second {
		t.Errorf("equal-value override file timeout = %v, want 60s", got)
	}
	// Without a per-call option the connection-wide timeout never applies to
	// file requests.
	if got := volumeFileTimeoutFor(cfg); got != time.Hour {
		t.Errorf("base config file timeout = %v, want 1h", got)
	}
}

// A custom header cannot override the API key or the volume token.
func TestVolumeCustomHeadersDoNotOverrideAuth(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var gotKey, gotAuth string
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		respondJSON(t, w, http.StatusOK, `[]`)
	})
	mux.HandleFunc("/volumecontent/vol-1/path", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		respondJSON(t, w, http.StatusOK, volumeStatJSON)
	})
	cfg.Headers = map[string]string{"X-API-Key": "evil", "Authorization": "Bearer evil"}

	if _, err := NewVolumeApi(cfg).List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	if gotKey != "test-key" {
		t.Errorf("custom header overrode X-API-Key: %q", gotKey)
	}
	if _, err := NewVolume("vol-1", "v", "tok", "", cfg).GetInfo(context.Background(), "/x"); err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("custom header overrode Authorization: %q", gotAuth)
	}
}

// Destroy returns an error on 5xx.
func TestVolumeApiDestroyServerError(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	mux.HandleFunc("/volumes/vol-1", func(w http.ResponseWriter, r *http.Request) {
		respondJSON(t, w, http.StatusInternalServerError, `{"message":"boom"}`)
	})
	if ok, err := NewVolumeApi(cfg).Destroy(context.Background(), "vol-1"); err == nil || ok {
		t.Errorf("Destroy 500 = %v, %v; want false, error", ok, err)
	}
}

// ReadFileStream maps a non-2xx handshake to the typed errors.
func TestVolumeReadFileStreamNon2xx(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	mux.HandleFunc("/volumecontent/vol-1/file", func(w http.ResponseWriter, r *http.Request) {
		respondJSON(t, w, http.StatusForbidden, `{"code":"forbidden","message":"denied"}`)
	})
	rc, err := NewVolume("vol-1", "v", "tok", "", cfg).ReadFileStream(context.Background(), "/f", nil)
	if err == nil || rc != nil {
		t.Fatalf("ReadFileStream 403 = %v, %v; want error, nil reader", err, rc)
	}
	var volumeErr *VolumeError
	if !errors.As(err, &volumeErr) || volumeErr.StatusCode != http.StatusForbidden {
		t.Errorf("ReadFileStream 403 error = %v", err)
	}
}

// The handshake timeout bounds the wait for the response headers and is the
// request timeout, not the idle timeout.
func TestVolumeReadFileStreamHandshakeTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()
	cfg := NewConnectionConfig(WithAPIURL(server.URL), WithRequestTimeout(50*time.Millisecond))
	_, err := NewVolume("vol-1", "v", "tok", "", cfg).ReadFileStream(context.Background(), "/f", nil)
	// The handshake timer cancels the request context, which surfaces as a
	// context.Canceled error.
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Errorf("handshake timeout error = %v", err)
	}
}

// Close may be called while a Read is blocked on the stream.
func TestVolumeReadFileStreamConcurrentClose(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			_, _ = w.Write([]byte("first"))
			f.Flush()
		}
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()

	cfg := NewConnectionConfig(WithAPIURL(server.URL))
	idle := 10 * time.Second
	rc, err := NewVolume("vol-1", "v", "tok", "", cfg).ReadFileStream(context.Background(), "/f", &VolumeReadOpts{StreamIdleTimeout: &idle})
	if err != nil {
		t.Fatalf("ReadFileStream: %v", err)
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 32)
		for {
			if _, err := rc.Read(buf); err != nil {
				return
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	_ = rc.Close()
	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		t.Error("Read did not return after Close")
	}
}

// The content plane maps 401/429/503 to the same typed errors as the control
// plane.
func TestVolumeContentErrorMappingTyped(t *testing.T) {
	cases := []struct {
		status int
		check  func(error) bool
	}{
		{http.StatusUnauthorized, func(err error) bool {
			var e *AuthenticationError
			return errors.As(err, &e)
		}},
		{http.StatusTooManyRequests, func(err error) bool {
			var e *RateLimitError
			return errors.As(err, &e)
		}},
		{http.StatusServiceUnavailable, func(err error) bool {
			var e *ServiceBusyError
			return errors.As(err, &e)
		}},
	}
	for _, tc := range cases {
		cfg, mux := newVolumeTestServer(t)
		status := tc.status
		mux.HandleFunc("/volumecontent/vol-1/path", func(w http.ResponseWriter, r *http.Request) {
			respondJSON(t, w, status, `{}`)
		})
		_, err := NewVolume("vol-1", "v", "tok", "", cfg).GetInfo(context.Background(), "/x")
		if err == nil || !tc.check(err) {
			t.Errorf("status %d: error = %v", status, err)
		}
	}
}

// Under ProtocolPrivate the content API stays on the path-based gateway URL
// even when the volume carries a BYOC domain.
func TestVolumeContentBaseURLProtocolPrivate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()

	cfg := NewConnectionConfig(WithAPIURL(server.URL+"/api"), WithProtocol(ProtocolPrivate))
	if got := NewVolume("v", "v", "t", "custom.example.com", cfg).contentBaseURL(cfg); got != cfg.GetAPIURL() {
		t.Errorf("ProtocolPrivate base URL = %q, want the gateway API URL %q", got, cfg.GetAPIURL())
	}
	if got := NewVolume("v", "v", "t", "", cfg).contentBaseURL(cfg); got != cfg.GetAPIURL() {
		t.Errorf("ProtocolPrivate base URL without domain = %q", got)
	}
}

// E2B_VOLUME_API_URL is read at config creation and wins over the API URL.
func TestVolumeContentBaseURLEnvVar(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	t.Setenv("E2B_VOLUME_API_URL", server.URL+"/volumeapi")

	cfg := NewConnectionConfig(WithAPIURL(server.URL + "/api"))
	if got := NewVolume("v", "v", "t", "", cfg).contentBaseURL(cfg); got != server.URL+"/volumeapi" {
		t.Errorf("env base URL = %q", got)
	}
}

// Volume IDs and paths with special characters are escaped on the wire.
func TestVolumeEscaping(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var gotVolumePath, gotQueryPath, gotControlPath string
	mux.HandleFunc("/volumecontent/", func(w http.ResponseWriter, r *http.Request) {
		gotVolumePath = r.URL.Path
		gotQueryPath = r.URL.Query().Get("path")
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/volumes/", func(w http.ResponseWriter, r *http.Request) {
		gotControlPath = r.URL.Path
		respondJSON(t, w, http.StatusOK, `{"volumeID":"v","name":"v","token":"tok"}`)
	})
	if _, err := NewVolumeApi(cfg).GetInfo(context.Background(), "vol 1/2"); err != nil {
		t.Fatalf("GetInfo special ID: %v", err)
	}
	if gotControlPath != "/volumes/vol 1/2" {
		t.Errorf("control-plane path = %q", gotControlPath)
	}
	if _, err := NewVolume("vol 1/2", "v", "tok", "", cfg).ReadFile(context.Background(), "/a b/?.txt"); err != nil {
		t.Fatalf("ReadFile special path: %v", err)
	}
	if gotVolumePath != "/volumecontent/vol 1/2/file" || gotQueryPath != "/a b/?.txt" {
		t.Errorf("content path = %q query path = %q", gotVolumePath, gotQueryPath)
	}
}

func TestVolumeWriteFileStreamChunked(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	const payload = "chunked-payload"
	var gotLength int64
	var gotTE string
	mux.HandleFunc("/volumecontent/vol-1/file", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		gotLength = r.ContentLength
		gotTE = strings.Join(r.TransferEncoding, ",")
		data, _ := io.ReadAll(r.Body)
		if string(data) != payload {
			t.Errorf("uploaded %q", data)
		}
		respondJSON(t, w, http.StatusCreated, volumeStatJSON)
	})
	reader := struct{ io.Reader }{io.MultiReader(strings.NewReader("chunked-"), strings.NewReader("payload"))}
	if _, err := NewVolume("vol-1", "v", "tok", "", cfg).WriteFileStream(context.Background(), "/s", reader, nil); err != nil {
		t.Fatalf("WriteFileStream: %v", err)
	}
	if gotLength != -1 || gotTE != "chunked" {
		t.Errorf("ContentLength = %d, Transfer-Encoding = %q; want -1, chunked", gotLength, gotTE)
	}
}

func TestVolumeWriteAndReadStream(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	const payload = "streamed-data"
	mux.HandleFunc("/volumecontent/vol-1/file", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			// strings.Reader has a known length, so net/http sets ContentLength
			// instead of chunking; the chunked path is covered by
			// TestVolumeWriteFileStreamChunked.
			if r.ContentLength != int64(len(payload)) {
				t.Errorf("chunked upload ContentLength = %d", r.ContentLength)
			}
			data, _ := io.ReadAll(r.Body)
			if string(data) != payload {
				t.Errorf("uploaded %q", data)
			}
			respondJSON(t, w, http.StatusCreated, volumeStatJSON)
			return
		}
		_, _ = io.WriteString(w, payload)
	})

	ctx := context.Background()
	vol := NewVolume("vol-1", "v", "tok", "", cfg)
	if _, err := vol.WriteFileStream(ctx, "/s", strings.NewReader(payload), nil); err != nil {
		t.Fatalf("WriteFileStream: %v", err)
	}
	rc, err := vol.ReadFileStream(ctx, "/s", nil)
	if err != nil {
		t.Fatalf("ReadFileStream: %v", err)
	}
	data, err := io.ReadAll(rc)
	rc.Close()
	if err != nil || string(data) != payload {
		t.Errorf("stream = %q, %v", data, err)
	}

	// A JSON body decodes as a stat for the streamed write as well.
	var stat VolumeEntryStat
	if err := json.Unmarshal([]byte(volumeStatJSON), &stat); err != nil || stat.Type != VolumeFileTypeFile {
		t.Errorf("stat fixture = %+v, %v", stat, err)
	}
}

func TestVolumeReadFileStreamIdleTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			_, _ = w.Write([]byte("first"))
			f.Flush()
		}
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()

	cfg := NewConnectionConfig(WithAPIURL(server.URL))
	idle := 50 * time.Millisecond
	rc, err := NewVolume("vol-1", "v", "tok", "", cfg).ReadFileStream(context.Background(), "/f", &VolumeReadOpts{StreamIdleTimeout: &idle})
	if err != nil {
		t.Fatalf("ReadFileStream: %v", err)
	}
	defer rc.Close()

	buf := make([]byte, 32)
	if n, err := rc.Read(buf); n != 5 || err != nil {
		t.Fatalf("first read = %d, %v", n, err)
	}
	started := time.Now()
	// The server sends nothing more; the idle timeout must end the read with a
	// distinguishable error, not a bare context cancellation.
	_, err = io.ReadAll(rc)
	var idleErr *VolumeStreamIdleTimeoutError
	if !errors.As(err, &idleErr) || idleErr.Idle != idle {
		t.Fatalf("read error = %v, want *VolumeStreamIdleTimeoutError", err)
	}
	if !os.IsTimeout(err) || idleErr.Error() != "Stream idle for 50ms" {
		t.Errorf("idle error = %q, IsTimeout = %v", idleErr.Error(), os.IsTimeout(err))
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("idle timeout took %v", elapsed)
	}
}

// The idle timeout bounds the wait for a chunk only; a pause before the first
// Read must not cancel the stream. The server keeps the response open until
// the client has paused, so the chunk cannot be buffered beforehand.
func TestVolumeReadFileStreamIdleTimerStartsOnFirstRead(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-release
		_, _ = io.WriteString(w, "first")
	}))
	defer func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	}()

	cfg := NewConnectionConfig(WithAPIURL(server.URL))
	idle := 50 * time.Millisecond
	rc, err := NewVolume("vol-1", "v", "tok", "", cfg).ReadFileStream(context.Background(), "/f", &VolumeReadOpts{StreamIdleTimeout: &idle})
	if err != nil {
		t.Fatalf("ReadFileStream: %v", err)
	}
	defer rc.Close()
	time.Sleep(3 * idle)
	releaseOnce.Do(func() { close(release) })
	data, err := io.ReadAll(rc)
	if err != nil || string(data) != "first" {
		t.Errorf("stream = %q, %v; want the data after a pause before the first Read", data, err)
	}
}
