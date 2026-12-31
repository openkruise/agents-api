package runtime

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/process"
)

// ptyCreateRequest is what the fake runtime saw of a Pty.Create request.
type ptyCreateRequest struct {
	msg    *process.StartRequest
	header http.Header
}

// recordPtyCreate answers a Start request after reporting it, then sends the
// given events. It runs on the server goroutine.
func recordPtyCreate(requests chan<- ptyCreateRequest, events ...*process.StartResponse) func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
	return func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		requests <- ptyCreateRequest{msg: req.Msg, header: req.Header().Clone()}
		for _, event := range events {
			if err := stream.Send(event); err != nil {
				return err
			}
		}
		return nil
	}
}

// expectPtyData receives the PTY output chunks from the channel in order.
func expectPtyData(t *testing.T, data <-chan []byte, want ...string) {
	t.Helper()
	for _, w := range want {
		select {
		case got := <-data:
			if string(got) != w {
				t.Errorf("OnData got %q, want %q", got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("OnData was not called, want %q", w)
		}
	}
}

// TestPtyCreateStartsInteractiveBash verifies what Pty.Create asks the runtime
// for: an interactive login bash with the given size and environment, tagged
// with the keepalive and the user's Authorization headers. PTY output goes to
// OnData only and is not accumulated as stdout.
func TestPtyCreateStartsInteractiveBash(t *testing.T) {
	requests := make(chan ptyCreateRequest, 1)
	fake := &fakeProcess{}
	fake.start = recordPtyCreate(requests,
		startEvent(7),
		ptyEvent([]byte("$ ")),
		stdoutEvent("out\n"),
		ptyEvent([]byte("exit\n")),
		endEvent(0),
	)
	commands := newFakeProcessServer(t, fake)
	pty := NewPty(commands)

	envs := map[string]string{"TERM": "dumb", "FOO": "bar"}
	data := make(chan []byte, 4)
	handle, err := pty.Create(context.Background(), PtyCreateOpts{
		Cols:   120,
		Rows:   40,
		OnData: func(chunk []byte) { data <- chunk },
		User:   "user",
		Envs:   envs,
		Cwd:    "/home/user",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	got := <-requests
	config := got.msg.GetProcess()
	if config.GetCmd() != "/bin/bash" || !reflect.DeepEqual(config.GetArgs(), []string{"-i", "-l"}) {
		t.Errorf("command = %q %v, want /bin/bash -i -l", config.GetCmd(), config.GetArgs())
	}
	if config.GetCwd() != "/home/user" {
		t.Errorf("cwd = %q, want /home/user", config.GetCwd())
	}
	wantEnv := map[string]string{"TERM": "dumb", "FOO": "bar", "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8"}
	if !reflect.DeepEqual(config.GetEnvs(), wantEnv) {
		t.Errorf("envs = %v, want %v", config.GetEnvs(), wantEnv)
	}
	// The caller's map is left alone: the defaults are merged into a copy.
	if len(envs) != 2 {
		t.Errorf("PtyCreateOpts.Envs = %v, want it unchanged", envs)
	}
	if size := got.msg.GetPty().GetSize(); size.GetCols() != 120 || size.GetRows() != 40 {
		t.Errorf("pty size = %vx%v, want 120x40", size.GetCols(), size.GetRows())
	}
	if got.header.Get(keepalivePingHeader) != keepalivePingHeaderValue {
		t.Errorf("%s header = %q, want %q", keepalivePingHeader, got.header.Get(keepalivePingHeader), keepalivePingHeaderValue)
	}
	if got.header.Get("Authorization") != userAuthHeader("user") {
		t.Errorf("Authorization header = %q, want the user's", got.header.Get("Authorization"))
	}
	if got.header.Get("e2b-sandbox-id") != "sbx-1" {
		t.Errorf("e2b-sandbox-id header = %q, want sbx-1: the user must not drop the sandbox headers", got.header.Get("e2b-sandbox-id"))
	}

	if handle.Pid() != 7 {
		t.Errorf("Pid() = %d, want 7", handle.Pid())
	}
	expectPtyData(t, data, "$ ", "exit\n")

	res, err := handle.Wait()
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if res.Stdout != "out\n" {
		t.Errorf("Wait() Stdout = %q, want out\\n only: PTY output is not stdout", res.Stdout)
	}
}

// TestPtyCreateDefaultsEnvironment verifies the environment of a PTY created
// without Envs: a 256-color terminal and a UTF-8 locale.
func TestPtyCreateDefaultsEnvironment(t *testing.T) {
	requests := make(chan ptyCreateRequest, 1)
	fake := &fakeProcess{}
	fake.start = recordPtyCreate(requests, startEvent(7), endEvent(0))
	pty := NewPty(newFakeProcessServer(t, fake))

	handle, err := pty.Create(context.Background(), PtyCreateOpts{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	wantEnv := map[string]string{"TERM": "xterm-256color", "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8"}
	if envs := (<-requests).msg.GetProcess().GetEnvs(); !reflect.DeepEqual(envs, wantEnv) {
		t.Errorf("envs = %v, want %v", envs, wantEnv)
	}
	if _, err := handle.Wait(); err != nil {
		t.Errorf("Wait() error = %v", err)
	}
}

// TestPtyCreateRejectsUserWithColon pins that a username Basic auth cannot
// carry is refused before any request is made.
func TestPtyCreateRejectsUserWithColon(t *testing.T) {
	pty := NewPty(NewCommands(nil, nil))

	_, err := pty.Create(context.Background(), PtyCreateOpts{Cols: 80, Rows: 24, User: "user:password"})
	if err == nil || !strings.Contains(err.Error(), "must not contain ':'") {
		t.Errorf("Create() with a user containing ':' error = %v, want it rejected", err)
	}
}

// TestPtyCreateTimeout verifies PtyCreateOpts.Timeout: it bounds the session's
// output stream, its expiry names the option and the process stays killable.
func TestPtyCreateTimeout(t *testing.T) {
	finish := make(chan struct{})
	fake := &fakeProcess{}
	fake.start = func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		if err := stream.Send(startEvent(7)); err != nil {
			return err
		}
		select {
		case <-finish:
		case <-ctx.Done():
		}
		return nil
	}
	fake.onSendSignal = func(req *process.SendSignalRequest) {}
	pty := NewPty(newFakeProcessServer(t, fake))
	unblock := finishOnce(finish)
	t.Cleanup(unblock)

	handle, err := pty.Create(context.Background(), PtyCreateOpts{
		Cols:    80,
		Rows:    24,
		Timeout: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, err = handle.Wait()
	if err == nil {
		t.Fatal("Wait() error = nil, want a timeout error")
	}
	if !strings.Contains(err.Error(), "PtyCreateOpts.Timeout") || !strings.Contains(err.Error(), "timed out after 100ms") {
		t.Errorf("Wait() error = %v, want a timeout error naming PtyCreateOpts.Timeout", err)
	}
	if handle.IsCompleted() {
		t.Error("IsCompleted() = true after a timeout, want false: the shell may still be running")
	}
	if !handle.Kill() {
		t.Error("Kill() = false after a timeout, want true")
	}
}

// TestPtyConnect verifies Pty.Connect addresses the PTY by PID, asks the
// runtime for keepalives and delivers the PTY's output to OnData.
func TestPtyConnect(t *testing.T) {
	requests := make(chan *connect.Request[process.ConnectRequest], 1)
	fake := &fakeProcess{}
	fake.connectEvents = func(ctx context.Context, req *connect.Request[process.ConnectRequest], stream *connect.ServerStream[process.ConnectResponse]) error {
		requests <- req
		for _, event := range []*process.ConnectResponse{
			connectResponse(connectStartEvent(7).GetEvent()),
			connectResponse(ptyEvent([]byte("$ ")).GetEvent()),
			connectResponse(endEvent(0).GetEvent()),
		} {
			if err := stream.Send(event); err != nil {
				return err
			}
		}
		return nil
	}
	pty := NewPty(newFakeProcessServer(t, fake))

	data := make(chan []byte, 4)
	handle, err := pty.Connect(context.Background(), 99, PtyConnectOpts{OnData: func(chunk []byte) { data <- chunk }})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}

	got := <-requests
	if got.Msg.GetProcess().GetPid() != 99 {
		t.Errorf("ConnectRequest pid = %d, want 99", got.Msg.GetProcess().GetPid())
	}
	if got.Header().Get(keepalivePingHeader) != keepalivePingHeaderValue {
		t.Errorf("%s header = %q, want %q", keepalivePingHeader, got.Header().Get(keepalivePingHeader), keepalivePingHeaderValue)
	}
	if got.Header().Get("Authorization") != "Basic cm9vdDo=" {
		t.Errorf("Authorization header = %q, want the configured one", got.Header().Get("Authorization"))
	}

	if handle.Pid() != 7 {
		t.Errorf("Pid() = %d, want the PID the start event reports: 7", handle.Pid())
	}
	expectPtyData(t, data, "$ ")
	if _, err := handle.Wait(); err != nil {
		t.Errorf("Wait() error = %v", err)
	}
}

// TestPtySendInputResizeKill verifies the per-PID requests: input goes through
// the PTY input channel, Resize is an Update with the new size, and Kill sends
// SIGKILL.
func TestPtySendInputResizeKill(t *testing.T) {
	inputs := make(chan *process.SendInputRequest, 1)
	updates := make(chan *process.UpdateRequest, 1)
	signals := make(chan *process.SendSignalRequest, 1)
	fake := &fakeProcess{}
	fake.onSendInput = func(req *process.SendInputRequest) { inputs <- req }
	fake.onUpdate = func(req *process.UpdateRequest) { updates <- req }
	fake.onSendSignal = func(req *process.SendSignalRequest) { signals <- req }
	pty := NewPty(newFakeProcessServer(t, fake))
	ctx := context.Background()

	if err := pty.SendInput(ctx, 7, []byte("ls\n")); err != nil {
		t.Fatalf("SendInput() error = %v", err)
	}
	if input := <-inputs; input.GetProcess().GetPid() != 7 || string(input.GetInput().GetPty()) != "ls\n" || input.GetInput().GetStdin() != nil {
		t.Errorf("SendInputRequest = %v, want the pty channel of process 7 carrying ls\\n", input)
	}

	if err := pty.Resize(ctx, 7, 132, 43); err != nil {
		t.Fatalf("Resize() error = %v", err)
	}
	if update := <-updates; update.GetProcess().GetPid() != 7 || update.GetPty().GetSize().GetCols() != 132 || update.GetPty().GetSize().GetRows() != 43 {
		t.Errorf("UpdateRequest = %v, want the size of process 7 set to 132x43", update)
	}

	if ok, err := pty.Kill(ctx, 7); err != nil || !ok {
		t.Fatalf("Kill() = (%v, %v), want (true, nil)", ok, err)
	}
	if signal := <-signals; signal.GetProcess().GetPid() != 7 || signal.GetSignal() != process.Signal_SIGNAL_SIGKILL {
		t.Errorf("SendSignalRequest = %v, want SIGKILL for process 7", signal)
	}
}

// TestPtyStreamInputSendsPtyInput verifies an input stream opened through Pty
// carries its input on the PTY channel, not stdin.
func TestPtyStreamInputSendsPtyInput(t *testing.T) {
	results := make(chan streamInputResult, 1)
	fake := &fakeProcess{}
	fake.streamInput = recordStreamInput(results)
	pty := NewPty(newFakeProcessServer(t, fake))

	input := pty.StreamInput(context.Background(), 7)
	if err := input.Send([]byte("ls\n")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if err := input.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if got := strings.Join(describeStreamInput((<-results).events), " "); got != `start:7 pty:"ls\n"` {
		t.Errorf("StreamInput events = %s, want %s", got, `start:7 pty:"ls\n"`)
	}
}

// TestStreamTimeout pins how stream timeouts resolve: unset is the official
// SDK's 60s default and a negative value disables the limit.
func TestStreamTimeout(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		want    time.Duration
	}{
		{name: "unset uses the default", timeout: 0, want: defaultStreamTimeout},
		{name: "negative disables the limit", timeout: -1, want: 0},
		{name: "set is used as is", timeout: 5 * time.Second, want: 5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := streamTimeout(tt.timeout); got != tt.want {
				t.Errorf("streamTimeout(%v) = %v, want %v", tt.timeout, got, tt.want)
			}
		})
	}
}
