package runtime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/filesystem"
	"github.com/openkruise/agents-api/runtime/envd/filesystem/filesystemconnect"
)

// fakeFilesystem is an in-memory filesystem.Filesystem service for tests. Only
// the handlers a test sets behave; the rest return "unimplemented". Handler
// closures run on the server goroutine and must not touch *testing.T.
type fakeFilesystem struct {
	filesystemconnect.UnimplementedFilesystemHandler

	// watchDir answers the WatchDir RPC with the watch's events.
	watchDir func(ctx context.Context, req *connect.Request[filesystem.WatchDirRequest], stream *connect.ServerStream[filesystem.WatchDirResponse]) error
	// stat and move answer the matching unary RPC; a nil entry is answered
	// as a response without one, the way a runtime that reports nothing does.
	stat func() (*filesystem.EntryInfo, error)
	move func() (*filesystem.EntryInfo, error)
}

func (f *fakeFilesystem) WatchDir(ctx context.Context, req *connect.Request[filesystem.WatchDirRequest], stream *connect.ServerStream[filesystem.WatchDirResponse]) error {
	if f.watchDir == nil {
		return connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	return f.watchDir(ctx, req, stream)
}

func (f *fakeFilesystem) Stat(ctx context.Context, req *connect.Request[filesystem.StatRequest]) (*connect.Response[filesystem.StatResponse], error) {
	if f.stat == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	entry, err := f.stat()
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&filesystem.StatResponse{Entry: entry}), nil
}

func (f *fakeFilesystem) Move(ctx context.Context, req *connect.Request[filesystem.MoveRequest]) (*connect.Response[filesystem.MoveResponse], error) {
	if f.move == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	entry, err := f.move()
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&filesystem.MoveResponse{Entry: entry}), nil
}

// newFakeFilesystemServer serves fake over HTTP. It returns a Filesystem whose
// RPC client is unset, so that the streaming RPCs can only go through the
// streaming client, like with a Client built by NewWithConfig.
func newFakeFilesystemServer(t *testing.T, fake *fakeFilesystem) *Filesystem {
	t.Helper()
	_, handler := filesystemconnect.NewFilesystemHandler(fake)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	rpc := filesystemconnect.NewFilesystemClient(server.Client(), server.URL)
	filesystem := NewFilesystem(rpc, server.Client(), server.Client(), server.URL, map[string]string{
		"Authorization":  "Basic cm9vdDo=",
		"e2b-sandbox-id": "sbx-1",
	})
	// Leave only the streaming client: a watch going through Rpc would
	// panic on the nil client.
	filesystem.Rpc = nil
	return filesystem
}

// watchStart builds the response starting a watch.
func watchStart() *filesystem.WatchDirResponse {
	return &filesystem.WatchDirResponse{Event: &filesystem.WatchDirResponse_Start{Start: &filesystem.WatchDirResponse_StartEvent{}}}
}

// watchEvent builds a response carrying one filesystem event.
func watchEvent(name string, eventType filesystem.EventType) *filesystem.WatchDirResponse {
	return &filesystem.WatchDirResponse{Event: &filesystem.WatchDirResponse_Filesystem{
		Filesystem: &filesystem.FilesystemEvent{Name: name, Type: eventType},
	}}
}

// watchKeepalive builds the response the runtime sends to keep the stream
// alive.
func watchKeepalive() *filesystem.WatchDirResponse {
	return &filesystem.WatchDirResponse{Event: &filesystem.WatchDirResponse_Keepalive{Keepalive: &filesystem.WatchDirResponse_KeepAlive{}}}
}

// watchRequest is what the fake runtime saw of a WatchDir request.
type watchRequest struct {
	msg    *filesystem.WatchDirRequest
	header http.Header
}

// recordWatchDir reports a WatchDir request, then sends the given events and
// blocks until done is closed or the client goes away.
func recordWatchDir(requests chan<- watchRequest, events []*filesystem.WatchDirResponse, done <-chan struct{}) func(ctx context.Context, req *connect.Request[filesystem.WatchDirRequest], stream *connect.ServerStream[filesystem.WatchDirResponse]) error {
	return func(ctx context.Context, req *connect.Request[filesystem.WatchDirRequest], stream *connect.ServerStream[filesystem.WatchDirResponse]) error {
		requests <- watchRequest{msg: req.Msg, header: req.Header().Clone()}
		for _, event := range events {
			if err := stream.Send(event); err != nil {
				return err
			}
		}
		select {
		case <-done:
		case <-ctx.Done():
		}
		return nil
	}
}

// expectWatchEvent receives one event from the channel, failing the test if
// none arrives in time.
func expectWatchEvent(t *testing.T, events <-chan FilesystemEvent, wantName string, wantType FilesystemEventType) {
	t.Helper()
	select {
	case got := <-events:
		if got.Name != wantName || got.Type != wantType {
			t.Errorf("onEvent got %+v, want %q of type %q", got, wantName, wantType)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("onEvent was not called, want %q of type %q", wantName, wantType)
	}
}

// TestWatchDirDispatchesEvents verifies the watch contract: the request names
// the directory and carries the keepalive header, and the filesystem events
// are handed to onEvent as they arrive — keepalives and events of an unknown
// type left out — until the stream ends cleanly, which onExit reports.
func TestWatchDirDispatchesEvents(t *testing.T) {
	finish := make(chan struct{})
	requests := make(chan watchRequest, 1)
	fake := &fakeFilesystem{}
	fake.watchDir = recordWatchDir(requests, []*filesystem.WatchDirResponse{
		watchStart(),
		watchEvent("notes.txt", filesystem.EventType_EVENT_TYPE_CREATE),
		watchKeepalive(),
		watchEvent("", filesystem.EventType_EVENT_TYPE_UNSPECIFIED),
		watchEvent("notes.txt", filesystem.EventType_EVENT_TYPE_WRITE),
	}, finish)
	filesystem := newFakeFilesystemServer(t, fake)
	unblock := finishOnce(finish)
	t.Cleanup(unblock)

	events := make(chan FilesystemEvent, 4)
	exits := make(chan error, 2)
	if _, err := filesystem.WatchDir(context.Background(), "/home/user/dir", func(event FilesystemEvent) {
		events <- event
	}, WatchOpts{
		Recursive: true,
		OnExit:    func(err error) { exits <- err },
	}); err != nil {
		t.Fatalf("WatchDir() error = %v", err)
	}

	got := <-requests
	if got.msg.GetPath() != "/home/user/dir" || !got.msg.GetRecursive() {
		t.Errorf("WatchDirRequest = %v, want /home/user/dir watched recursively", got.msg)
	}
	if got.header.Get(keepalivePingHeader) != keepalivePingHeaderValue {
		t.Errorf("%s header = %q, want %q", keepalivePingHeader, got.header.Get(keepalivePingHeader), keepalivePingHeaderValue)
	}
	if got.header.Get("e2b-sandbox-id") != "sbx-1" {
		t.Errorf("e2b-sandbox-id header = %q, want sbx-1", got.header.Get("e2b-sandbox-id"))
	}

	expectWatchEvent(t, events, "notes.txt", FilesystemEventCreate)
	expectWatchEvent(t, events, "notes.txt", FilesystemEventWrite)
	select {
	case extra := <-events:
		t.Errorf("onEvent was called for %+v, want keepalives and unknown event types left out", extra)
	default:
	}

	// A clean end of the stream is reported without an error.
	unblock()
	select {
	case err := <-exits:
		if err != nil {
			t.Errorf("onExit error = %v, want nil after a clean end", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("onExit was not called after the stream ended")
	}
}

// TestWatchDirStopCallsOnExitWithoutError pins Stop: the watch is released and
// onExit is called once, with no error — the stream failing afterwards is
// only the cancellation.
func TestWatchDirStopCallsOnExitWithoutError(t *testing.T) {
	requests := make(chan watchRequest, 1)
	done := make(chan struct{})
	fake := &fakeFilesystem{}
	fake.watchDir = recordWatchDir(requests, []*filesystem.WatchDirResponse{watchStart()}, done)
	filesystem := newFakeFilesystemServer(t, fake)

	exits := make(chan error, 2)
	handle, err := filesystem.WatchDir(context.Background(), "/tmp", nil, WatchOpts{
		OnExit: func(err error) { exits <- err },
	})
	if err != nil {
		t.Fatalf("WatchDir() error = %v", err)
	}

	handle.Stop()
	select {
	case err := <-exits:
		if err != nil {
			t.Errorf("onExit error = %v, want nil after Stop", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("onExit was not called after Stop")
	}
	// Stopping again neither calls onExit again nor blocks.
	handle.Stop()
	select {
	case err := <-exits:
		t.Errorf("onExit was called a second time with %v, want it called once", err)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestWatchDirTimeout verifies WatchOpts.Timeout: a watch that outlives it
// ends, and onExit reports the limit that ended it.
func TestWatchDirTimeout(t *testing.T) {
	requests := make(chan watchRequest, 1)
	done := make(chan struct{})
	fake := &fakeFilesystem{}
	fake.watchDir = recordWatchDir(requests, []*filesystem.WatchDirResponse{watchStart()}, done)
	filesystem := newFakeFilesystemServer(t, fake)

	exits := make(chan error, 1)
	if _, err := filesystem.WatchDir(context.Background(), "/tmp", nil, WatchOpts{
		Timeout: 100 * time.Millisecond,
		OnExit:  func(err error) { exits <- err },
	}); err != nil {
		t.Fatalf("WatchDir() error = %v", err)
	}

	select {
	case err := <-exits:
		if err == nil {
			t.Fatal("onExit error = nil, want a timeout error")
		}
		if !strings.Contains(err.Error(), "WatchOpts.Timeout") || !strings.Contains(err.Error(), "timed out after 100ms") {
			t.Errorf("onExit error = %v, want a timeout error naming WatchOpts.Timeout", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not end once WatchOpts.Timeout expired")
	}
}

// TestWatchDirRejectsMissingStartEvent pins that a stream whose first event
// is not the start event fails the watch instead of being reported as ready.
func TestWatchDirRejectsMissingStartEvent(t *testing.T) {
	requests := make(chan watchRequest, 1)
	done := make(chan struct{})
	fake := &fakeFilesystem{}
	fake.watchDir = recordWatchDir(requests, []*filesystem.WatchDirResponse{watchEvent("a", filesystem.EventType_EVENT_TYPE_CREATE)}, done)
	filesystem := newFakeFilesystemServer(t, fake)

	_, err := filesystem.WatchDir(context.Background(), "/tmp", nil)
	if err == nil || !strings.Contains(err.Error(), "expected start event") {
		t.Errorf("WatchDir() error = %v, want an error about the missing start event", err)
	}
}

// TestWatchDirStartTimeout verifies WatchOpts.RequestTimeout: it bounds the
// wait for the watch to start.
func TestWatchDirStartTimeout(t *testing.T) {
	finish := make(chan struct{})
	fake := &fakeFilesystem{}
	fake.watchDir = func(ctx context.Context, req *connect.Request[filesystem.WatchDirRequest], stream *connect.ServerStream[filesystem.WatchDirResponse]) error {
		// Never confirm the watch: the client's limit must end the wait.
		select {
		case <-finish:
		case <-ctx.Done():
		}
		return nil
	}
	filesystem := newFakeFilesystemServer(t, fake)
	unblock := finishOnce(finish)
	t.Cleanup(unblock)

	_, err := filesystem.WatchDir(context.Background(), "/tmp", nil, WatchOpts{RequestTimeout: 100 * time.Millisecond})
	if err == nil {
		t.Fatal("WatchDir() error = nil, want a timeout error")
	}
	if !strings.Contains(err.Error(), "WatchOpts.RequestTimeout") || !strings.Contains(err.Error(), "waiting for the watch to start") {
		t.Errorf("WatchDir() error = %v, want a timeout error naming WatchOpts.RequestTimeout", err)
	}
}

// TestWatchDirSurfacesRejection pins that a runtime rejecting the watch is
// reported, wrapped like the other filesystem errors.
func TestWatchDirSurfacesRejection(t *testing.T) {
	fake := &fakeFilesystem{}
	fake.watchDir = func(ctx context.Context, req *connect.Request[filesystem.WatchDirRequest], stream *connect.ServerStream[filesystem.WatchDirResponse]) error {
		return connect.NewError(connect.CodeNotFound, errors.New("no such directory"))
	}
	filesystem := newFakeFilesystemServer(t, fake)

	_, err := filesystem.WatchDir(context.Background(), "/missing", nil)
	if err == nil {
		t.Fatal("WatchDir() error = nil, want the runtime's rejection")
	}
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("WatchDir() error = %v, want a not-found error", err)
	}
}

// TestFilesystemReturnsEmptyEntryInfo pins that rename and getInfo return an
// empty EntryInfo, as the official E2B Python SDK 2.68.0 does, instead of
// failing, when the runtime reports no entry.
func TestFilesystemReturnsEmptyEntryInfo(t *testing.T) {
	for name, call := range map[string]func(ctx context.Context, filesystem *Filesystem) (*EntryInfo, error){
		"Rename": func(ctx context.Context, filesystem *Filesystem) (*EntryInfo, error) {
			return filesystem.Rename(ctx, "/a", "/b")
		},
		"GetInfo": func(ctx context.Context, filesystem *Filesystem) (*EntryInfo, error) {
			return filesystem.GetInfo(ctx, "/a")
		},
	} {
		t.Run(name, func(t *testing.T) {
			noEntry := func() (*filesystem.EntryInfo, error) { return nil, nil }
			fake := &fakeFilesystem{stat: noEntry, move: noEntry}
			_, handler := filesystemconnect.NewFilesystemHandler(fake)
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)
			rpc := filesystemconnect.NewFilesystemClient(server.Client(), server.URL)
			filesystem := NewFilesystem(rpc, server.Client(), server.Client(), server.URL, nil)

			info, err := call(context.Background(), filesystem)
			if err != nil {
				t.Fatalf("%s() error = %v, want no error", name, err)
			}
			if info == nil {
				t.Fatalf("%s() = nil, want an empty EntryInfo", name)
			}
			if *info != (EntryInfo{}) {
				t.Errorf("%s() = %+v, want an empty EntryInfo", name, *info)
			}
		})
	}
}
