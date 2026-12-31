package e2b

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestSandboxApiUpdateNetwork(t *testing.T) {
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{}`)
	})
	allowInternet := true
	err := NewSandboxApi(config).UpdateNetwork(context.Background(), "sbx-1", SandboxNetworkUpdate{
		AllowOut:            []string{"10.0.0.0/8"},
		DenyOut:             []string{"10.1.0.0/16"},
		Rules:               map[string][]SandboxNetworkRule{"example.com": {{Transform: &SandboxNetworkTransform{Headers: map[string]string{"X-Token": "secret"}}}}},
		AllowInternetAccess: &allowInternet,
	})
	if err != nil {
		t.Fatalf("UpdateNetwork() error = %v", err)
	}

	recorded := nextManagementRequest(t, requests)
	if recorded.Method != http.MethodPut || recorded.Path != "/sandboxes/sbx-1/network" {
		t.Errorf("request = %s %s, want PUT /sandboxes/sbx-1/network", recorded.Method, recorded.Path)
	}
	if got, want := recorded.Header.Get("Content-Type"), "application/json"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if got, want := recorded.Header.Get("X-API-Key"), "test-api-key"; got != want {
		t.Errorf("X-API-Key = %q, want %q", got, want)
	}
	wantBody := map[string]interface{}{
		"allowOut":              []interface{}{"10.0.0.0/8"},
		"denyOut":               []interface{}{"10.1.0.0/16"},
		"allow_internet_access": true,
		"rules": map[string]interface{}{
			"example.com": []interface{}{
				map[string]interface{}{"transform": map[string]interface{}{"headers": map[string]interface{}{"X-Token": "secret"}}},
			},
		},
	}
	if !reflect.DeepEqual(recorded.Body, wantBody) {
		t.Errorf("request body = %v, want %v", recorded.Body, wantBody)
	}
}

func TestSandboxApiUpdateNetworkOmitsEmptyFields(t *testing.T) {
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNoContent, ``)
	})

	if err := NewSandboxApi(config).UpdateNetwork(context.Background(), "sbx-1", SandboxNetworkUpdate{AllowOut: []string{"10.0.0.0/8"}}); err != nil {
		t.Fatalf("UpdateNetwork() error = %v", err)
	}

	// Only the fields that were set are sent.
	wantBody := map[string]interface{}{"allowOut": []interface{}{"10.0.0.0/8"}}
	if got := nextManagementRequest(t, requests).Body; !reflect.DeepEqual(got, wantBody) {
		t.Errorf("request body = %v, want %v", got, wantBody)
	}
}

func TestSandboxApiUpdateNetworkReplacesTheWholeConfiguration(t *testing.T) {
	// The update replaces the egress configuration as a whole: an empty
	// update sends {} and clears everything on the server. A nil and an empty
	// Rules map are the same request — `omitempty` drops both — so leaving
	// the rules out clears them too; the existing ones can only be kept by
	// sending them again.
	for _, tc := range []struct {
		name   string
		update SandboxNetworkUpdate
		want   string
	}{
		{name: "empty update clears everything", update: SandboxNetworkUpdate{}, want: `{}`},
		{name: "nil rules are left out", update: SandboxNetworkUpdate{AllowOut: []string{"10.0.0.0/8"}}, want: `{"allowOut":["10.0.0.0/8"]}`},
		{name: "empty rules are left out like nil ones", update: SandboxNetworkUpdate{
			AllowOut: []string{"10.0.0.0/8"},
			Rules:    map[string][]SandboxNetworkRule{},
		}, want: `{"allowOut":["10.0.0.0/8"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusNoContent, ``)
			})

			if err := NewSandboxApi(config).UpdateNetwork(context.Background(), "sbx-1", tc.update); err != nil {
				t.Fatalf("UpdateNetwork() error = %v", err)
			}

			var want map[string]interface{}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if got := nextManagementRequest(t, requests).Body; !reflect.DeepEqual(got, want) {
				t.Errorf("request body = %v, want %v", got, want)
			}
		})
	}
}

func TestSandboxApiUpdateNetworkErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{name: "not found", status: http.StatusNotFound, body: `{"message":"Sandbox not found: sbx-1"}`, wantErr: "sandbox sbx-1 not found"},
		{name: "cannot be updated", status: http.StatusConflict, body: `{"message":"sandbox is paused"}`, wantErr: "failed to update network: status 409: sandbox is paused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, _ := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.status, tc.body)
			})

			err := NewSandboxApi(config).UpdateNetwork(context.Background(), "sbx-1", SandboxNetworkUpdate{})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("UpdateNetwork() error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestSandboxUpdateNetwork(t *testing.T) {
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{}`)
	})
	sb := newSandbox(config, NewSandboxApi(config), "sbx-1", "", "tpl-1", "0.1.1")

	if err := sb.UpdateNetwork(context.Background(), SandboxNetworkUpdate{DenyOut: []string{"10.1.0.0/16"}}); err != nil {
		t.Fatalf("UpdateNetwork() error = %v", err)
	}

	recorded := nextManagementRequest(t, requests)
	if recorded.Method != http.MethodPut || recorded.Path != "/sandboxes/sbx-1/network" {
		t.Errorf("request = %s %s, want PUT /sandboxes/sbx-1/network", recorded.Method, recorded.Path)
	}
	var want map[string]interface{}
	if err := json.Unmarshal([]byte(`{"denyOut":["10.1.0.0/16"]}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(recorded.Body, want) {
		t.Errorf("request body = %v, want %v", recorded.Body, want)
	}
}
