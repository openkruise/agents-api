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
	"time"
)

var errVolumeResponseDataMissing = errors.New("response data is missing")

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
	// Token authenticates requests to the volume content API in the official
	// SDK. Reserved: the Agents server returns it empty.
	Token string `json:"token"`
	// Domain is the destination for volume content requests in the official
	// SDK. Reserved: empty on the Agents server.
	Domain string `json:"domain,omitempty"`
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
// options are passed as the raw x-e2b-kruise-volume-* headers through
// WithHeaders, the Go counterpart of the official "headers" connection option:
// x-e2b-kruise-volume-size, -storage-class, -access-mode and
// -wait-success-seconds. A header left out is filled only from the
// StorageClass annotations e2b.agents.kruise.io/default-volume-size and
// e2b.agents.kruise.io/default-volume-access-mode; the access mode is
// required, so omitting it without the annotation fails with 400. The
// server may wait for the PVC to bind, following the server's own resolution
// (60s by default, the x-e2b-kruise-volume-wait-success-seconds header when
// positive); the client timeout of this call covers that wait on top of the
// request timeout, since a client that gives up earlier never learns the
// volume ID and the PVC cannot be cleaned up by the caller.
func (a *VolumeApi) Create(ctx context.Context, name string, opts ...ConnectionConfigOption) (*Volume, error) {
	cfg := a.config.withOptions(opts...)
	var info VolumeAndToken
	resp, err := volumeAPIRequest(ctx, cfg, cfg.volumeCreateClient(), http.MethodPost, "/volumes", map[string]string{"name": name}, &info)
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
	info, err := volumeGetInfo(ctx, cfg, volumeID)
	if err != nil {
		return nil, err
	}
	return volumeFromInfo(info, cfg), nil
}

// GetInfo returns information about a volume and its auth token
// (official: Volume.getInfo). A missing volume returns *VolumeNotFoundError.
func (a *VolumeApi) GetInfo(ctx context.Context, volumeID string, opts ...ConnectionConfigOption) (*VolumeAndToken, error) {
	return volumeGetInfo(ctx, a.config.withOptions(opts...), volumeID)
}

// volumeGetInfo resolves a volume through GET /volumes/{volumeID} with the
// given, already derived config; Connect and GetInfo share it so the per-call
// options are applied exactly once per call.
func volumeGetInfo(ctx context.Context, cfg *ConnectionConfig, volumeID string) (*VolumeAndToken, error) {
	notFound := &VolumeNotFoundError{VolumeError{StatusCode: http.StatusNotFound, Message: fmt.Sprintf("Volume %s not found", volumeID)}}
	var info VolumeAndToken
	resp, err := volumeAPIRequest(ctx, cfg, cfg.volumeMetadataClient(), http.MethodGet, "/volumes/"+url.PathEscape(volumeID), nil, &info)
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
	resp, err := volumeAPIRequest(ctx, cfg, cfg.volumeMetadataClient(), http.MethodGet, "/volumes", nil, &items)
	if resp != nil && volumeStatusOK(resp) && errors.Is(err, errVolumeResponseDataMissing) {
		// An empty 2xx body (200, 202, 204, ...) is an empty list, not an error.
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
	resp, err := volumeAPIRequest(ctx, cfg, cfg.volumeMetadataClient(), http.MethodDelete, "/volumes/"+url.PathEscape(volumeID), nil, nil)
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
// here. The configured headers are applied first and the authentication
// headers last, so that no user-supplied header can override them.
func volumeAPIRequest(ctx context.Context, cfg *ConnectionConfig, client *http.Client, method, path string, body, out any) (*http.Response, error) {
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
	// Authentication headers are set last so that user-supplied headers
	// cannot override them.
	if cfg.APIKey != "" {
		req.Header.Set("X-API-Key", cfg.APIKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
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

// Volume is a handle to a volume: its ID, name and auth token (official: the
// Volume instance). Obtain an instance through VolumeApi.Create/Connect, or
// build one locally with NewVolume. The volume content operations of the
// official SDK (reading, writing and listing files) are not part of this
// package: the Agents server does not serve the volume content API
// (/volumecontent).
type Volume struct {
	// VolumeID is the volume ID.
	VolumeID string
	// Name is the volume name.
	Name string
	// Token is the volume auth token of the official content API. Reserved:
	// the Agents server returns it empty.
	Token string
	// Domain is the content API destination of the official SDK. Reserved:
	// empty on the Agents server.
	Domain string

	config *ConnectionConfig
}

// NewVolume creates a local Volume instance with no API call
// (official: the Volume constructor); config defaults to NewConnectionConfig()
// when nil.
func NewVolume(volumeID, name, token, domain string, config *ConnectionConfig) *Volume {
	if config == nil {
		config = NewConnectionConfig()
	}
	return &Volume{VolumeID: volumeID, Name: name, Token: token, Domain: domain, config: config}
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

// volumeCreateClient returns the client for Create: the request timeout plus
// the time the server waits for the PVC to bind, so the client outlives the
// server-side wait and still has the request timeout for the rest of the
// call. The wait is added to a positive RequestTimeout only: 0 keeps the
// client without a timeout, as for the other requests, and a negative value
// is passed on unchanged. A custom HTTPClient is used untouched, like for
// the other requests.
func (c *ConnectionConfig) volumeCreateClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	timeout := c.RequestTimeout
	if timeout > 0 {
		timeout += time.Duration(c.volumeWaitSeconds()) * time.Second
	}
	return &http.Client{Timeout: timeout}
}

// volumeDefaultWaitSeconds is the time the Agents server waits for a PVC to
// bind when x-e2b-kruise-volume-wait-success-seconds is omitted, empty or
// not positive (consts.DefaultWaitBoundPVCTimeout on the server).
const volumeDefaultWaitSeconds = 60

// volumeWaitSeconds returns the time the server waits for the PVC to bind
// for this configuration, following the server's own resolution. Go strips
// leading and trailing spaces and tabs from the header values it sends, so
// the value is trimmed the same way first: what is then empty is treated by
// the server as an omitted header, like 0 or a negative value, which means
// the default of 60s; a positive value is waited for as given. A value the
// server rejects (not a number) is answered with 400 before any wait, so it
// adds nothing.
func (c *ConnectionConfig) volumeWaitSeconds() int {
	for k, v := range canonicalHeaders(c.Headers) {
		if k == "X-E2b-Kruise-Volume-Wait-Success-Seconds" {
			v = strings.Trim(v, " \t")
			n, err := strconv.Atoi(v)
			if v != "" && err != nil {
				return 0
			}
			if n > 0 {
				return n
			}
			break
		}
	}
	return volumeDefaultWaitSeconds
}

// volumeApplyHeaders sets the configured headers on the request under
// canonical names, so a map holding one name in two spellings (only possible
// when the map was assigned to ConnectionConfig.Headers directly; WithHeaders
// canonicalizes its keys) yields one header, the same for every call.
func volumeApplyHeaders(req *http.Request, headers map[string]string) {
	for k, v := range canonicalHeaders(headers) {
		req.Header.Set(k, v)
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

// volumeHTTPError converts a non-2xx response into the error mapping of the
// official Python SDK (handle_api_exception, e2b 2.68.0): 401, 429 and 503 map
// to AuthenticationError, RateLimitError and ServiceBusyError with a fixed
// text prefixed by the status, everything else to VolumeError with a
// "<status>: <message|body>" message. The body is used as text: e2b 2.68.0
// keeps it as bytes and renders a Python bytes literal there instead, such
// as b'not json', which is not replicated.
func volumeHTTPError(resp *http.Response) error {
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	content := string(body)
	message, truthy, ok := volumeErrorMessage(body)
	if ok {
		content = message
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		text := "401: Unauthorized, please check your credentials."
		if truthy {
			text += " - " + content
		}
		return &AuthenticationError{Message: text}
	case http.StatusTooManyRequests:
		text := "429: Rate limit exceeded, please try again later."
		if truthy {
			text += " - " + content
		}
		return &RateLimitError{Message: text}
	case http.StatusServiceUnavailable:
		text := "503: Service temporarily unavailable, please retry."
		if truthy {
			text += " - " + content
		}
		return &ServiceBusyError{Message: text}
	}
	return &VolumeError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("%d: %s", resp.StatusCode, content)}
}

// volumeErrorMessage returns the "message" member of a JSON object body the
// way the official Python SDK renders it, an f-string of the decoded value:
// text is that rendering and truthy tells whether the SDK's "if message"
// holds. ok is false when the member is absent or null, or the body is not a
// JSON object, which makes the SDK fall back to the raw body. Python prints
// its own repr of objects and arrays; they are rendered as JSON here, with
// the keys of an object sorted and without HTML escaping, so that "<", ">"
// and "&" stay as they are like in the Java client.
func volumeErrorMessage(body []byte) (text string, truthy, ok bool) {
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if decoder.Decode(&object) != nil {
		return "", false, false
	}
	value, present := object["message"]
	if !present || value == nil {
		return "", false, false
	}
	switch v := value.(type) {
	case string:
		return v, v != "", true
	case json.Number:
		number, err := v.Float64()
		return v.String(), err != nil || number != 0, true
	case bool:
		if v {
			return "True", true, true
		}
		return "False", false, true
	case map[string]any:
		return renderJSON(v), len(v) > 0, true
	case []any:
		return renderJSON(v), len(v) > 0, true
	}
	return "", false, false
}

// renderJSON marshals a decoded object or array for an error message. The
// encoder appends a newline, which is dropped.
func renderJSON(v any) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(v)
	return strings.TrimSuffix(buffer.String(), "\n")
}
