package e2b

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// managementRequest records one request received by a fake management API.
type managementRequest struct {
	Method string
	Path   string
	Query  url.Values
	Header http.Header
	Body   map[string]interface{}
}

// newManagementTestConfig starts a fake management API and returns a connection
// config pointing at it. The requests are delivered on the returned channel in
// the order they were received.
func newManagementTestConfig(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) (*ConnectionConfig, <-chan managementRequest) {
	t.Helper()

	requests := make(chan managementRequest, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read the request body: %v", err)
		}
		recorded := managementRequest{
			Method: r.Method,
			Path:   r.URL.Path,
			Query:  r.URL.Query(),
			Header: r.Header.Clone(),
		}
		if len(body) > 0 {
			if err := json.Unmarshal(body, &recorded.Body); err != nil {
				t.Errorf("request body is not JSON: %q", body)
			}
		}
		requests <- recorded

		w.Header().Set("Content-Type", "application/json")
		handler(w, r)
	}))
	t.Cleanup(server.Close)

	return NewConnectionConfig(
		WithAPIURL(server.URL),
		WithAPIKey("test-api-key"),
	), requests
}

func nextManagementRequest(t *testing.T, requests <-chan managementRequest) managementRequest {
	t.Helper()

	select {
	case recorded := <-requests:
		return recorded
	default:
		t.Fatalf("the management API did not receive a request")
		return managementRequest{}
	}
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.WriteHeader(status)
	if _, err := io.WriteString(w, body); err != nil {
		return
	}
}

func TestSandboxApiCreateSnapshot(t *testing.T) {
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusCreated, `{"snapshotID":"snap-1","names":["team/snap-1"]}`)
	})
	api := NewSandboxApi(config)

	// Without a name the request still carries a JSON object: the management
	// API rejects an empty body.
	snapshot, err := api.CreateSnapshot(context.Background(), "sbx-1")
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}
	if got, want := snapshot.SnapshotID, "snap-1"; got != want {
		t.Errorf("SnapshotID = %q, want %q", got, want)
	}
	if len(snapshot.Names) != 1 || snapshot.Names[0] != "team/snap-1" {
		t.Errorf("Names = %v, want [team/snap-1]", snapshot.Names)
	}

	recorded := nextManagementRequest(t, requests)
	if recorded.Method != http.MethodPost || recorded.Path != "/sandboxes/sbx-1/snapshots" {
		t.Errorf("request = %s %s, want POST /sandboxes/sbx-1/snapshots", recorded.Method, recorded.Path)
	}
	if recorded.Body == nil {
		t.Errorf("request body = <empty>, want a JSON object")
	}
	if got := recorded.Header.Get("X-API-Key"); got != "test-api-key" {
		t.Errorf("X-API-Key = %q, want test-api-key", got)
	}

	// A name is forwarded in the request body.
	if _, err := api.CreateSnapshot(context.Background(), "sbx-1", CreateSnapshotOpts{Name: "my-snapshot"}); err != nil {
		t.Fatalf("CreateSnapshot(name) error = %v", err)
	}
	if got := nextManagementRequest(t, requests).Body["name"]; got != "my-snapshot" {
		t.Errorf("body name = %v, want my-snapshot", got)
	}
}

func TestSandboxApiCreateSnapshotSandboxNotFound(t *testing.T) {
	config, _ := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, `{"message":"Sandbox not found"}`)
	})

	_, err := NewSandboxApi(config).CreateSnapshot(context.Background(), "missing")
	if err == nil || !strings.Contains(err.Error(), "sandbox missing not found") {
		t.Errorf("CreateSnapshot() error = %v, want sandbox missing not found", err)
	}
}

func TestSandboxApiListSnapshots(t *testing.T) {
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-next-token", "token-2")
		writeJSON(w, http.StatusOK, `[{"snapshotID":"snap-1","names":[]},{"snapshotID":"snap-2","names":["a","b"]}]`)
	})
	api := NewSandboxApi(config)

	result, err := api.ListSnapshots(context.Background(), ListSnapshotsOpts{
		SandboxID: "sbx-1",
		NextToken: "token-1",
		Limit:     2,
	})
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if got, want := len(result.Snapshots), 2; got != want {
		t.Fatalf("len(Snapshots) = %d, want %d", got, want)
	}
	if got, want := result.Snapshots[0].SnapshotID, "snap-1"; got != want {
		t.Errorf("Snapshots[0].SnapshotID = %q, want %q", got, want)
	}
	if got, want := result.Snapshots[1].Names, []string{"a", "b"}; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Snapshots[1].Names = %v, want %v", got, want)
	}
	if got, want := result.NextToken, "token-2"; got != want {
		t.Errorf("NextToken = %q, want %q", got, want)
	}

	recorded := nextManagementRequest(t, requests)
	if recorded.Method != http.MethodGet || recorded.Path != "/snapshots" {
		t.Errorf("request = %s %s, want GET /snapshots", recorded.Method, recorded.Path)
	}
	for name, want := range map[string]string{"sandboxID": "sbx-1", "nextToken": "token-1", "limit": "2"} {
		if got := recorded.Query.Get(name); got != want {
			t.Errorf("query %s = %q, want %q", name, got, want)
		}
	}

	// Without options no filter is sent and an exhausted list has no next token.
	result, err = api.ListSnapshots(context.Background())
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if got := len(result.Snapshots); got != 2 {
		t.Errorf("len(Snapshots) = %d, want 2", got)
	}
	if got := result.NextToken; got != "token-2" {
		t.Errorf("NextToken = %q, want token-2", got)
	}
	if got := nextManagementRequest(t, requests).Query.Encode(); got != "" {
		t.Errorf("query = %q, want empty", got)
	}
}

func TestSandboxSnapshotMethods(t *testing.T) {
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			writeJSON(w, http.StatusCreated, `{"snapshotID":"snap-1","names":[]}`)
		default:
			writeJSON(w, http.StatusOK, `[{"snapshotID":"snap-1","names":[]}]`)
		}
	})
	sandbox := newSandbox(config, NewSandboxApi(config), "sbx-1", "envd-token", "tpl-1", "0.1.1")

	snapshot, err := sandbox.CreateSnapshot(context.Background(), CreateSnapshotOpts{Name: "my-snapshot"})
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}
	if got, want := snapshot.SnapshotID, "snap-1"; got != want {
		t.Errorf("SnapshotID = %q, want %q", got, want)
	}
	if got, want := nextManagementRequest(t, requests).Path, "/sandboxes/sbx-1/snapshots"; got != want {
		t.Errorf("request path = %q, want %q", got, want)
	}

	// The list is always scoped to this sandbox, as in the official SDK.
	result, err := sandbox.ListSnapshots(context.Background(), ListSnapshotsOpts{SandboxID: "sbx-other", Limit: 5})
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if got, want := len(result.Snapshots), 1; got != want {
		t.Errorf("len(Snapshots) = %d, want %d", got, want)
	}
	recorded := nextManagementRequest(t, requests)
	if got, want := recorded.Query.Get("sandboxID"), "sbx-1"; got != want {
		t.Errorf("query sandboxID = %q, want %q", got, want)
	}
	if got, want := recorded.Query.Get("limit"), "5"; got != want {
		t.Errorf("query limit = %q, want %q", got, want)
	}
}
