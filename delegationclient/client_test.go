/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package delegationclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openkruise/agents-api/delegationclient"
)

// Keep the mock endpoints and JSON keys independent of the client's wire types.
const (
	exchangePath = "/oauth2/exchange-principal-token"
	resourcePath = "/oauth2/get-resource-oauth2-token"
)

func TestSharedClientIsolatesUsersAndObservesFileRotation(t *testing.T) {
	var exchanges atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+exchangePath, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]string
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode exchange: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(req) != 1 || req["userToken"] == "" {
			t.Error("exchange must send only the userToken field")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		exchanges.Add(1)
		workload, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			t.Error("exchange must authenticate with the Agent Token as a Bearer token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeExchange(t, w, workload+":"+req["userToken"])
	})
	mux.HandleFunc("POST "+resourcePath, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode resource request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(req) != 2 || string(req["credential_provider_name"]) != `"github"` || string(req["requested_scopes"]) != `["repo"]` {
			t.Error("resource request must send credential_provider_name and requested_scopes")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		principal, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			t.Error("resource request must authenticate with the Principal Token as a Bearer token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeResource(t, w, principal)
	})
	client, path := newClient(t, mux)
	for _, round := range []struct {
		name  string
		alice string
		bob   string
		calls int32
	}{
		{"initial", "agent-1:id-alice", "agent-1:id-bob", 2},
		{"cached", "agent-1:id-alice", "agent-1:id-bob", 2},
		{"rotated", "agent-2:id-alice", "agent-2:id-bob", 4},
	} {
		t.Run(round.name, func(t *testing.T) {
			if round.name == "rotated" {
				if err := os.WriteFile(path+".new", []byte("agent-2\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".new", path); err != nil {
					t.Fatal(err)
				}
			}
			t.Run("users", func(t *testing.T) {
				for _, user := range []struct{ name, want string }{{"alice", round.alice}, {"bob", round.bob}} {
					t.Run(user.name, func(t *testing.T) {
						t.Parallel()
						ctx := delegationclient.WithUserSession(t.Context(), delegationclient.UserSession{ID: "session-" + user.name, IDToken: delegationclient.Sensitive("id-" + user.name)})
						result, err := client.GetResourceOAuth2Token(ctx, "github", "repo")
						if err != nil {
							t.Fatal(err)
						}
						if result.Kind != delegationclient.TokenReady || result.AccessToken != delegationclient.Sensitive(user.want) {
							t.Errorf("unexpected resource result for %s", user.name)
						}
						if result.TokenType != "Bearer" || !slices.Equal(result.GrantedScopes, []string{"repo"}) ||
							result.ExpiresAt == nil || result.RequestID != "resource-request" {
							t.Error("resource result did not decode the token metadata")
						}
					})
				}
			})
			if got := exchanges.Load(); got != round.calls {
				t.Errorf("exchanges: got %d, want %d", got, round.calls)
			}
		})
	}
}

func TestLogoutDoesNotDiscardAnotherUsersInFlightPrincipal(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var exchanges atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+exchangePath, func(w http.ResponseWriter, r *http.Request) {
		if exchanges.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		writeExchange(t, w, "bob-principal")
	})
	mux.HandleFunc("POST "+resourcePath, func(w http.ResponseWriter, _ *http.Request) {
		writeResource(t, w, "bob-resource")
	})
	client, _ := newClient(t, mux)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = delegationclient.WithUserSession(ctx, delegationclient.UserSession{ID: "bob-session", IDToken: "bob-id"})
	done := make(chan error, 1)
	go func() {
		_, err := client.GetResourceOAuth2Token(ctx, "github")
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		close(release)
		t.Fatal("Bob's exchange did not start")
	}
	client.ClearUserSession("alice-session")
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	result, err := client.GetResourceOAuth2Token(ctx, "github")
	if err != nil || result == nil || result.AccessToken != "bob-resource" {
		t.Fatalf("Bob's session must stay usable: %v", err)
	}
	if got := exchanges.Load(); got != 1 {
		t.Errorf("Alice's logout discarded Bob's principal: got %d exchanges, want 1", got)
	}
}

func TestLogoutSeparatesNewRequestsFromAnOldExchange(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{}, 1)
	defer close(release)
	var exchanges atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+exchangePath, func(w http.ResponseWriter, r *http.Request) {
		call := exchanges.Add(1)
		if call == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		writeExchange(t, w, fmt.Sprintf("principal-%d", call))
	})
	mux.HandleFunc("POST "+resourcePath, func(w http.ResponseWriter, r *http.Request) {
		writeResource(t, w, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	})
	client, _ := newClient(t, mux)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = delegationclient.WithUserSession(ctx, delegationclient.UserSession{ID: "session", IDToken: "id-token"})
	done := make(chan struct {
		result *delegationclient.ResourceResult
		err    error
	}, 1)
	go func() {
		result, err := client.GetResourceOAuth2Token(ctx, "github")
		done <- struct {
			result *delegationclient.ResourceResult
			err    error
		}{result, err}
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("original exchange did not start")
	}
	client.ClearUserSession("session")
	result, err := client.GetResourceOAuth2Token(ctx, "github")
	if err != nil || result == nil || result.AccessToken != "principal-2" {
		t.Fatalf("new request joined the logged-out exchange: %v", err)
	}
	release <- struct{}{}
	first := <-done
	if first.err != nil || first.result == nil || first.result.AccessToken != "principal-1" {
		t.Fatalf("original caller did not finish its own exchange: %v", first.err)
	}
	result, err = client.GetResourceOAuth2Token(ctx, "github")
	if err != nil || result == nil || result.AccessToken != "principal-2" {
		t.Fatalf("old exchange replaced the new session's cached principal: %v", err)
	}
	if got := exchanges.Load(); got != 2 {
		t.Errorf("exchanges: got %d, want 2", got)
	}
}

func TestResourceRetryIsLimitedToOneUnauthorizedResponse(t *testing.T) {
	for _, tt := range []struct {
		name   string
		first  int
		second int
		calls  int32
		status int
	}{
		{"stale principal", http.StatusUnauthorized, http.StatusOK, 2, 0},
		{"still unauthorized", http.StatusUnauthorized, http.StatusUnauthorized, 2, http.StatusUnauthorized},
		{"forbidden", http.StatusForbidden, 0, 1, http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var exchanges, resources atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("POST "+exchangePath, func(w http.ResponseWriter, _ *http.Request) {
				writeExchange(t, w, fmt.Sprintf("principal-%d", exchanges.Add(1)))
			})
			mux.HandleFunc("POST "+resourcePath, func(w http.ResponseWriter, r *http.Request) {
				call := resources.Add(1)
				if r.Header.Get("Authorization") != fmt.Sprintf("Bearer principal-%d", call) {
					t.Error("resource request did not use the expected principal")
				}
				switch {
				case call == 1:
					w.WriteHeader(tt.first)
				case call == 2 && tt.second == http.StatusOK:
					writeResource(t, w, "resource-token")
				case call == 2 && tt.second != 0:
					w.WriteHeader(tt.second)
				default:
					t.Error("unexpected resource retry")
					w.WriteHeader(http.StatusInternalServerError)
				}
			})
			client, _ := newClient(t, mux)
			ctx := delegationclient.WithUserSession(t.Context(), delegationclient.UserSession{ID: "session", IDToken: "id-token"})
			result, err := client.GetResourceOAuth2Token(ctx, "github")
			if tt.status == 0 {
				if err != nil || result.Kind != delegationclient.TokenReady || result.AccessToken != "resource-token" {
					t.Fatalf("expected resource token after a new exchange: %v", err)
				}
			} else {
				var response *delegationclient.ResponseError
				if !errors.As(err, &response) || response.Status != tt.status {
					t.Errorf("got %v, want HTTP %d", err, tt.status)
				}
			}
			if exchanges.Load() != tt.calls || resources.Load() != tt.calls {
				t.Errorf("got %d exchanges and %d resource requests; want %d each", exchanges.Load(), resources.Load(), tt.calls)
			}
		})
	}
}

func TestWaitStopsWithoutRequestsWhenWindowClosed(t *testing.T) {
	client, _ := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("closed authorization window must not send requests")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	for _, tt := range []struct {
		name     string
		expires  time.Time
		canceled bool
		wantErr  error
	}{
		{"expired authorization", time.Now().Add(-time.Minute), false, delegationclient.ErrAuthorizationExpired},
		{"canceled caller", time.Now().Add(time.Minute), true, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.canceled {
				cancel()
			}
			_, err := client.WaitForResourceOAuth2Token(ctx, "github", &delegationclient.ResourceResult{
				Kind: delegationclient.AuthorizationRequired, ExpiresAt: &tt.expires,
			})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("wait error: got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestWaitPollsWithOriginalPrincipal(t *testing.T) {
	for _, tt := range []struct {
		name    string
		status  int
		cleared bool
	}{
		{"agent file rotated", http.StatusOK, false},
		{"principal rejected", http.StatusUnauthorized, false},
		{"session cleared", 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var exchanges, resources atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("POST "+exchangePath, func(w http.ResponseWriter, _ *http.Request) {
				writeExchange(t, w, fmt.Sprintf("principal-%d", exchanges.Add(1)))
			})
			mux.HandleFunc("POST "+resourcePath, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer principal-1" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				if resources.Add(1) == 1 {
					err := json.NewEncoder(w).Encode(map[string]any{
						"authorization_required": map[string]any{
							"authorization_url": "https://identity.example/oauth2/start?launch=fixture",
							"expires_at":        time.Now().Add(time.Minute),
						},
					})
					if err != nil {
						t.Errorf("write authorization reply: %v", err)
					}
					return
				}
				if tt.status == http.StatusOK {
					writeResource(t, w, "resource-token")
					return
				}
				w.WriteHeader(tt.status)
			})
			client, path := newClient(t, mux)
			ctx := delegationclient.WithUserSession(t.Context(), delegationclient.UserSession{ID: "session", IDToken: "id-token"})
			pending, err := client.GetResourceOAuth2Token(ctx, "github", "repo:status")
			if err != nil || pending.Kind != delegationclient.AuthorizationRequired {
				t.Fatalf("expected authorization required: %v", err)
			}
			if tt.status == http.StatusOK {
				if err := os.WriteFile(path+".new", []byte("agent-2\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".new", path); err != nil {
					t.Fatal(err)
				}
			}
			if tt.cleared {
				client.ClearUserSession("session")
			}
			got, err := client.WaitForResourceOAuth2Token(ctx, "github", pending, "repo:status")
			if tt.cleared {
				if err == nil || got != nil {
					t.Error("cleared session must stop waiting for authorization")
				}
			} else if tt.status == http.StatusOK {
				if err != nil || got.Kind != delegationclient.TokenReady || got.AccessToken != "resource-token" {
					t.Errorf("expected token under the original principal: %v", err)
				}
			} else {
				var response *delegationclient.ResponseError
				if !errors.As(err, &response) || response.Status != tt.status {
					t.Errorf("got %v, want HTTP %d", err, tt.status)
				}
			}
			wantResources := int32(2)
			if tt.cleared {
				wantResources = 1
			}
			if exchanges.Load() != 1 || resources.Load() != wantResources {
				t.Errorf("got %d exchanges and %d resource requests; want one exchange and %d resource requests", exchanges.Load(), resources.Load(), wantResources)
			}
		})
	}
}

func newClient(t *testing.T, handler http.Handler) (*delegationclient.Client, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent-token")
	if err := os.WriteFile(path, []byte("agent-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	client, err := delegationclient.NewClient(delegationclient.WithEndpoint(server.URL), delegationclient.WithHTTPClient(server.Client()), delegationclient.WithAgentTokenSource(delegationclient.FileAgentTokenSource(path)))
	if err != nil {
		t.Fatal(err)
	}
	return client, path
}

func writeExchange(t *testing.T, w http.ResponseWriter, token string) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(map[string]any{
		"accessToken":           token,
		"accessTokenExpiration": time.Now().Add(time.Hour),
		"requestId":             "exchange-request",
	}); err != nil {
		t.Errorf("write exchange reply: %v", err)
	}
}

func writeResource(t *testing.T, w http.ResponseWriter, token string) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(map[string]any{
		"ready": map[string]any{
			"access_token":   token,
			"token_type":     "Bearer",
			"expires_at":     time.Now().Add(time.Hour),
			"granted_scopes": []string{"repo"},
		},
		"request_id": "resource-request",
	}); err != nil {
		t.Errorf("write resource reply: %v", err)
	}
}
