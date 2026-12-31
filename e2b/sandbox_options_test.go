package e2b

import (
	"context"
	"net/http"
	"testing"
)

func TestWithSecureIsANoOp(t *testing.T) {
	// The deprecated WithSecure option is a real no-op: the create request
	// carries no `secure` field whatever value it is given. CreateSandboxOpts
	// .Secure stays the way to put the field on the wire for a deployment
	// that still needs it.
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{"sandboxID":"sbx-1","templateID":"tpl-1","envdVersion":"0.1.1"}`)
	})

	if _, err := Create(context.Background(), "tpl-1",
		WithConfig(WithAPIURL(config.APIURL), WithAPIKey("test-api-key")),
		WithSecure(true)); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	recorded := nextManagementRequest(t, requests)
	if recorded.Method != http.MethodPost || recorded.Path != "/sandboxes" {
		t.Fatalf("request = %s %s, want POST /sandboxes", recorded.Method, recorded.Path)
	}
	if _, present := recorded.Body["secure"]; present {
		t.Errorf("request body carries a secure field: %v", recorded.Body)
	}
	if got, want := recorded.Body["templateID"], "tpl-1"; got != want {
		t.Errorf("templateID = %v, want %v (the other options still apply)", got, want)
	}

	if _, err := NewSandboxApi(config).CreateSandbox(context.Background(), CreateSandboxOpts{Template: "tpl-1", Secure: true}); err != nil {
		t.Fatalf("CreateSandbox() error = %v", err)
	}
	if got := nextManagementRequest(t, requests).Body["secure"]; got != true {
		t.Errorf("CreateSandboxOpts.Secure = %v, want it sent as true", got)
	}
}
