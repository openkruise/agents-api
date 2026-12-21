package runtime

import (
	"context"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/process"
	"github.com/openkruise/agents-api/runtime/envd/process/processconnect"
)

var errNotImplemented = errors.New("not implemented")

// finishOnce returns a function that closes done on its first call only, so a
// test can finish a stream early and its cleanup can call it again.
func finishOnce(done chan struct{}) func() {
	return sync.OnceFunc(func() { close(done) })
}

// fakeProcess is an in-memory process.Process service for tests. Only the
// handlers a test sets behave; the rest return "unimplemented". Handler
// closures run on the server goroutine and must not touch *testing.T.
type fakeProcess struct {
	processconnect.UnimplementedProcessHandler

	start func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error
	// connectEvents answers the Connect RPC; like the runtime, it answers
	// with the process's events. req exposes the request the client sent.
	connectEvents func(ctx context.Context, req *connect.Request[process.ConnectRequest], stream *connect.ServerStream[process.ConnectResponse]) error
	// streamInput consumes one StreamInput stream.
	streamInput func(ctx context.Context, stream *connect.ClientStream[process.StreamInputRequest]) (*connect.Response[process.StreamInputResponse], error)
	// onUpdate, onSendInput and onSendSignal observe the matching unary RPC.
	onUpdate     func(req *process.UpdateRequest)
	onSendInput  func(req *process.SendInputRequest)
	onSendSignal func(req *process.SendSignalRequest)
}

func (f *fakeProcess) Start(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
	if f.start == nil {
		return connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	return f.start(ctx, req, stream)
}

func (f *fakeProcess) Connect(ctx context.Context, req *connect.Request[process.ConnectRequest], stream *connect.ServerStream[process.ConnectResponse]) error {
	if f.connectEvents == nil {
		return connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	return f.connectEvents(ctx, req, stream)
}

func (f *fakeProcess) StreamInput(ctx context.Context, stream *connect.ClientStream[process.StreamInputRequest]) (*connect.Response[process.StreamInputResponse], error) {
	if f.streamInput == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	return f.streamInput(ctx, stream)
}

func (f *fakeProcess) Update(ctx context.Context, req *connect.Request[process.UpdateRequest]) (*connect.Response[process.UpdateResponse], error) {
	if f.onUpdate == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	f.onUpdate(req.Msg)
	return connect.NewResponse(&process.UpdateResponse{}), nil
}

func (f *fakeProcess) SendInput(ctx context.Context, req *connect.Request[process.SendInputRequest]) (*connect.Response[process.SendInputResponse], error) {
	if f.onSendInput == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	f.onSendInput(req.Msg)
	return connect.NewResponse(&process.SendInputResponse{}), nil
}

func (f *fakeProcess) SendSignal(ctx context.Context, req *connect.Request[process.SendSignalRequest]) (*connect.Response[process.SendSignalResponse], error) {
	if f.onSendSignal == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented)
	}
	f.onSendSignal(req.Msg)
	return connect.NewResponse(&process.SendSignalResponse{}), nil
}

// newFakeProcessServer serves fake over HTTP and returns a Commands client
// for it.
func newFakeProcessServer(t *testing.T, fake *fakeProcess) *Commands {
	t.Helper()
	_, handler := processconnect.NewProcessHandler(fake)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	rpc := processconnect.NewProcessClient(server.Client(), server.URL)
	return NewCommands(rpc, map[string]string{
		"Authorization":    "Basic cm9vdDo=",
		"e2b-sandbox-id":   "sbx-1",
		"e2b-sandbox-port": "49983",
	})
}

// ptyEvent builds a StartResponse carrying PTY output.
func ptyEvent(data []byte) *process.StartResponse {
	return &process.StartResponse{
		Event: &process.ProcessEvent{
			Event: &process.ProcessEvent_Data{
				Data: &process.ProcessEvent_DataEvent{
					Output: &process.ProcessEvent_DataEvent_Pty{
						Pty: data,
					},
				},
			},
		},
	}
}

// stderrEvent builds a StartResponse carrying a stderr chunk.
func stderrEvent(text string) *process.StartResponse {
	return &process.StartResponse{
		Event: &process.ProcessEvent{
			Event: &process.ProcessEvent_Data{
				Data: &process.ProcessEvent_DataEvent{
					Output: &process.ProcessEvent_DataEvent_Stderr{
						Stderr: []byte(text),
					},
				},
			},
		},
	}
}

// connectResponse wraps a ProcessEvent in a ConnectResponse, the way the
// runtime delivers a connected process's events.
func connectResponse(event *process.ProcessEvent) *process.ConnectResponse {
	return &process.ConnectResponse{Event: event}
}

// receiveStreamInput reads a StreamInput stream to its end and returns its
// events in arrival order. It runs on the server goroutine.
func receiveStreamInput(stream *connect.ClientStream[process.StreamInputRequest]) ([]*process.StreamInputRequest, error) {
	var events []*process.StreamInputRequest
	for stream.Receive() {
		events = append(events, stream.Msg())
	}
	return events, stream.Err()
}
