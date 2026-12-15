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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// volumeFileTimeout is the default timeout for volume file read/write
// Like the official SDK (opts.requestTimeoutMs ?? FILE_TIMEOUT_MS) it
// applies to buffered file read/write unless the call passes its own request
// timeout through WithRequestTimeout.
const volumeFileTimeout = time.Hour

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
	// StreamIdleTimeout bounds a streamed read (ReadFileStream): the stream
	// fails when no chunk arrives within this window while reading. nil uses
	// the file timeout (1 hour, or the request timeout passed to the call);
	// zero disables the limit.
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
// options (WithVolumeStorageClass, WithVolumeAccessMode, WithVolumeSize,
// WithVolumeWaitSuccessSeconds) are sent as the matching extension headers.
// A header left out is filled only from the StorageClass annotations
// e2b.agents.kruise.io/default-volume-size and
// e2b.agents.kruise.io/default-volume-access-mode; the access mode is
// required, so omitting it without the annotation fails with 400.
func (a *VolumeApi) Create(ctx context.Context, name string, opts ...ConnectionConfigOption) (*Volume, error) {
	cfg := a.config.withOptions(opts...)
	var info VolumeAndToken
	resp, err := volumeAPIRequest(ctx, cfg, http.MethodPost, "/volumes", map[string]string{"name": name}, &info, volumeCreateHeaders(cfg))
	if err := volumeControlResult(resp, err, nil); err != nil {
		return nil, err
	}
	return volumeFromInfo(&info, cfg), nil
}

// volumeCreateHeaders maps the Agents volume creation options to their
// x-e2b-kruise-volume-* headers; unset options are omitted so the server
// applies its defaults.
func volumeCreateHeaders(cfg *ConnectionConfig) map[string]string {
	headers := map[string]string{}
	set := func(name, value string) {
		if value != "" {
			headers[name] = value
		}
	}
	set("x-e2b-kruise-volume-storage-class", cfg.VolumeStorageClass)
	set("x-e2b-kruise-volume-access-mode", cfg.VolumeAccessMode)
	set("x-e2b-kruise-volume-size", cfg.VolumeSize)
	if cfg.VolumeWaitSuccessSeconds > 0 {
		headers["x-e2b-kruise-volume-wait-success-seconds"] = strconv.Itoa(cfg.VolumeWaitSuccessSeconds)
	}
	if len(headers) == 0 {
		return nil
	}
	return headers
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
//
// Content operations talk to the volume content API directly and need no
// running sandbox. Obtain an instance through VolumeApi.Create/Connect, or
// build one locally with NewVolume.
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

// GetInfo returns information about a file or directory in the volume
// (official: Volume.getInfo). A missing path returns *VolumePathNotFoundError.
func (v *Volume) GetInfo(ctx context.Context, path string, opts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	cfg := v.config.withOptions(opts...)
	resp, err := v.contentRequest(ctx, cfg.volumeMetadataClient(), http.MethodGet, "/path", volumeQuery(path), nil, "", cfg)
	if err != nil {
		return nil, err
	}
	return decodeVolumeStat(resp, path)
}

// Exists checks whether a file or directory exists in the volume
// (official: Volume.exists). It uses GetInfo and returns false for a missing
// path; other errors are returned.
func (v *Volume) Exists(ctx context.Context, path string, opts ...ConnectionConfigOption) (bool, error) {
	_, err := v.GetInfo(ctx, path, opts...)
	if err != nil {
		var notFound *VolumePathNotFoundError
		if errors.As(err, &notFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// List lists the contents of a directory in the volume (official:
// Volume.list). depth is the number of layers to recurse into; 0 leaves it
// to the server (default 1).
func (v *Volume) List(ctx context.Context, path string, depth uint32, opts ...ConnectionConfigOption) ([]VolumeEntryStat, error) {
	cfg := v.config.withOptions(opts...)
	query := volumeQuery(path)
	if depth > 0 {
		query.Set("depth", fmt.Sprintf("%d", depth))
	}
	resp, err := v.contentRequest(ctx, cfg.volumeMetadataClient(), http.MethodGet, "/dir", query, nil, "", cfg)
	if err != nil {
		return nil, err
	}
	if err := checkVolumeContentResponse(resp, path); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	// The official SDK maps a non-array body to an empty list.
	entries := make([]VolumeEntryStat, 0)
	if trimmed := strings.TrimSpace(string(body)); strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(body, &entries); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// MakeDir creates a directory in the volume (official: Volume.makeDir).
func (v *Volume) MakeDir(ctx context.Context, path string, opts *VolumeWriteOpts, cfgOpts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	cfg := v.config.withOptions(cfgOpts...)
	query := volumeQuery(path)
	volumeWriteQuery(query, opts)
	resp, err := v.contentRequest(ctx, cfg.volumeMetadataClient(), http.MethodPost, "/dir", query, nil, "", cfg)
	if err != nil {
		return nil, err
	}
	return decodeVolumeStat(resp, path)
}

// UpdateMetadata updates the uid/gid/mode of a file or directory in the
// volume (official: Volume.updateMetadata).
func (v *Volume) UpdateMetadata(ctx context.Context, path string, metadata VolumeMetadataOpts, opts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	cfg := v.config.withOptions(opts...)
	body, err := json.Marshal(volumeMetadataBody(metadata))
	if err != nil {
		return nil, err
	}
	resp, err := v.contentRequest(ctx, cfg.volumeMetadataClient(), http.MethodPatch, "/path", volumeQuery(path), bytes.NewReader(body), "application/json", cfg)
	if err != nil {
		return nil, err
	}
	return decodeVolumeStat(resp, path)
}

// Remove removes a file or directory from the volume (official:
// Volume.remove). Unlike VolumeApi.Destroy, a missing path is an error
// (*VolumePathNotFoundError).
func (v *Volume) Remove(ctx context.Context, path string, opts ...ConnectionConfigOption) error {
	cfg := v.config.withOptions(opts...)
	resp, err := v.contentRequest(ctx, cfg.volumeMetadataClient(), http.MethodDelete, "/path", volumeQuery(path), nil, "", cfg)
	if err != nil {
		return err
	}
	if err := checkVolumeContentResponse(resp, path); err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// ReadFile reads the content of a file in the volume
// (official: Volume.readFile, format "bytes"). An empty file yields an
// empty slice.
func (v *Volume) ReadFile(ctx context.Context, path string, opts ...ConnectionConfigOption) ([]byte, error) {
	cfg := v.config.withOptions(opts...)
	resp, err := v.contentRequest(ctx, cfg.volumeClient(volumeFileTimeoutFor(cfg)), http.MethodGet, "/file", volumeQuery(path), nil, "", cfg)
	if err != nil {
		return nil, err
	}
	if err := checkVolumeContentResponse(resp, path); err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	// The official SDK treats an empty file as empty content, so a missing
	// body is not an error here.
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// ReadFileStream opens a streamed read of a file in the volume (official:
// Volume.readFile, format "stream"). The returned reader must be closed by
// the caller.
//
// The request timeout bounds only the wait for the response headers; once
// they arrive the stream lives until it is read to completion, closed, the
// context is cancelled, or the idle timeout fires (see VolumeReadOpts).
func (v *Volume) ReadFileStream(ctx context.Context, path string, opts *VolumeReadOpts, cfgOpts ...ConnectionConfigOption) (io.ReadCloser, error) {
	cfg := v.config.withOptions(cfgOpts...)
	timeout := volumeFileTimeoutFor(cfg)
	idle := timeout
	if opts != nil && opts.StreamIdleTimeout != nil {
		idle = *opts.StreamIdleTimeout
	}

	ctx, cancel := context.WithCancel(ctx)
	var handshake *time.Timer
	if timeout > 0 {
		handshake = time.AfterFunc(timeout, cancel)
	}
	// No client-level timeout: the body is bounded by the idle timeout below.
	resp, err := v.contentRequest(ctx, cfg.volumeClient(0), http.MethodGet, "/file", volumeQuery(path), nil, "", cfg)
	if err != nil {
		if handshake != nil {
			handshake.Stop()
		}
		cancel()
		return nil, err
	}
	if !volumeStatusOK(resp) {
		if handshake != nil {
			handshake.Stop()
		}
		cancel()
		return nil, volumeHTTPError(resp)
	}
	if handshake != nil {
		handshake.Stop()
	}
	// The idle timer only runs while a Read waits for a chunk (official: a
	// per-chunk idle timeout). It is created here and stopped right away, so
	// Read only Reset/Stop it under the mutex and never assigns the field.
	b := &idleTimeoutReadCloser{ReadCloser: resp.Body, idle: idle, cancel: cancel}
	if idle > 0 {
		b.timer = time.AfterFunc(idle, func() {
			b.idleHit.Store(true)
			b.cancel()
		})
		b.timer.Stop()
	}
	return b, nil
}

// WriteFile writes data to a file in the volume (official: Volume.writeFile
// with buffered data). A missing file is created; an existing one is
// overwritten only when opts.Force is set. Pass a stream to WriteFileStream
// instead to avoid buffering it in memory.
func (v *Volume) WriteFile(ctx context.Context, path string, data []byte, opts *VolumeWriteOpts, cfgOpts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	return v.write(ctx, path, bytes.NewReader(data), true, opts, cfgOpts...)
}

// WriteFileStream streams data to a file in the volume (official:
// Volume.writeFile with a ReadableStream). Like the official SDK, a
// streamed upload carries no client-side timeout: cancel it through ctx.
func (v *Volume) WriteFileStream(ctx context.Context, path string, data io.Reader, opts *VolumeWriteOpts, cfgOpts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	return v.write(ctx, path, data, false, opts, cfgOpts...)
}

func (v *Volume) write(ctx context.Context, path string, data io.Reader, buffered bool, opts *VolumeWriteOpts, cfgOpts ...ConnectionConfigOption) (*VolumeEntryStat, error) {
	cfg := v.config.withOptions(cfgOpts...)
	timeout := time.Duration(0)
	if buffered {
		timeout = volumeFileTimeoutFor(cfg)
	}
	query := volumeQuery(path)
	volumeWriteQuery(query, opts)
	resp, err := v.contentRequest(ctx, cfg.volumeClient(timeout), http.MethodPut, "/file", query, data, "application/octet-stream", cfg)
	if err != nil {
		return nil, err
	}
	return decodeVolumeStat(resp, path)
}

// ======================== Internal helper methods ========================

// contentBaseURL returns the base URL of the volume content API, following
// the official resolution order: an explicit URL (E2B_VOLUME_API_URL /
// WithVolumeAPIURL), then the volume's own domain (BYOC, native protocol
// only), then the API URL.
func (v *Volume) contentBaseURL(c *ConnectionConfig) string {
	if c.VolumeAPIURL != "" {
		return strings.TrimRight(c.VolumeAPIURL, "/")
	}
	if v.Domain != "" && c.Protocol == ProtocolNative {
		return fmt.Sprintf("%s://api.%s", c.getScheme(), v.Domain)
	}
	return c.GetAPIURL()
}

// contentRequest sends a request to the volume content API, authenticated
// with the volume token as a Bearer token.
func (v *Volume) contentRequest(ctx context.Context, client *http.Client, method, route string, query url.Values, body io.Reader, contentType string, cfg *ConnectionConfig) (*http.Response, error) {
	target := v.contentBaseURL(cfg) + "/volumecontent/" + url.PathEscape(v.VolumeID) + route
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+v.Token)
	volumeApplyHeaders(req, cfg.Headers)
	// Authentication headers are set last so that user-supplied headers
	// cannot override them.
	req.Header.Set("Authorization", "Bearer "+v.Token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return client.Do(req)
}

// volumeClient returns the HTTP client for a volume request with the given
// timeout. A custom HTTPClient is shallow-copied with its timeout replaced, so
// its Transport and connection pool are shared.
func (c *ConnectionConfig) volumeClient(timeout time.Duration) *http.Client {
	if c.HTTPClient != nil {
		copied := *c.HTTPClient
		copied.Timeout = timeout
		return &copied
	}
	return &http.Client{Timeout: timeout}
}

// volumeMetadataClient returns the HTTP client for a metadata request (control
// plane and content info/list/mkdir/remove), bounded by the request timeout.
// A custom HTTPClient is used untouched, like the sandbox operations do, so its
// own timeout wins over the connection's RequestTimeout.
func (c *ConnectionConfig) volumeMetadataClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: c.RequestTimeout}
}

// volumeFileTimeout returns the timeout for buffered file read/write. Like
// the official SDK (opts.requestTimeoutMs ?? FILE_TIMEOUT_MS) file requests
// always use the 1-hour default unless the call passes its own request
// timeout through WithRequestTimeout; the connection-wide request timeout
// only applies to metadata requests. The override is detected through the
// explicit requestTimeoutSet flag rather than by comparing values, so a
// per-call value equal to the connection timeout still counts as an override.
func volumeFileTimeoutFor(cfg *ConnectionConfig) time.Duration {
	if cfg.requestTimeoutSet {
		return cfg.RequestTimeout
	}
	return volumeFileTimeout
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

// checkVolumeContentResponse maps a non-2xx content response to the official
// error types and closes the body; a 2xx body is left to the caller.
func checkVolumeContentResponse(resp *http.Response, path string) error {
	if volumeStatusOK(resp) {
		return nil
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return &VolumePathNotFoundError{VolumeError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("Path %s not found", path)}}
	}
	return volumeHTTPError(resp)
}

func decodeVolumeStat(resp *http.Response, path string) (*VolumeEntryStat, error) {
	if err := checkVolumeContentResponse(resp, path); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if trimmed := strings.TrimSpace(string(data)); trimmed == "" || trimmed == "null" {
		return nil, errVolumeResponseDataMissing
	}
	var stat VolumeEntryStat
	if err := json.Unmarshal(data, &stat); err != nil {
		return nil, err
	}
	return &stat, nil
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

func volumeQuery(path string) url.Values {
	return url.Values{"path": []string{path}}
}

func volumeWriteQuery(query url.Values, opts *VolumeWriteOpts) {
	if opts == nil {
		return
	}
	if opts.UID != nil {
		query.Set("uid", fmt.Sprintf("%d", *opts.UID))
	}
	if opts.GID != nil {
		query.Set("gid", fmt.Sprintf("%d", *opts.GID))
	}
	if opts.Mode != nil {
		query.Set("mode", fmt.Sprintf("%d", *opts.Mode))
	}
	if opts.Force != nil {
		query.Set("force", fmt.Sprintf("%t", *opts.Force))
	}
}

func volumeMetadataBody(metadata VolumeMetadataOpts) map[string]uint32 {
	body := make(map[string]uint32)
	if metadata.UID != nil {
		body["uid"] = *metadata.UID
	}
	if metadata.GID != nil {
		body["gid"] = *metadata.GID
	}
	if metadata.Mode != nil {
		body["mode"] = *metadata.Mode
	}
	return body
}

// idleTimeoutReadCloser fails the stream when no chunk arrives within idle
// while reading. A non-positive idle disables the limit. Close releases the
// request. timer is created once by ReadFileStream and afterwards only Reset
// and Stop are called, both under mu, so Read and Close can run concurrently.
type idleTimeoutReadCloser struct {
	io.ReadCloser
	idle    time.Duration
	mu      sync.Mutex
	timer   *time.Timer
	cancel  context.CancelFunc
	idleHit atomic.Bool
}

// VolumeStreamIdleTimeoutError is returned by Volume.ReadFileStream when no
// chunk arrives within the idle timeout (official: TimeoutError
// "Stream idle for Xms"). Unwrap returns the underlying read error; Timeout
// reports true, so os.IsTimeout recognizes it. It deliberately does not
// implement Temporary and therefore is not a net.Error.
type VolumeStreamIdleTimeoutError struct {
	Idle time.Duration
	Err  error
}

func (e *VolumeStreamIdleTimeoutError) Error() string {
	return fmt.Sprintf("Stream idle for %dms", e.Idle.Milliseconds())
}

func (e *VolumeStreamIdleTimeoutError) Unwrap() error { return e.Err }

func (e *VolumeStreamIdleTimeoutError) Timeout() bool { return true }

func (b *idleTimeoutReadCloser) Read(p []byte) (int, error) {
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Reset(b.idle)
	}
	b.mu.Unlock()
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
	if err != nil {
		// A timer firing at the same instant as EOF must not turn a complete
		// read into a timeout error (io.ReadAll compares err == io.EOF).
		if err != io.EOF && b.idleHit.Load() {
			// Distinguish the idle timeout from a caller-side context cancel.
			err = &VolumeStreamIdleTimeoutError{Idle: b.idle, Err: err}
		}
		// EOF or a read error ends the stream: release the request even if
		// the caller never calls Close.
		b.cancel()
	}
	return n, err
}

func (b *idleTimeoutReadCloser) Close() error {
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
	b.cancel()
	return b.ReadCloser.Close()
}
