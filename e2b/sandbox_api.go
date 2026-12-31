package e2b

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/openkruise/agents-api/e2b/api"
)

// SandboxInfo represents information about a sandbox.
type SandboxInfo struct {
	SandboxID    string
	TemplateID   string
	Alias        string
	ClientID     string
	StartedAt    time.Time
	EndAt        time.Time
	CpuCount     int32
	MemoryMB     int32
	DiskSizeMB   int32
	EnvdVersion  string
	Metadata     map[string]string
	State        string
	VolumeMounts []api.SandboxVolumeMount
}

// ListResult represents the result of a list operation with pagination support.
type ListResult struct {
	Sandboxes []SandboxInfo
	NextToken string
}

// SandboxMetrics represents sandbox resource metrics.
type SandboxMetrics struct {
	CpuCount   int32
	CpuUsedPct float64
	MemTotal   int64
	MemUsed    int64
	DiskTotal  int64
	DiskUsed   int64
	Timestamp  int64
}

// SnapshotInfo represents snapshot information.
type SnapshotInfo struct {
	// SnapshotID identifies the snapshot. It can be passed to Create as the
	// template to create a sandbox from the snapshot.
	SnapshotID string
	// Names holds the full names of the snapshot template. Kruise Agents
	// currently returns an empty list.
	Names []string
}

// SnapshotListResult represents the result of listing snapshots with pagination support.
type SnapshotListResult struct {
	Snapshots []SnapshotInfo
	NextToken string
}

// CreateSnapshotOpts contains options for creating a snapshot.
type CreateSnapshotOpts struct {
	// Name is an optional name of the snapshot template. Kruise Agents
	// accepts it but does not use it: a snapshot is identified by its
	// SnapshotID only.
	Name string
}

// ListSnapshotsOpts contains options for listing snapshots.
type ListSnapshotsOpts struct {
	// SandboxID filters snapshots by the sandbox they were created from.
	SandboxID string
	// NextToken is the cursor to start the list from (for pagination).
	NextToken string
	// Limit is the maximum number of items to return per page.
	Limit int32
}

// SandboxCreateResponse represents the response from creating a sandbox.
type SandboxCreateResponse struct {
	SandboxID          string
	TemplateID         string
	EnvdVersion        string
	EnvdAccessToken    string
	TrafficAccessToken string
	Domain             string
}

// SandboxApi provides sandbox lifecycle management operations.
type SandboxApi struct {
	config    *ConnectionConfig
	apiClient *api.APIClient
}

// NewSandboxApi creates a new SandboxApi instance.
func NewSandboxApi(config *ConnectionConfig) *SandboxApi {
	return &SandboxApi{
		config:    config,
		apiClient: config.NewAPIClient(),
	}
}

// ListSandboxOpts contains options for listing sandboxes.
type ListSandboxOpts struct {
	// Metadata filters sandboxes by metadata key-value pairs.
	// Keys and values will be URL encoded automatically.
	Metadata map[string]string
	// State filters sandboxes by one or more states (e.g., "running", "paused").
	State []api.SandboxState
	// NextToken is the cursor to start the list from (for pagination).
	NextToken string
	// Limit is the maximum number of items to return per page.
	Limit int32
}

// List lists all sandboxes with pagination support.
// Returns a ListResult containing the sandboxes and a NextToken for fetching the next page.
func (s *SandboxApi) List(ctx context.Context, opts ...ListSandboxOpts) (*ListResult, error) {
	req := s.apiClient.SandboxesApi.V2SandboxesGet(ctx)

	if len(opts) > 0 {
		o := opts[0]
		if len(o.Metadata) > 0 {
			// Build metadata query string: key1=value1&key2=value2
			var pairs []string
			for k, v := range o.Metadata {
				pairs = append(pairs, url.QueryEscape(k)+"="+url.QueryEscape(v))
			}
			req = req.Metadata(strings.Join(pairs, "&"))
		}
		if len(o.State) > 0 {
			req = req.State(o.State)
		}
		if o.NextToken != "" {
			req = req.NextToken(o.NextToken)
		}
		if o.Limit > 0 {
			req = req.Limit(o.Limit)
		}
	}

	resp, httpResp, err := req.Execute()
	if err != nil {
		return nil, fmt.Errorf("failed to list sandboxes: %w", err)
	}
	if httpResp.StatusCode >= 300 {
		return nil, fmt.Errorf("list sandboxes failed with status %d", httpResp.StatusCode)
	}

	sandboxes := make([]SandboxInfo, len(resp))
	for i, sb := range resp {
		sandboxes[i] = convertToSandboxInfo(sb)
	}

	// Extract nextToken from response header for pagination
	nextToken := httpResp.Header.Get("x-next-token")

	return &ListResult{
		Sandboxes: sandboxes,
		NextToken: nextToken,
	}, nil
}

// convertToSandboxInfo converts an API response item to SandboxInfo.
func convertToSandboxInfo(sb api.SandboxesGet200ResponseInner) SandboxInfo {
	info := SandboxInfo{
		SandboxID:   sb.GetSandboxID(),
		TemplateID:  sb.GetTemplateID(),
		ClientID:    sb.GetClientID(),
		StartedAt:   sb.GetStartedAt(),
		EndAt:       sb.GetEndAt(),
		CpuCount:    sb.GetCpuCount(),
		MemoryMB:    sb.GetMemoryMB(),
		DiskSizeMB:  sb.GetDiskSizeMB(),
		EnvdVersion: sb.GetEnvdVersion(),
		State:       string(sb.GetState()),
	}
	if alias, ok := sb.GetAliasOk(); ok && alias != nil {
		info.Alias = *alias
	}
	if meta, ok := sb.GetMetadataOk(); ok && meta != nil {
		info.Metadata = *meta
	}
	if mounts, ok := sb.GetVolumeMountsOk(); ok && mounts != nil {
		info.VolumeMounts = mounts
	}
	return info
}

// GetInfo retrieves information about a specific sandbox.
func (s *SandboxApi) GetInfo(ctx context.Context, sandboxID string) (*SandboxInfo, error) {
	resp, httpResp, err := s.apiClient.SandboxesApi.SandboxesSandboxIDGet(ctx, sandboxID).Execute()
	if err != nil {
		if httpResp != nil && httpResp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("sandbox %s not found", sandboxID)
		}
		return nil, fmt.Errorf("failed to get sandbox info: %w", err)
	}

	info := &SandboxInfo{
		SandboxID:   resp.GetSandboxID(),
		TemplateID:  resp.GetTemplateID(),
		ClientID:    resp.GetClientID(),
		StartedAt:   resp.GetStartedAt(),
		EndAt:       resp.GetEndAt(),
		CpuCount:    resp.GetCpuCount(),
		MemoryMB:    resp.GetMemoryMB(),
		DiskSizeMB:  resp.GetDiskSizeMB(),
		EnvdVersion: resp.GetEnvdVersion(),
		State:       string(resp.GetState()),
	}
	if alias, ok := resp.GetAliasOk(); ok && alias != nil {
		info.Alias = *alias
	}
	if meta, ok := resp.GetMetadataOk(); ok && meta != nil {
		info.Metadata = *meta
	}
	if mounts, ok := resp.GetVolumeMountsOk(); ok && mounts != nil {
		info.VolumeMounts = mounts
	}

	return info, nil
}

// Kill kills a sandbox by ID.
func (s *SandboxApi) Kill(ctx context.Context, sandboxID string) (bool, error) {
	if s.config.Debug {
		return true, nil
	}

	httpResp, err := s.apiClient.SandboxesApi.SandboxesSandboxIDDelete(ctx, sandboxID).Execute()
	if err != nil {
		if httpResp != nil && httpResp.StatusCode == http.StatusNotFound {
			return false, nil
		}
		return false, fmt.Errorf("failed to kill sandbox: %w", err)
	}

	return true, nil
}

// SetTimeout sets a new timeout for the sandbox.
func (s *SandboxApi) SetTimeout(ctx context.Context, sandboxID string, timeout int32) error {
	if s.config.Debug {
		return nil
	}

	body := *api.NewSandboxesSandboxIDTimeoutPostRequest(timeout)
	httpResp, err := s.apiClient.SandboxesApi.SandboxesSandboxIDTimeoutPost(ctx, sandboxID).
		SandboxesSandboxIDTimeoutPostRequest(body).Execute()
	if err != nil {
		if httpResp != nil && httpResp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("sandbox %s not found", sandboxID)
		}
		return fmt.Errorf("failed to set timeout: %w", err)
	}

	return nil
}

// CreateSandbox creates a new sandbox from a template.
func (s *SandboxApi) CreateSandbox(ctx context.Context, opts CreateSandboxOpts) (*SandboxCreateResponse, error) {
	body := api.NewCreateSandboxRequest(opts.Template)

	if opts.Timeout > 0 {
		body.SetTimeout(opts.Timeout)
	}
	if opts.Metadata != nil {
		body.SetMetadata(opts.Metadata)
	}
	if opts.EnvVars != nil {
		body.SetEnvVars(opts.EnvVars)
	}
	if opts.AutoPause != nil {
		body.SetAutoPause(*opts.AutoPause)
	}
	if opts.Secure {
		body.SetSecure(opts.Secure)
	}
	if opts.AutoResume != nil {
		body.SetAutoResume(*opts.AutoResume)
	}
	if opts.AllowInternetAccess != nil {
		body.SetAllowInternetAccess(*opts.AllowInternetAccess)
	}
	if opts.Network != nil {
		body.SetNetwork(*opts.Network)
	}
	if opts.Mcp != nil {
		body.SetMcp(opts.Mcp)
	}
	if opts.VolumeMounts != nil {
		body.SetVolumeMounts(opts.VolumeMounts)
	}

	resp, httpResp, err := s.apiClient.SandboxesApi.SandboxesPost(ctx).
		CreateSandboxRequest(*body).Execute()
	if err != nil {
		return nil, fmt.Errorf("failed to create sandbox: %w", err)
	}
	if httpResp.StatusCode >= 300 {
		return nil, fmt.Errorf("create sandbox failed with status %d", httpResp.StatusCode)
	}

	domain := ""
	if d, ok := resp.GetDomainOk(); ok && d != nil {
		domain = *d
	}
	envdAccessToken := ""
	if t, ok := resp.GetEnvdAccessTokenOk(); ok && t != nil {
		envdAccessToken = *t
	}
	trafficAccessToken := ""
	if t, ok := resp.GetTrafficAccessTokenOk(); ok && t != nil {
		trafficAccessToken = *t
	}

	return &SandboxCreateResponse{
		SandboxID:          resp.GetSandboxID(),
		TemplateID:         resp.GetTemplateID(),
		EnvdVersion:        resp.GetEnvdVersion(),
		EnvdAccessToken:    envdAccessToken,
		TrafficAccessToken: trafficAccessToken,
		Domain:             domain,
	}, nil
}

// ConnectSandbox connects to an existing (possibly paused) sandbox.
func (s *SandboxApi) ConnectSandbox(ctx context.Context, sandboxID string, timeout int32) (*api.Sandbox, error) {
	if timeout <= 0 {
		timeout = int32(defaultSandboxTimeout)
	}

	body := api.NewConnectSandbox(timeout)
	resp, httpResp, err := s.apiClient.SandboxesApi.SandboxesSandboxIDConnectPost(ctx, sandboxID).
		ConnectSandbox(*body).Execute()
	if err != nil {
		if httpResp != nil && httpResp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("sandbox %s not found", sandboxID)
		}
		return nil, fmt.Errorf("failed to connect to sandbox: %w", err)
	}

	return resp, nil
}

// CreateSnapshot creates a snapshot of a running sandbox.
// The returned SnapshotID can be passed to Create to create a new sandbox from the snapshot.
func (s *SandboxApi) CreateSnapshot(ctx context.Context, sandboxID string, opts ...CreateSnapshotOpts) (*SnapshotInfo, error) {
	// The request body is always sent: the management API rejects an empty body.
	body := api.NewSandboxesSandboxIDSnapshotsPostRequest()
	if len(opts) > 0 && opts[0].Name != "" {
		body.SetName(opts[0].Name)
	}

	resp, httpResp, err := s.apiClient.SandboxesApi.SandboxesSandboxIDSnapshotsPost(ctx, sandboxID).
		SandboxesSandboxIDSnapshotsPostRequest(*body).Execute()
	if err != nil {
		if httpResp != nil && httpResp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("sandbox %s not found", sandboxID)
		}
		return nil, fmt.Errorf("failed to create snapshot: %w", err)
	}

	return &SnapshotInfo{
		SnapshotID: resp.GetSnapshotID(),
		Names:      resp.GetNames(),
	}, nil
}

// ListSnapshots lists snapshots with pagination support.
// Returns a SnapshotListResult containing the snapshots and a NextToken for fetching the next page.
func (s *SandboxApi) ListSnapshots(ctx context.Context, opts ...ListSnapshotsOpts) (*SnapshotListResult, error) {
	req := s.apiClient.SnapshotsApi.SnapshotsGet(ctx)

	if len(opts) > 0 {
		o := opts[0]
		if o.SandboxID != "" {
			req = req.SandboxID(o.SandboxID)
		}
		if o.NextToken != "" {
			req = req.NextToken(o.NextToken)
		}
		if o.Limit > 0 {
			req = req.Limit(o.Limit)
		}
	}

	resp, httpResp, err := req.Execute()
	if err != nil {
		return nil, fmt.Errorf("failed to list snapshots: %w", err)
	}

	snapshots := make([]SnapshotInfo, len(resp))
	for i, snapshot := range resp {
		snapshots[i] = SnapshotInfo{
			SnapshotID: snapshot.GetSnapshotID(),
			Names:      snapshot.GetNames(),
		}
	}

	// Extract nextToken from response header for pagination
	nextToken := httpResp.Header.Get("x-next-token")

	return &SnapshotListResult{
		Snapshots: snapshots,
		NextToken: nextToken,
	}, nil
}

// DeleteSnapshot deletes a snapshot by its ID.
// Returns true if the snapshot was deleted, false if it was not found.
func (s *SandboxApi) DeleteSnapshot(ctx context.Context, snapshotID string) (bool, error) {
	return NewTemplateApi(s.config).Delete(ctx, snapshotID)
}

// Pause pauses a sandbox.
func (s *SandboxApi) Pause(ctx context.Context, sandboxID string) (string, error) {
	httpResp, err := s.apiClient.SandboxesApi.SandboxesSandboxIDPausePost(ctx, sandboxID).Execute()
	if err != nil {
		if httpResp != nil {
			if httpResp.StatusCode == http.StatusNotFound {
				return "", fmt.Errorf("sandbox %s not found", sandboxID)
			}
			if httpResp.StatusCode == http.StatusConflict {
				return sandboxID, nil
			}
		}
		return "", fmt.Errorf("failed to pause sandbox: %w", err)
	}

	return sandboxID, nil
}

// SandboxNetworkUpdate describes the egress configuration that replaces the
// current one of a sandbox, as SandboxNetworkUpdate does in the official E2B
// Python SDK 2.68.0. The configuration is replaced as a whole: fields that are
// left out are cleared on the server.
type SandboxNetworkUpdate struct {
	// AllowOut lists the destinations egress traffic may reach. Each entry is a
	// CIDR block, an IP address or a domain name. Allowed entries take
	// precedence over denied ones.
	AllowOut []string `json:"allowOut,omitempty"`
	// DenyOut lists the destinations egress traffic may not reach. Each entry is
	// a CIDR block or an IP address.
	DenyOut []string `json:"denyOut,omitempty"`
	// Rules holds the per-domain transformations of egress requests. Like
	// every field of the update it replaces the server's rules as a whole:
	// a nil map and an empty one are the same request (`omitempty` drops
	// both), so leaving it out clears the rules; there is no way to keep the
	// existing ones except by sending them again.
	Rules map[string][]SandboxNetworkRule `json:"rules,omitempty"`
	// AllowInternetAccess is applied only to sandboxes created with the
	// network-policy annotation; Kruise Agents ignores it on sandboxes managed
	// through the legacy TrafficPolicy backend.
	AllowInternetAccess *bool `json:"allow_internet_access,omitempty"`
}

// SandboxNetworkRule is one transformation applied to the egress requests of a domain.
type SandboxNetworkRule struct {
	// Transform describes the changes made to the requests.
	Transform *SandboxNetworkTransform `json:"transform,omitempty"`
}

// SandboxNetworkTransform describes the changes made to the egress requests of a domain.
type SandboxNetworkTransform struct {
	// Headers maps header names to the values that replace the existing ones.
	Headers map[string]string `json:"headers,omitempty"`
}

// UpdateNetwork replaces the network configuration of a sandbox, as
// sandbox.update_network does in the official E2B Python SDK 2.68.0.
// Kruise Agents answers 409 while the sandbox is still being created, 404 when it
// does not exist or is not in a state that allows the update, and 400 for an
// invalid configuration.
//
// The generated client has no method for this endpoint, so the request is sent
// directly, like the template reads.
func (s *SandboxApi) UpdateNetwork(ctx context.Context, sandboxID string, network SandboxNetworkUpdate) error {
	payload, err := json.Marshal(network)
	if err != nil {
		return fmt.Errorf("failed to update network: %w", err)
	}
	resource := "/sandboxes/" + url.PathEscape(sandboxID) + "/network"
	if err := sendManagementRequest(ctx, s.apiClient.GetConfig(), http.MethodPut, resource, bytes.NewReader(payload), nil); err != nil {
		if isErrorStatus(err, http.StatusNotFound) {
			return fmt.Errorf("sandbox %s not found", sandboxID)
		}
		return fmt.Errorf("failed to update network: %w", err)
	}

	return nil
}

// CreateSandboxOpts contains options for creating a sandbox.
type CreateSandboxOpts struct {
	Template   string
	Timeout    int32
	AutoPause  *bool
	AutoResume *api.SandboxAutoResumeConfig
	// Secure is sent as the `secure` field of the create request when true.
	// Kruise Agents ignores it; the field is kept for parity with the
	// official SDK's NewSandbox.secure. The deprecated WithSecure option no
	// longer sets it.
	Secure              bool
	AllowInternetAccess *bool
	Network             *api.SandboxNetworkConfig
	Metadata            map[string]string
	EnvVars             map[string]string
	Mcp                 map[string]interface{}
	VolumeMounts        []api.SandboxVolumeMount
}
