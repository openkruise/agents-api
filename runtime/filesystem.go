package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/filesystem"
	"github.com/openkruise/agents-api/runtime/envd/filesystem/filesystemconnect"
)

const (
	runtimeFilesRoute = "/files"
)

// EntryType represents the type of a filesystem entry.
type EntryType string

const (
	EntryTypeFile    EntryType = "file"
	EntryTypeDir     EntryType = "directory"
	EntryTypeSymlink EntryType = "symlink"
)

// EntryInfo represents information about a filesystem entry.
type EntryInfo struct {
	Name          string
	Type          EntryType
	Path          string
	Size          int64
	Mode          uint32
	Permissions   string
	Owner         string
	Group         string
	ModifiedTime  time.Time
	SymlinkTarget *string
}

// WriteInfo contains information about a written file.
type WriteInfo struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

// Filesystem provides filesystem operations in the sandbox over the official
type Filesystem struct {
	// Rpc is the client used for request/response filesystem RPCs (ListDir,
	// Stat, Move...). Its HTTP client carries the client-level request
	// timeout.
	Rpc filesystemconnect.FilesystemClient
	// StreamRPC is the client used for the streaming filesystem RPC
	// (WatchDir). It is built on the streaming HTTP client with no overall
	// timeout, so a long watch is not cut off by the client-level request
	// timeout; the wait for the watch to start is bounded separately (see
	// WatchOpts.RequestTimeout). It falls back to Rpc when unset.
	StreamRPC       filesystemconnect.FilesystemClient
	httpClient      *http.Client
	streamingClient *http.Client // no overall timeout; for streaming responses
	runtimeURL      string
	baseFileURL     *url.URL // pre-parsed base URL for file operations
	headers         map[string]string
}

// NewFilesystem creates a new Filesystem instance backed by the gRPC client
// and HTTP client for file content read/write.
// streamingClient is used for streaming operations (Timeout=0); if nil,
// ReadStream falls back to httpClient and WatchDir to the RPC client, which
// the client-level request timeout then cuts off.
func NewFilesystem(rpc filesystemconnect.FilesystemClient, httpClient, streamingClient *http.Client, runtimeURL string, headers map[string]string) *Filesystem {
	// Pre-parse the base file URL to avoid repeated parsing on every request.
	baseURL, err := url.Parse(runtimeURL + runtimeFilesRoute)
	if err != nil {
		baseURL = &url.URL{} // fallback; buildFileReadRequest will surface a clear error
	}
	streamRPC := rpc
	if streamingClient != nil {
		streamRPC = filesystemconnect.NewFilesystemClient(streamingClient, runtimeURL)
	}
	return &Filesystem{
		Rpc:             rpc,
		StreamRPC:       streamRPC,
		httpClient:      httpClient,
		streamingClient: streamingClient,
		runtimeURL:      runtimeURL,
		baseFileURL:     baseURL,
		headers:         headers,
	}
}

// Read reads the content of a file and returns it as a byte slice.
// An optional user can be provided to run the operation as that user.
// When omitted, no username is sent and envd runs the operation as its
// configured default user (official E2B semantics).
func (f *Filesystem) Read(ctx context.Context, path string, user ...string) ([]byte, error) {
	req, err := f.buildFileReadRequest(ctx, path, user...)
	if err != nil {
		return nil, err
	}

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to read file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("file not found: %s", path)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("failed to read file (status %d): %s", resp.StatusCode, string(body))
	}

	return io.ReadAll(resp.Body)
}

// ReadStream opens a stream to the file content. The caller must Close the
// returned ReadCloser. Cancellation and deadlines are controlled via ctx.
//
// Unlike Read which loads the entire file into memory, ReadStream returns the
// raw HTTP response body, keeping memory usage constant regardless of file size.
func (f *Filesystem) ReadStream(ctx context.Context, path string, user ...string) (io.ReadCloser, error) {
	req, err := f.buildFileReadRequest(ctx, path, user...)
	if err != nil {
		return nil, err
	}

	client := f.streamingClient
	if client == nil {
		client = f.httpClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to read file stream: %w", err)
	}

	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, fmt.Errorf("file not found: %s", path)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("failed to read file (status %d): %s", resp.StatusCode, string(body))
	}

	// Caller is responsible for closing the returned ReadCloser to release
	// the underlying HTTP connection back to the pool.
	return resp.Body, nil
}

// ReadText reads the content of a file and returns it as a string.
// An optional user can be provided to run the operation as that user.
// When omitted, no username is sent and envd runs the operation as its
// configured default user (official E2B semantics).
func (f *Filesystem) ReadText(ctx context.Context, path string, user ...string) (string, error) {
	data, err := f.Read(ctx, path, user...)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// Write writes content to a file. If the file doesn't exist, it will be created.
// If the file already exists, it will be overwritten.
// Writing to a path whose parent directories don't exist will create them automatically.
// An optional user can be provided to run the operation as that user.
// When omitted, no username is sent and envd runs the operation as its
// configured default user (official E2B semantics).
func (f *Filesystem) Write(ctx context.Context, path string, data []byte, user ...string) (*WriteInfo, error) {
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", path)
	if err != nil {
		return nil, fmt.Errorf("failed to create form file: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return nil, fmt.Errorf("failed to write data to form: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("failed to close multipart writer: %w", err)
	}

	u := *f.baseFileURL // shallow copy of pre-parsed URL
	q := u.Query()
	q.Set("path", path)
	// Official E2B semantics: a username is sent only when explicitly
	// provided; without one envd runs the operation as its configured
	// default user. (The official SDKs also send "user" for envd < 0.4.0,
	// which never had a default user; the envd versions supported here all
	// do, so that legacy fallback is intentionally not implemented.)
	if len(user) > 0 && user[0] != "" {
		q.Set("username", user[0])
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	f.setHTTPHeaders(req)

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to write file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("failed to write file (status %d): %s", resp.StatusCode, string(respBody))
	}

	var results []WriteInfo
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		// If we can't decode, return a basic WriteInfo with the path
		return &WriteInfo{Path: path}, nil
	}
	if len(results) == 0 {
		return &WriteInfo{Path: path}, nil
	}
	return &results[0], nil
}

// WriteText writes a string to a file (convenience wrapper around Write).
// An optional user can be provided to run the operation as that user.
// When omitted, no username is sent and envd runs the operation as its
// configured default user (official E2B semantics).
func (f *Filesystem) WriteText(ctx context.Context, path string, content string, user ...string) (*WriteInfo, error) {
	return f.Write(ctx, path, []byte(content), user...)
}

// List lists entries in a directory.
func (f *Filesystem) List(ctx context.Context, path string, depth ...int32) ([]EntryInfo, error) {
	d := uint32(1)
	if len(depth) > 0 && depth[0] >= 1 {
		d = uint32(depth[0])
	}

	req := connect.NewRequest(&filesystem.ListDirRequest{
		Path:  path,
		Depth: d,
	})
	f.setRPCHeaders(req)

	resp, err := f.Rpc.ListDir(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to list directory: %w", err)
	}

	entries := make([]EntryInfo, 0, len(resp.Msg.Entries))
	for _, entry := range resp.Msg.Entries {
		entryType := mapFileType(entry.Type)
		if entryType == "" {
			continue
		}
		entries = append(entries, convertEntryInfo(entry))
	}

	return entries, nil
}

// Exists checks if a file or directory exists.
func (f *Filesystem) Exists(ctx context.Context, path string) (bool, error) {
	req := connect.NewRequest(&filesystem.StatRequest{Path: path})
	f.setRPCHeaders(req)

	_, err := f.Rpc.Stat(ctx, req)
	if err != nil {
		if connectErr, ok := err.(*connect.Error); ok && connectErr.Code() == connect.CodeNotFound {
			return false, nil
		}
		return false, fmt.Errorf("failed to check existence: %w", err)
	}

	return true, nil
}

// GetInfo returns information about a file or directory.
// As in the official E2B Python SDK 2.68.0, a runtime that reports no entry
// yields an empty EntryInfo rather than an error.
func (f *Filesystem) GetInfo(ctx context.Context, path string) (*EntryInfo, error) {
	req := connect.NewRequest(&filesystem.StatRequest{Path: path})
	f.setRPCHeaders(req)

	resp, err := f.Rpc.Stat(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to get file info: %w", err)
	}

	info := convertOptionalEntryInfo(resp.Msg.Entry)
	return &info, nil
}

// Remove removes a file or directory.
func (f *Filesystem) Remove(ctx context.Context, path string) error {
	req := connect.NewRequest(&filesystem.RemoveRequest{Path: path})
	f.setRPCHeaders(req)

	_, err := f.Rpc.Remove(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to remove: %w", err)
	}

	return nil
}

// Rename renames/moves a file or directory.
// As in the official E2B Python SDK 2.68.0, a runtime that reports no entry
// yields an empty EntryInfo rather than an error.
func (f *Filesystem) Rename(ctx context.Context, oldPath, newPath string) (*EntryInfo, error) {
	req := connect.NewRequest(&filesystem.MoveRequest{
		Source:      oldPath,
		Destination: newPath,
	})
	f.setRPCHeaders(req)

	resp, err := f.Rpc.Move(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to rename: %w", err)
	}

	info := convertOptionalEntryInfo(resp.Msg.Entry)
	return &info, nil
}

// MakeDir creates a new directory (and all parent directories if needed).
func (f *Filesystem) MakeDir(ctx context.Context, path string) (bool, error) {
	req := connect.NewRequest(&filesystem.MakeDirRequest{Path: path})
	f.setRPCHeaders(req)

	_, err := f.Rpc.MakeDir(ctx, req)
	if err != nil {
		if connectErr, ok := err.(*connect.Error); ok && connectErr.Code() == connect.CodeAlreadyExists {
			return false, nil
		}
		return false, fmt.Errorf("failed to make directory: %w", err)
	}

	return true, nil
}

func mapFileType(ft filesystem.FileType) EntryType {
	switch ft {
	case filesystem.FileType_FILE_TYPE_FILE:
		return EntryTypeFile
	case filesystem.FileType_FILE_TYPE_DIRECTORY:
		return EntryTypeDir
	case filesystem.FileType_FILE_TYPE_SYMLINK:
		return EntryTypeSymlink
	default:
		return ""
	}
}

// convertOptionalEntryInfo converts an entry the runtime may leave unset to an
// empty EntryInfo.
func convertOptionalEntryInfo(entry *filesystem.EntryInfo) EntryInfo {
	if entry == nil {
		return EntryInfo{}
	}
	return convertEntryInfo(entry)
}

func convertEntryInfo(entry *filesystem.EntryInfo) EntryInfo {
	info := EntryInfo{
		Name:        entry.Name,
		Type:        mapFileType(entry.Type),
		Path:        entry.Path,
		Size:        entry.Size,
		Mode:        entry.Mode,
		Permissions: entry.Permissions,
		Owner:       entry.Owner,
		Group:       entry.Group,
	}

	if entry.ModifiedTime != nil {
		info.ModifiedTime = entry.ModifiedTime.AsTime()
	}

	if entry.SymlinkTarget != nil {
		target := *entry.SymlinkTarget
		info.SymlinkTarget = &target
	}

	return info
}

// buildFileReadRequest constructs an HTTP GET request for reading file content.
// Shared by Read and ReadStream to avoid URL/header duplication.
func (f *Filesystem) buildFileReadRequest(ctx context.Context, path string, user ...string) (*http.Request, error) {
	u := *f.baseFileURL // shallow copy of pre-parsed URL
	q := u.Query()
	q.Set("path", path)
	// Official E2B semantics: a username is sent only when explicitly
	// provided; without one envd runs the operation as its configured
	// default user (see the comment on the Write path for the legacy
	// envd < 0.4.0 fallback note).
	if len(user) > 0 && user[0] != "" {
		q.Set("username", user[0])
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	f.setHTTPHeaders(req)
	return req, nil
}

// resolvedStreamRPC returns the client for the streaming filesystem RPC,
// falling back to Rpc when StreamRPC is unset, as a Filesystem constructed as
// a struct literal leaves it.
func (f *Filesystem) resolvedStreamRPC() filesystemconnect.FilesystemClient {
	if f.StreamRPC != nil {
		return f.StreamRPC
	}
	return f.Rpc
}

func (f *Filesystem) setRPCHeaders(req interface{ Header() http.Header }) {
	for k, v := range f.headers {
		req.Header().Set(k, v)
	}
}

func (f *Filesystem) setHTTPHeaders(req *http.Request) {
	for k, v := range f.headers {
		req.Header.Set(k, v)
	}
}
