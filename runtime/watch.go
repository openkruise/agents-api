package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/filesystem"
)

// FilesystemEventType is the kind of change a filesystem event reports.
type FilesystemEventType string

const (
	// FilesystemEventChmod is reported when an entry's permissions changed.
	FilesystemEventChmod FilesystemEventType = "chmod"
	// FilesystemEventCreate is reported when an entry was created.
	FilesystemEventCreate FilesystemEventType = "create"
	// FilesystemEventRemove is reported when an entry was removed.
	FilesystemEventRemove FilesystemEventType = "remove"
	// FilesystemEventRename is reported when an entry was renamed.
	FilesystemEventRename FilesystemEventType = "rename"
	// FilesystemEventWrite is reported when an entry was written to.
	FilesystemEventWrite FilesystemEventType = "write"
)

// FilesystemEvent describes a change to an entry of a watched directory.
type FilesystemEvent struct {
	// Name is the path of the changed entry, relative to the watched
	// directory.
	Name string
	// Type is the kind of change.
	Type FilesystemEventType
}

// WatchOpts contains options for watching a directory.
type WatchOpts struct {
	// Recursive also watches the subdirectories of the directory.
	Recursive bool
	// Timeout is the maximum duration of the watch, from the moment it is
	// started. Once it expires the watch ends and WatchOpts.OnExit is called
	// with the timeout error. Zero uses the default of 60s, like the official
	// E2B SDK; a negative value disables the limit (the official SDK's
	// timeout of 0).
	Timeout time.Duration
	// RequestTimeout is the time limit for waiting for the watch to start —
	// the wait until the runtime confirms with a start event. Zero and a
	// negative value fall back to the client-level request timeout (60s by
	// default); like PtyCreateOpts.RequestTimeout, there is no value that
	// disables the wait. To relax it, set RequestTimeout itself to a larger
	// value.
	RequestTimeout time.Duration
	// OnExit is called exactly once when the watch has ended: with the error
	// that ended it, or with nil after WatchHandle.Stop or a clean end of
	// the stream. It is called from the goroutine that reads the watch
	// events, after the last event.
	OnExit func(err error)
}

// WatchHandle is a running directory watch. Call Stop to end it.
type WatchHandle struct {
	// stopped is set by Stop first: the stream is canceled right after, and
	// the error that ends it with is only that cancellation.
	stopped  atomic.Bool
	stopOnce sync.Once
	cancel   func()
}

// Stop stops watching the directory. WatchOpts.OnExit is then called once,
// with no error. It may be called more than once.
func (h *WatchHandle) Stop() {
	h.stopped.Store(true)
	h.stopOnce.Do(h.cancel)
}

// WatchDir starts watching a directory and calls onEvent for each change in
// it, from a background goroutine, until the watch ends: when WatchHandle.Stop
// is called, when WatchOpts.Timeout expires, when the context passed here is
// canceled or when the stream fails. WatchOpts.OnExit, when set, reports how it
// ended.
//
// The returned handle is ready: the runtime has confirmed the watch. Events
// of a kind this SDK does not know are skipped, like in the official E2B SDK.
func (f *Filesystem) WatchDir(ctx context.Context, path string, onEvent func(FilesystemEvent), opts ...WatchOpts) (*WatchHandle, error) {
	opt := WatchOpts{}
	if len(opts) > 0 {
		opt = opts[0]
	}

	req := connect.NewRequest(&filesystem.WatchDirRequest{
		Path:      path,
		Recursive: opt.Recursive,
	})
	f.setRPCHeaders(req)
	// The runtime sends keepalives on the watch stream so that an idle watch
	// is not dropped by a proxy in between.
	req.Header().Set(keepalivePingHeader, keepalivePingHeaderValue)

	overall := &overallTimeout{limit: streamTimeout(opt.Timeout), source: "WatchOpts.Timeout"}
	streamCtx, cancelStream := overall.arm(ctx)
	handle := &WatchHandle{cancel: cancelStream}

	// Like for a command, the wait for the watch to start is bounded by the
	// request timeout, and only that wait: the watchdog is disarmed once the
	// start event arrived.
	startTimeout, startTimeoutSource := f.watchStartTimeout(opt.RequestTimeout)
	var watchdog *time.Timer
	if startTimeout > 0 {
		watchdog = time.AfterFunc(startTimeout, cancelStream)
	}

	stream, err := f.resolvedStreamRPC().WatchDir(streamCtx, req)
	if err == nil && !stream.Receive() {
		stream.Close()
		err = stream.Err()
		if err == nil {
			err = errors.New("stream closed without start event")
		}
	}
	if err == nil && stream.Msg().GetStart() == nil {
		stream.Close()
		err = errors.New("expected start event")
	}
	if err != nil {
		cancelStream()
		if watchdog != nil && !watchdog.Stop() {
			return nil, fmt.Errorf("timed out after %s waiting for the watch to start (%s)", startTimeout, startTimeoutSource)
		}
		if err := overall.err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("failed to watch directory: %w", err)
	}
	if watchdog != nil {
		watchdog.Stop()
	}

	go handle.read(stream, onEvent, opt.OnExit, overall)
	return handle, nil
}

// read dispatches the watch events until the stream ends, then reports how it
// ended to onExit. It is the only reader and closer of the stream.
func (h *WatchHandle) read(
	stream *connect.ServerStreamForClient[filesystem.WatchDirResponse],
	onEvent func(FilesystemEvent),
	onExit func(error),
	overall *overallTimeout,
) {
	defer h.cancel()
	for stream.Receive() {
		event := stream.Msg().GetFilesystem()
		if event == nil || onEvent == nil {
			continue
		}
		eventType := mapFilesystemEventType(event.GetType())
		if eventType == "" {
			continue
		}
		onEvent(FilesystemEvent{Name: event.GetName(), Type: eventType})
	}
	stream.Close()

	err := stream.Err()
	if h.stopped.Load() {
		// Stop is what ended the stream: a clean end.
		err = nil
	} else if timeoutErr := overall.err(); timeoutErr != nil {
		err = timeoutErr
	}
	if onExit != nil {
		onExit(err)
	}
}

// watchStartTimeout resolves the limit for the wait until the watch starts:
// WatchOpts.RequestTimeout when set, else the request timeout of the HTTP
// client, which bounds the other filesystem requests. Zero means no limit.
func (f *Filesystem) watchStartTimeout(perCall time.Duration) (time.Duration, string) {
	if perCall > 0 {
		return perCall, "WatchOpts.RequestTimeout"
	}
	if f.httpClient != nil {
		return f.httpClient.Timeout, "the client-level request timeout"
	}
	return 0, "the client-level request timeout"
}

// mapFilesystemEventType maps an event type of the runtime; it returns an
// empty string for one this SDK does not know.
func mapFilesystemEventType(eventType filesystem.EventType) FilesystemEventType {
	switch eventType {
	case filesystem.EventType_EVENT_TYPE_CREATE:
		return FilesystemEventCreate
	case filesystem.EventType_EVENT_TYPE_WRITE:
		return FilesystemEventWrite
	case filesystem.EventType_EVENT_TYPE_REMOVE:
		return FilesystemEventRemove
	case filesystem.EventType_EVENT_TYPE_RENAME:
		return FilesystemEventRename
	case filesystem.EventType_EVENT_TYPE_CHMOD:
		return FilesystemEventChmod
	default:
		return ""
	}
}
