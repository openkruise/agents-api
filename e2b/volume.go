package e2b

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrVolumeContentUnsupported is returned by the Volume content operations.
// The Agents server does not implement the volume content API (/volumecontent)
// yet; the methods keep the official E2B surface so that callers can be
// written against it, and will be served once the server ships the routes.
var ErrVolumeContentUnsupported = errors.New("volume content API is not supported by this server")

var errVolumeResponseDataMissing = errors.New("response data is missing")

// VolumeFileType is the type of a volume entry (official: VolumeFileType).
type VolumeFileType string

const (
	VolumeFileTypeUnknown   VolumeFileType = "unknown"
	VolumeFileTypeFile      VolumeFileType = "file"
	VolumeFileTypeDirectory VolumeFileType = "directory"
	VolumeFileTypeSymlink   VolumeFileType = "symlink"
)

// VolumeInfo describes a volume (official: VolumeInfo).
type VolumeInfo struct {
	// VolumeID is the volume ID.
	VolumeID string `json:"volumeID"`
	// Name is the volume name.
	Name string `json:"name"`
}

// VolumeAndToken describes a volume together with its auth token
// (official: VolumeAndToken).
type VolumeAndToken struct {
	VolumeInfo
	// Token authenticates requests to the volume content API.
	Token string `json:"token"`
	// Domain is the destination for volume content requests, replacing the
	// default content API host. Only set for teams connected to a custom
	// (BYOC) cluster; empty otherwise.
	Domain string `json:"domain,omitempty"`
}

// VolumeEntryStat describes a file or directory inside a volume
// (official: VolumeEntryStat).
type VolumeEntryStat struct {
	Name  string         `json:"name"`
	Type  VolumeFileType `json:"type"`
	Path  string         `json:"path"`
	Size  int64          `json:"size"`
	Mode  uint32         `json:"mode"`
	UID   uint32         `json:"uid"`
	GID   uint32         `json:"gid"`
	Atime time.Time      `json:"atime"`
	Mtime time.Time      `json:"mtime"`
	Ctime time.Time      `json:"ctime"`
	// Target is the link target of a symlink entry.
	Target string `json:"target,omitempty"`
}

// VolumeMetadataOpts are the optional uid/gid/mode of a file or directory
// (official: VolumeMetadataOpts). nil fields are not sent.
type VolumeMetadataOpts struct {
	UID  *uint32
	GID  *uint32
	Mode *uint32
}

// VolumeWriteOpts are the options for file and directory operations
// (official: VolumeWriteOpts).
type VolumeWriteOpts struct {
	VolumeMetadataOpts
	// Force makes MakeDir create missing parent directories, and lets
	// WriteFile overwrite an existing file.
	Force *bool
}

// VolumeReadOpts are the options for reading a file from a volume
// (official: VolumeReadOpts).
type VolumeReadOpts struct {
	// StreamIdleTimeout bounds a streamed read (ReadFileStream). Reserved by the
	// official surface; the Agents server does not serve the content API yet.
	StreamIdleTimeout *time.Duration
}

// VolumeApi manages volume lifecycle on the E2B control plane: create,
// connect, get info, list and destroy (official: the static Volume methods).
//
// Every method accepts per-call ConnectionConfigOption overrides, the
// counterpart of the official per-call connection opts (API key, domain,
// request timeout, headers, ...).
type VolumeApi struct {
	config *ConnectionConfig
}

// NewVolumeApi creates a new VolumeApi instance. A nil config defaults to
// NewConnectionConfig().
func NewVolumeApi(config *ConnectionConfig) *VolumeApi {
	if config == nil {
		config = NewConnectionConfig()
	}
	return &VolumeApi{config: config}
}

// Create creates a new volume (official: Volume.create). The Agents storage
// options are passed as the raw x-e2b-kruise-volume-* headers, like the
// Python SDK: x-e2b-kruise-volume-size, -storage-class, -access-mode and
// -wait-success-seconds. A header left out is filled only from the
// StorageClass annotations e2b.agents.kruise.io/default-volume-size and
// e2b.agents.kruise.io/default-volume-access-mode; the access mode is
// required, so omitting it without the annotation fails with 400.
func (a *VolumeApi) Create(ctx context.Context, name string, headers map[string]string, opts ...ConnectionConfigOption) (*Volume, error) {
	cfg := a.config.withOptions(opts...)
	var info VolumeAndToken
	resp, err := volumeAPIRequest(ctx, cfg, http.MethodPost, "/volumes", map[string]string{"name": name}, &info, headers)
	if err := volumeControlResult(resp, err, nil); err != nil {
		return nil, err
	}
	return volumeFromInfo(&info, cfg), nil
}

// Connect connects to an existing volume by ID (official: Volume.connect).
// It resolves the volume through GET /volumes/{volumeID}, the same lookup
// GetInfo uses; a missing volume returns *VolumeNotFoundError.
func (a *VolumeApi) Connect(ctx context.Context, volumeID string, opts ...ConnectionConfigOption) (*Volume, error) {
	cfg := a.config.withOptions(opts...)
	info, err := a.GetInfo(ctx, volumeID, opts...)
	if err != nil {
		return nil, err
	}
	return volumeFromInfo(info, cfg), nil
}

// GetInfo returns information about a volume and its auth token
// (official: Volume.getInfo). A missing volume returns *VolumeNotFoundError.
func (a *VolumeApi) GetInfo(ctx context.Context, volumeID string, opts ...ConnectionConfigOption) (*VolumeAndToken, error) {
	cfg := a.config.withOptions(opts...)
	notFound := &VolumeNotFoundError{VolumeError{StatusCode: http.StatusNotFound, Message: fmt.Sprintf("Volume %s not found", volumeID)}}
	var info VolumeAndToken
	resp, err := volumeAPIRequest(ctx, cfg, http.MethodGet, "/volumes/"+url.PathEscape(volumeID), nil, &info, nil)
	if err := volumeControlResult(resp, err, notFound); err != nil {
		return nil, err
	}
	return &info, nil
}

// List lists all volumes (official: Volume.list). A null or empty body
// yields an empty list.
func (a *VolumeApi) List(ctx context.Context, opts ...ConnectionConfigOption) ([]VolumeInfo, error) {
	cfg := a.config.withOptions(opts...)
	var items []VolumeInfo
	resp, err := volumeAPIRequest(ctx, cfg, http.MethodGet, "/volumes", nil, &items, nil)
	if resp != nil && resp.StatusCode == http.StatusOK && errors.Is(err, errVolumeResponseDataMissing) {
		// An empty 2xx body is an empty list, not an error.
		return []VolumeInfo{}, nil
	}
	if err := volumeControlResult(resp, err, nil); err != nil {
		return nil, err
	}
	if items == nil {
		return []VolumeInfo{}, nil
	}
	return items, nil
}

// Destroy deletes a volume (official: Volume.destroy). It returns false when
// the volume does not exist, and an error for other failures.
func (a *VolumeApi) Destroy(ctx context.Context, volumeID string, opts ...ConnectionConfigOption) (bool, error) {
	cfg := a.config.withOptions(opts...)
	resp, err := volumeAPIRequest(ctx, cfg, http.MethodDelete, "/volumes/"+url.PathEscape(volumeID), nil, nil, nil)
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		// Official: destroy resolves to false for a missing volume.
		resp.Body.Close()
		return false, nil
	}
	if err := volumeControlResult(resp, err, nil); err != nil {
		return false, err
	}
	return true, nil
}

// volumeAPIRequest sends a request to the volume control plane (/volumes) and
// decodes the JSON body into out when it is not nil. The control plane is
// called directly instead of through the generated VolumesApi in e2b/api so
// that per-call connection options and the Agents extension headers apply
// uniformly; decoding is lenient because servers may send fields beyond the
// spec. A non-2xx response is returned with a nil error and its body still
// open, for volumeControlResult to map; a 2xx body is consumed and closed
// here. extraHeaders are applied on top of the configured headers.
func volumeAPIRequest(ctx context.Context, cfg *ConnectionConfig, method, path string, body, out any, extraHeaders map[string]string) (*http.Response, error) {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(cfg.GetAPIURL(), "/")+path, payload)
	if err != nil {
		return nil, err
	}
	volumeApplyHeaders(req, cfg.Headers)
	volumeApplyHeaders(req, extraHeaders)
	// Authentication headers are set last so that user-supplied headers
	// cannot override them.
	if cfg.APIKey != "" {
		req.Header.Set("X-API-Key", cfg.APIKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cfg.volumeMetadataClient().Do(req)
	if err != nil {
		return nil, err
	}
	if out == nil || !volumeStatusOK(resp) {
		if volumeStatusOK(resp) {
			resp.Body.Close()
		}
		return resp, nil
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return resp, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return resp, errVolumeResponseDataMissing
	}
	if err := json.Unmarshal(data, out); err != nil {
		return resp, fmt.Errorf("failed to decode volume response: %w", err)
	}
	return resp, nil
}

// volumeFromInfo converts a control-plane response into a Volume handle.
func volumeFromInfo(info *VolumeAndToken, cfg *ConnectionConfig) *Volume {
	return &Volume{
		VolumeID: info.VolumeID,
		Name:     info.Name,
		Token:    info.Token,
		Domain:   info.Domain,
		config:   cfg,
	}
}

// Volume is a handle to a volume: its ID, name and auth token, plus the
// operations on the volume content (official: the Volume instance methods).
// Obtain an instance through VolumeApi.Create/Connect, or build one locally
// with NewVolume. The content methods are not served by the Agents server yet
// and return ErrVolumeContentUnsupported.
type Volume struct {
	// VolumeID is the volume ID.
	VolumeID string
	// Name is the volume name.
	Name string
	// Token is the volume auth token used for content requests.
	Token string
	// Domain is the content API destination when the volume lives on a
	// custom (BYOC) cluster; empty otherwise.
	Domain string

	config *ConnectionConfig
}

// NewVolume creates a local Volume instance with no API call
// (official: the Volume constructor). domain is the content API destination
// for a volume on a custom (BYOC) cluster, empty otherwise; config defaults
// to NewConnectionConfig() when nil.
func NewVolume(volumeID, name, token, domain string, config *ConnectionConfig) *Volume {
	if config == nil {
		config = NewConnectionConfig()
	}
	return &Volume{VolumeID: volumeID, Name: name, Token: token, Domain: domain, config: config}
}

// The volume content operations below keep the official E2B surface, but the
// Agents server does not serve /volumecontent yet: every method returns
// ErrVolumeContentUnsupported without sending a request.

// GetInfo returns information about a file or directory in the volume
// (official: Volume.getInfo). Not supported by the Agents server yet.
func (v *Volume) GetInfo(ctx context.Context, path string, opts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	return nil, ErrVolumeContentUnsupported
}

// Exists checks whether a file or directory exists in the volume
// (official: Volume.exists). Not supported by the Agents server yet.
func (v *Volume) Exists(ctx context.Context, path string, opts ...ConnectionConfigOption) (bool, error) {
	return false, ErrVolumeContentUnsupported
}

// List lists the contents of a directory in the volume (official: Volume.list).
// Not supported by the Agents server yet.
func (v *Volume) List(ctx context.Context, path string, depth uint32, opts ...ConnectionConfigOption) ([]VolumeEntryStat, error) {
	return nil, ErrVolumeContentUnsupported
}

// MakeDir creates a directory in the volume (official: Volume.makeDir). Not
// supported by the Agents server yet.
func (v *Volume) MakeDir(ctx context.Context, path string, opts *VolumeWriteOpts, cfgOpts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	return nil, ErrVolumeContentUnsupported
}

// UpdateMetadata updates the uid/gid/mode of a file or directory in the
// volume (official: Volume.updateMetadata). Not supported by the Agents server
// yet.
func (v *Volume) UpdateMetadata(ctx context.Context, path string, metadata VolumeMetadataOpts, opts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	return nil, ErrVolumeContentUnsupported
}

// Remove removes a file or directory from the volume (official:
// Volume.remove). Not supported by the Agents server yet.
func (v *Volume) Remove(ctx context.Context, path string, opts ...ConnectionConfigOption) error {
	return ErrVolumeContentUnsupported
}

// ReadFile reads the content of a file in the volume (official:
// Volume.readFile, format "bytes"). Not supported by the Agents server yet.
func (v *Volume) ReadFile(ctx context.Context, path string, opts ...ConnectionConfigOption) ([]byte, error) {
	return nil, ErrVolumeContentUnsupported
}

// ReadFileStream opens a streamed read of a file in the volume (official:
// Volume.readFile, format "stream"). Not supported by the Agents server yet.
func (v *Volume) ReadFileStream(ctx context.Context, path string, opts *VolumeReadOpts, cfgOpts ...ConnectionConfigOption) (io.ReadCloser, error) {
	return nil, ErrVolumeContentUnsupported
}

// WriteFile writes data to a file in the volume (official: Volume.writeFile).
// Not supported by the Agents server yet.
func (v *Volume) WriteFile(ctx context.Context, path string, data []byte, opts *VolumeWriteOpts, cfgOpts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	return nil, ErrVolumeContentUnsupported
}

// WriteFileStream streams data to a file in the volume (official:
// Volume.writeFile with a ReadableStream). Not supported by the Agents server
// yet.
func (v *Volume) WriteFileStream(ctx context.Context, path string, data io.Reader, opts *VolumeWriteOpts, cfgOpts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	return nil, ErrVolumeContentUnsupported
}

// ======================== Internal helper methods ========================
// volumeMetadataClient returns the HTTP client for a control-plane request,
// bounded by the request timeout. A custom HTTPClient is used untouched, like
// the sandbox operations do, so its own timeout wins over the connection's
// RequestTimeout.
func (c *ConnectionConfig) volumeMetadataClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: c.RequestTimeout}
}

func volumeApplyHeaders(req *http.Request, headers map[string]string) {
	for k, val := range headers {
		req.Header.Set(k, val)
	}
}

// volumeControlResult maps the outcome of a control-plane call: a non-2xx
// response becomes the official error mapping (notFound instead for a 404
// when given) and its body is closed; a 2xx response yields err, the decode
// error if any.
func volumeControlResult(resp *http.Response, err error, notFound error) error {
	if resp == nil {
		return err
	}
	if !volumeStatusOK(resp) {
		if resp.StatusCode == http.StatusNotFound && notFound != nil {
			resp.Body.Close()
			return notFound
		}
		return volumeHTTPError(resp)
	}
	return err
}

func volumeStatusOK(resp *http.Response) bool {
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// volumeHTTPError converts a non-2xx response into the official error
// mapping: 401/429/503 map to AuthenticationError, RateLimitError and
// ServiceBusyError, everything else to VolumeError with a
// "<status>: <message>" message.
func volumeHTTPError(resp *http.Response) error {
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	content := string(body)
	var payload struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.Message != "" {
		content = payload.Message
	} else if strings.TrimSpace(content) == "" {
		// Official: the status text only (response.statusText), without the code.
		if content = http.StatusText(resp.StatusCode); content == "" {
			content = resp.Status
		}
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return &AuthenticationError{Message: "Unauthorized, please check your credentials. - " + content}
	case http.StatusTooManyRequests:
		return &RateLimitError{Message: "Rate limit exceeded, please try again later - " + content}
	case http.StatusServiceUnavailable:
		return &ServiceBusyError{Message: "Service temporarily unavailable, please retry - " + content}
	}
	return &VolumeError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("%d: %s", resp.StatusCode, content)}
}
