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
	// The Agents-specific connect route: a pure lookup by volume ID that
	// returns name and volumeID only (no token).
	mux.HandleFunc("/volumes/connect", func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		data, _ := io.ReadAll(r.Body)
		gotBody = strings.TrimSpace(string(data))
		if strings.Contains(gotBody, `"missing"`) {
			respondJSON(t, w, http.StatusNotFound, `{"code":404,"message":"Volume not found"}`)
			return
		}
		respondJSON(t, w, http.StatusOK, `{"volumeID":"vol-1","name":"my-volume"}`)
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

	// connect goes through POST /volumes/connect with the ID in the body.
	connected, err := api.Connect(ctx, "vol-1")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if gotPath != "/volumes/connect" || gotMethod != http.MethodPost || gotBody != `{"name":"vol-1"}` {
		t.Errorf("Connect request = %s %s %s", gotMethod, gotPath, gotBody)
	}
	if connected.VolumeID != "vol-1" || connected.Name != "my-volume" || connected.Token != "" {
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
	cfg, mux := newVolumeTestServer(t)
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		respondJSON(t, w, http.StatusOK, `null`)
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

func TestVolumeWriteAndReadStream(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	const payload = "streamed-data"
	mux.HandleFunc("/volumecontent/vol-1/file", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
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
