package e2b

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

	vol, err := api.Create(ctx, "my-volume", nil)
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

// Create sends the Agents storage options as the raw x-e2b-kruise-volume-*
// headers and omits the ones left unset.
func TestVolumeApiCreateHeaders(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	var got http.Header
	mux.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		respondJSON(t, w, http.StatusCreated, `{"volumeID":"vol-1","name":"my-volume"}`)
	})

	if _, err := NewVolumeApi(cfg).Create(context.Background(), "my-volume", nil); err != nil {
		t.Fatalf("Create: %v", err)
	}
	for _, name := range []string{"x-e2b-kruise-volume-storage-class", "x-e2b-kruise-volume-access-mode", "x-e2b-kruise-volume-size", "x-e2b-kruise-volume-wait-success-seconds"} {
		if got.Get(name) != "" {
			t.Errorf("unset option %s sent as %q", name, got.Get(name))
		}
	}

	// The Agents storage options are passed as the raw x-e2b-kruise-volume-*
	// headers, like the Python SDK.
	_, err := NewVolumeApi(cfg).Create(context.Background(), "my-volume", map[string]string{
		"x-e2b-kruise-volume-storage-class":        "standard",
		"x-e2b-kruise-volume-access-mode":          "ReadWriteMany",
		"x-e2b-kruise-volume-size":                 "10Gi",
		"x-e2b-kruise-volume-wait-success-seconds": "30",
	})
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
		_, err := NewVolumeApi(cfg).Create(context.Background(), "v", nil)
		if err == nil || !tc.check(err) {
			t.Errorf("status %d: error = %v", tc.status, err)
		}
	}
}

// Every content operation returns ErrVolumeContentUnsupported without sending
// a request: the Agents server does not serve /volumecontent yet.
func TestVolumeContentUnsupported(t *testing.T) {
	cfg, mux := newVolumeTestServer(t)
	mux.HandleFunc("/volumecontent/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("content request sent: %s %s", r.Method, r.URL.Path)
	})
	vol := NewVolume("vol-1", "v", "tok", "", cfg)
	ctx := context.Background()

	checks := map[string]func() error{
		"GetInfo":         func() error { _, err := vol.GetInfo(ctx, "/f"); return err },
		"List":            func() error { _, err := vol.List(ctx, "/", 1); return err },
		"MakeDir":         func() error { _, err := vol.MakeDir(ctx, "/d", nil); return err },
		"UpdateMetadata":  func() error { _, err := vol.UpdateMetadata(ctx, "/f", VolumeMetadataOpts{}); return err },
		"Remove":          func() error { return vol.Remove(ctx, "/f") },
		"ReadFile":        func() error { _, err := vol.ReadFile(ctx, "/f"); return err },
		"ReadFileStream":  func() error { _, err := vol.ReadFileStream(ctx, "/f", nil); return err },
		"WriteFile":       func() error { _, err := vol.WriteFile(ctx, "/f", nil, nil); return err },
		"WriteFileStream": func() error { _, err := vol.WriteFileStream(ctx, "/f", nil, nil); return err },
		"Exists":          func() error { _, err := vol.Exists(ctx, "/f"); return err },
	}
	for name, check := range checks {
		if err := check(); !errors.Is(err, ErrVolumeContentUnsupported) {
			t.Errorf("%s error = %v, want ErrVolumeContentUnsupported", name, err)
		}
	}
}
