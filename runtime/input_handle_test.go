package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/process"
)

// describeStreamInput renders a StreamInput stream's events in arrival order,
// for comparing against what a test expects to have been sent.
func describeStreamInput(events []*process.StreamInputRequest) []string {
	described := make([]string, 0, len(events))
	for _, event := range events {
		var item string
		switch {
		case event.GetStart() != nil:
			item = fmt.Sprintf("start:%d", event.GetStart().GetProcess().GetPid())
		case event.GetData() != nil && event.GetData().GetInput().GetPty() != nil:
			item = fmt.Sprintf("pty:%q", event.GetData().GetInput().GetPty())
		case event.GetData() != nil:
			item = fmt.Sprintf("stdin:%q", event.GetData().GetInput().GetStdin())
		case event.GetKeepalive() != nil:
			item = "keepalive"
		default:
			item = "unknown"
		}
		described = append(described, item)
	}
	return described
}

// streamInputResult carries what the fake StreamInput handler observed back to
// the test goroutine.
type streamInputResult struct {
	events []*process.StreamInputRequest
	header http.Header
}

// recordStreamInput adapts a fake StreamInput handler that answers after
// reading the whole stream, reporting the events and request headers it got.
func recordStreamInput(results chan<- streamInputResult) func(ctx context.Context, stream *connect.ClientStream[process.StreamInputRequest]) (*connect.Response[process.StreamInputResponse], error) {
	return func(ctx context.Context, stream *connect.ClientStream[process.StreamInputRequest]) (*connect.Response[process.StreamInputResponse], error) {
		events, err := receiveStreamInput(stream)
		results <- streamInputResult{events: events, header: stream.RequestHeader()}
		if err != nil {
			return nil, err
		}
		return connect.NewResponse(&process.StreamInputResponse{}), nil
	}
}

// TestStreamInputSendsInputInOrderAndEnds verifies the input stream contract:
// the stream starts with the process selector, input arrives in Send order and
// Close ends the stream, acknowledged by the runtime.
func TestStreamInputSendsInputInOrderAndEnds(t *testing.T) {
	results := make(chan streamInputResult, 1)
	fake := &fakeProcess{}
	fake.streamInput = recordStreamInput(results)
	commands := newFakeProcessServer(t, fake)

	input := commands.StreamInput(context.Background(), 42)
	for _, data := range []string{"hello ", "", "world\n"} {
		if err := input.Send([]byte(data)); err != nil {
			t.Fatalf("Send(%q) error = %v", data, err)
		}
	}
	if err := input.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	got := strings.Join(describeStreamInput((<-results).events), " ")
	want := `start:42 stdin:"hello " stdin:"" stdin:"world\n"`
	if got != want {
		t.Errorf("StreamInput events = %s, want %s", got, want)
	}
}

// TestStreamInputSendsSandboxHeaders verifies the input stream carries the
// configured headers, which route the request to the sandbox.
func TestStreamInputSendsSandboxHeaders(t *testing.T) {
	results := make(chan streamInputResult, 1)
	fake := &fakeProcess{}
	fake.streamInput = recordStreamInput(results)
	commands := newFakeProcessServer(t, fake)

	input := commands.StreamInput(context.Background(), 42)
	if err := input.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if header := (<-results).header; header.Get("e2b-sandbox-id") != "sbx-1" || header.Get("Authorization") != "Basic cm9vdDo=" {
		t.Errorf("StreamInput headers = %v, want the sandbox id and Authorization headers", header)
	}
}

// TestStreamInputRejectsSendAfterClose pins that input is refused once the
// handle is closed or its stream ended, matching the official E2B SDK.
func TestStreamInputRejectsSendAfterClose(t *testing.T) {
	results := make(chan streamInputResult, 1)
	fake := &fakeProcess{}
	fake.streamInput = recordStreamInput(results)
	commands := newFakeProcessServer(t, fake)

	input := commands.StreamInput(context.Background(), 42)
	if err := input.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	err := input.Send([]byte("late"))
	if !errors.Is(err, errInputHandleClosed) {
		t.Errorf("Send() after Close error = %v, want %v", err, errInputHandleClosed)
	}
	// A second Close waits for the same end and reports the same result.
	if err := input.Close(); err != nil {
		t.Errorf("second Close() error = %v, want nil", err)
	}
}

// TestStreamInputSurfacesRejection pins that a stream the runtime rejects is
// reported by Close — and by Send once the failure is known — with the
// runtime's error code.
func TestStreamInputSurfacesRejection(t *testing.T) {
	fake := &fakeProcess{}
	fake.streamInput = func(ctx context.Context, stream *connect.ClientStream[process.StreamInputRequest]) (*connect.Response[process.StreamInputResponse], error) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("process not found"))
	}
	commands := newFakeProcessServer(t, fake)

	input := commands.StreamInput(context.Background(), 404)
	// Send only queues, so the rejection surfaces from Close.
	_ = input.Send([]byte("x"))
	err := input.Close()
	if err == nil {
		t.Fatal("Close() error = nil, want the runtime's rejection")
	}
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("Close() error = %v, want a not-found error", err)
	}
	if sendErr := input.Send([]byte("y")); !errors.Is(sendErr, err) {
		t.Errorf("Send() after the failure error = %v, want the failure %v", sendErr, err)
	}
}

// TestStreamInputTimeoutFailsClose verifies StreamInputOpts.Timeout: it bounds
// the whole stream, so a stream left open without Close is cut when it
// expires, and the expiry is reported with the option name.
func TestStreamInputTimeoutFailsClose(t *testing.T) {
	results := make(chan streamInputResult, 1)
	fake := &fakeProcess{}
	fake.streamInput = recordStreamInput(results)
	commands := newFakeProcessServer(t, fake)

	input := commands.StreamInput(context.Background(), 42, StreamInputOpts{Timeout: 100 * time.Millisecond})
	if err := input.Send([]byte("x")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	// Left open without Close, only the limit can end the stream.
	select {
	case <-input.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the input stream did not end once StreamInputOpts.Timeout expired")
	}

	err := input.Close()
	if err == nil {
		t.Fatal("Close() error = nil, want a timeout error")
	}
	if !strings.Contains(err.Error(), "StreamInputOpts.Timeout") || !strings.Contains(err.Error(), "timed out after 100ms") {
		t.Errorf("Close() error = %v, want a timeout error naming StreamInputOpts.Timeout", err)
	}
	if sendErr := input.Send([]byte("y")); !errors.Is(sendErr, err) {
		t.Errorf("Send() after the timeout error = %v, want the timeout error %v", sendErr, err)
	}
	if got := strings.Join(describeStreamInput((<-results).events), " "); got != `start:42 stdin:"x"` {
		t.Errorf("StreamInput events = %s, want the start event and the sent input only", got)
	}
}

// TestStreamInputKeepsIdleStreamAlive verifies that an idle input stream
// sends a keepalive instead of going quiet.
func TestStreamInputKeepsIdleStreamAlive(t *testing.T) {
	keepalives := make(chan struct{}, 1)
	fake := &fakeProcess{}
	fake.streamInput = func(ctx context.Context, stream *connect.ClientStream[process.StreamInputRequest]) (*connect.Response[process.StreamInputResponse], error) {
		for stream.Receive() {
			if stream.Msg().GetKeepalive() != nil {
				keepalives <- struct{}{}
				break
			}
		}
		return connect.NewResponse(&process.StreamInputResponse{}), stream.Err()
	}
	commands := newFakeProcessServer(t, fake)

	// Nothing to send and no timeout: only the keepalive keeps the stream
	// busy.
	input := newCommandInputHandleWithKeepalive(commands, 42, false, StreamInputOpts{Timeout: -1}, context.Background(), 20*time.Millisecond)
	select {
	case <-keepalives:
	case <-time.After(5 * time.Second):
		t.Fatal("the idle input stream sent no keepalive")
	}
	if err := input.Close(); err != nil {
		t.Errorf("Close() error = %v", err)
	}
}
