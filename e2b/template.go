package e2b

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/openkruise/agents-api/e2b/api"
)

// TemplateBuild describes one build of a template.
// The fields mirror the JSON response of the management API; unknown fields are ignored.
type TemplateBuild struct {
	BuildID     string     `json:"buildID"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
	CpuCount    int32      `json:"cpuCount"`
	MemoryMB    int32      `json:"memoryMB"`
	DiskSizeMB  *int32     `json:"diskSizeMB"`
	EnvdVersion string     `json:"envdVersion"`
}

// TemplateInfo represents a template as returned by TemplateApi.List.
// The fields mirror the JSON response of the management API; unknown fields are ignored.
type TemplateInfo struct {
	TemplateID    string     `json:"templateID"`
	BuildID       string     `json:"buildID"`
	Names         []string   `json:"names"`
	Public        bool       `json:"public"`
	BuildStatus   string     `json:"buildStatus"`
	CpuCount      int32      `json:"cpuCount"`
	MemoryMB      int32      `json:"memoryMB"`
	DiskSizeMB    int32      `json:"diskSizeMB"`
	EnvdVersion   string     `json:"envdVersion"`
	BuildCount    int32      `json:"buildCount"`
	SpawnCount    int64      `json:"spawnCount"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	LastSpawnedAt *time.Time `json:"lastSpawnedAt"`
}

// TemplateDetail represents a template together with its builds, as returned by TemplateApi.GetInfo.
// The fields mirror the JSON response of the management API; unknown fields are ignored.
type TemplateDetail struct {
	TemplateID    string          `json:"templateID"`
	Names         []string        `json:"names"`
	Public        bool            `json:"public"`
	SpawnCount    int64           `json:"spawnCount"`
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
	LastSpawnedAt *time.Time      `json:"lastSpawnedAt"`
	Builds        []TemplateBuild `json:"builds"`
}

// TemplateApi provides template management operations: list, get and delete.
type TemplateApi struct {
	config    *ConnectionConfig
	apiClient *api.APIClient
}

// NewTemplateApi creates a new TemplateApi instance.
func NewTemplateApi(config *ConnectionConfig) *TemplateApi {
	return &TemplateApi{
		config:    config,
		apiClient: config.NewAPIClient(),
	}
}

// List lists the templates of the team.
// Kruise Agents returns every template in a single response, so the result is not paginated.
func (t *TemplateApi) List(ctx context.Context) ([]TemplateInfo, error) {
	var templates []TemplateInfo
	if err := t.getJSON(ctx, "/templates", &templates); err != nil {
		return nil, fmt.Errorf("failed to list templates: %w", err)
	}
	return templates, nil
}

// GetInfo retrieves a template together with its builds.
func (t *TemplateApi) GetInfo(ctx context.Context, templateID string) (*TemplateDetail, error) {
	var template TemplateDetail
	if err := t.getJSON(ctx, "/templates/"+url.PathEscape(templateID), &template); err != nil {
		if isErrorStatus(err, http.StatusNotFound) {
			return nil, fmt.Errorf("template %s not found", templateID)
		}
		return nil, fmt.Errorf("failed to get template: %w", err)
	}
	return &template, nil
}

// Delete deletes a template or a snapshot.
// Returns true if the template was deleted, false if it was not found.
func (t *TemplateApi) Delete(ctx context.Context, templateID string) (bool, error) {
	httpResp, err := t.apiClient.TemplatesApi.TemplatesTemplateIDDelete(ctx, templateID).Execute()
	if err != nil {
		if httpResp != nil && httpResp.StatusCode == http.StatusNotFound {
			return false, nil
		}
		return false, fmt.Errorf("failed to delete template: %w", err)
	}

	return true, nil
}

// getJSON fetches a management API resource and decodes its JSON body into out.
//
// The template reads bypass the generated client on purpose: it declares the
// build status as a closed enum, while the server can report a status outside
// of it (Kruise Agents reports "deleting" for a template being deleted), which
// would fail the decoding of the whole response.
func (t *TemplateApi) getJSON(ctx context.Context, resource string, out interface{}) error {
	return sendManagementRequest(ctx, t.apiClient.GetConfig(), http.MethodGet, resource, nil, out)
}

// sendManagementRequest sends a request to the management API and decodes a
// 2xx JSON body into out. It carries the API key and the other default headers
// of the configuration, like the generated client does.
func sendManagementRequest(ctx context.Context, cfg *api.Configuration, method, resource string, payload io.Reader, out interface{}) error {
	baseURL, err := cfg.ServerURLWithContext(ctx, "")
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, method, baseURL+resource, payload)
	if err != nil {
		return err
	}
	for name, value := range cfg.DefaultHeader {
		req.Header.Set(name, value)
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return &statusError{code: resp.StatusCode, body: body}
	}
	if out == nil {
		return nil
	}

	return json.Unmarshal(body, out)
}

// statusError reports a non-2xx management API response.
type statusError struct {
	code int
	body []byte
}

// Error prefers the message of the JSON error body over the bare status code.
func (e *statusError) Error() string {
	var payload struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(e.body, &payload) == nil && payload.Message != "" {
		return fmt.Sprintf("status %d: %s", e.code, payload.Message)
	}
	return fmt.Sprintf("status %d", e.code)
}

// isErrorStatus reports whether err was caused by a management API response with the given status code.
func isErrorStatus(err error, code int) bool {
	var statusErr *statusError
	return errors.As(err, &statusErr) && statusErr.code == code
}
