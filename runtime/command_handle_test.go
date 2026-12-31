package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/process"
)

// expectOutput receives one callback chunk from the channel, failing the test
// if none arrives in time.
func expectOutput(t *testing.T, out <-chan string, want string) {
	t.Helper()
	select {
	case got := <-out:
		if got != want {
			t.Errorf("callback got %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no callback arrived, want %q", want)
	}
}

// TestStartDispatchesOutputWithoutWait pins the background dispatch: the
// stdout/stderr callbacks fire as output arrives, before and without Wait.
func TestStartDispatchesOutputWithoutWait(t *testing.T) {
	finish := make(chan struct{})
	fake := &fakeProcess{}
	fake.start = func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		for _, event := range []*process.StartResponse{startEvent(42), stdoutEvent("out\n"), stderrEvent("err\n")} {
			if err := stream.Send(event); err != nil {
				return err
			}
		}
		<-finish
		return stream.Send(endEvent(0))
	}
	commands := newFakeProcessServer(t, fake)
	// Unblocking the server must run before server.Close (registered inside
	// newFakeProcessServer): t.Cleanup is LIFO, so register it afterwards.
	unblock := finishOnce(finish)
	t.Cleanup(unblock)

	out := make(chan string, 4)
	handle, err := commands.Start(context.Background(), "quiet-cmd", RunOpts{
		OnStdout: func(text string) { out <- "stdout:" + text },
		OnStderr: func(text string) { out <- "stderr:" + text },
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	// No Wait in sight: the callbacks must fire on their own.
	expectOutput(t, out, "stdout:out\n")
	expectOutput(t, out, "stderr:err\n")
	if handle.IsCompleted() {
		t.Fatal("IsCompleted() = true before the end event arrived")
	}

	unblock()
	res, err := handle.Wait()
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if res.Stdout != "out\n" || res.Stderr != "err\n" || res.ExitCode != 0 {
		t.Errorf("Wait() = %+v, want stdout out\\n, stderr err\\n, exit code 0", res)
	}
	if !handle.IsCompleted() {
		t.Error("IsCompleted() = false after Wait returned the result")
	}
}

// TestWaitIsRepeatable pins that Wait may be called again once the command
// finished: it returns the same result, or replays the same error.
func TestWaitIsRepeatable(t *testing.T) {
	fake := &fakeProcess{}
	fake.start = func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		for _, event := range []*process.StartResponse{startEvent(42), stdoutEvent("out\n"), endEvent(3)} {
			if err := stream.Send(event); err != nil {
				return err
			}
		}
		return nil
	}
	commands := newFakeProcessServer(t, fake)

	handle, err := commands.Start(context.Background(), "false")
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	for i := 0; i < 2; i++ {
		res, err := handle.Wait()
		var exitErr *CommandExitError
		if err == nil || !errors.As(err, &exitErr) || exitErr.ExitCode != 3 {
			t.Fatalf("Wait() #%d = (%+v, %v), want a CommandExitError with exit code 3", i, res, err)
		}
		if res == nil || res.Stdout != "out\n" || res.ExitCode != 3 {
			t.Errorf("Wait() #%d result = %+v, want stdout out\\n and exit code 3 alongside the error", i, res)
		}
	}
}

// TestDisconnectFailsWait pins Disconnect: the process is not killed, the
// stream is released and Wait reports the disconnect instead of a result.
func TestDisconnectFailsWait(t *testing.T) {
	fake := &fakeProcess{}
	fake.start = func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		if err := stream.Send(startEvent(42)); err != nil {
			return err
		}
		// A running command: keep the stream open until the client goes
		// away.
		<-ctx.Done()
		return nil
	}
	killed := make(chan uint32, 1)
	fake.onSendSignal = func(req *process.SendSignalRequest) {
		killed <- req.GetProcess().GetPid()
	}
	commands := newFakeProcessServer(t, fake)

	out := make(chan string, 1)
	handle, err := commands.Start(context.Background(), "sleep 100", RunOpts{
		OnStdout: func(text string) { out <- text },
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	handle.Disconnect()

	_, err = handle.Wait()
	if err == nil {
		t.Fatal("Wait() should fail after Disconnect")
	}
	if !strings.Contains(err.Error(), "command stream disconnected") {
		t.Errorf("Wait() error = %v, want a disconnect error", err)
	}
	if handle.IsCompleted() {
		t.Error("IsCompleted() = true after a disconnect, want false: the process may still be running")
	}
	select {
	case pid := <-killed:
		t.Errorf("Disconnect() sent a signal to process %d, want the process left running", pid)
	default:
	}
	// The kill stays usable after the disconnect.
	if !handle.Kill() {
		t.Error("Kill() = false after Disconnect, want true")
	}
}

// TestStartCallerDeadlineAfterStartNotAttributedToTimeout pins that a
// caller's context deadline expiring while the command runs is reported as
// the caller's error, not as RunOpts.Timeout, which did not fire.
func TestStartCallerDeadlineAfterStartNotAttributedToTimeout(t *testing.T) {
	fake := &fakeProcess{}
	fake.start = func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		if err := stream.Send(startEvent(42)); err != nil {
			return err
		}
		<-ctx.Done()
		return nil
	}
	commands := newFakeProcessServer(t, fake)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	handle, err := commands.Start(ctx, "sleep 100", RunOpts{Timeout: 30 * time.Second})
	if err != nil {
		t.Fatalf("Start() error = %v, want the start event to arrive first", err)
	}

	_, err = handle.Wait()
	if err == nil {
		t.Fatal("Wait() should fail when the caller's deadline expires")
	}
	if strings.Contains(err.Error(), "RunOpts.Timeout") {
		t.Errorf("Wait() error = %v, want the caller's deadline error, not a RunOpts.Timeout message", err)
	}
	if !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Errorf("Wait() error = %v, want the caller's context deadline error", err)
	}
}

// waitForResult polls the handle until its end event has been processed, so a
// test can act in the window between the end event and the stream's close.
func waitForResult(t *testing.T, h *CommandHandle) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		ok := h.result != nil
		h.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the end event was not processed in time")
}

// TestDisconnectAfterEndEventKeepsResult pins that a command is finished once
// its end event arrived: a Disconnect landing while the stream is still open
// afterwards does not turn the received result into a disconnect error.
func TestDisconnectAfterEndEventKeepsResult(t *testing.T) {
	fake := &fakeProcess{}
	fake.start = func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		for _, event := range []*process.StartResponse{startEvent(42), stdoutEvent("out\n"), endEvent(0)} {
			if err := stream.Send(event); err != nil {
				return err
			}
		}
		// Keep the stream open after the end event until the client goes away.
		<-ctx.Done()
		return nil
	}
	commands := newFakeProcessServer(t, fake)

	handle, err := commands.Start(context.Background(), "true")
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	waitForResult(t, handle)
	handle.Disconnect()

	res, err := handle.Wait()
	if err != nil {
		t.Fatalf("Wait() after a Disconnect past the end event = %v, want the result", err)
	}
	if res.Stdout != "out\n" || res.ExitCode != 0 {
		t.Errorf("Wait() = %+v, want stdout out\\n and exit code 0", res)
	}
	if !handle.IsCompleted() {
		t.Error("IsCompleted() = false after Wait returned the result")
	}
	if res2, err := handle.Wait(); err != nil || *res2 != *res {
		t.Errorf("second Wait() = (%+v, %v), want the same result again", res2, err)
	}
}

// TestCallerCancellationAfterStartReportedOnStreamError pins the attribution
// when the caller cancels and the stream then ends without an end event:
// Wait still names the caller's context, not a missing end event. Cancelling
// tears down the request, so the client sees its own cancellation as a
// stream error rather than the server's clean return; the clean-close order
// without a stream error is pinned by TestFinishAttribution.
func TestCallerCancellationAfterStartReportedOnStreamError(t *testing.T) {
	fake := &fakeProcess{}
	fake.start = func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		if err := stream.Send(startEvent(42)); err != nil {
			return err
		}
		<-ctx.Done()
		return nil
	}
	commands := newFakeProcessServer(t, fake)

	ctx, cancel := context.WithCancel(context.Background())
	handle, err := commands.Start(ctx, "sleep 100")
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	cancel()

	_, err = handle.Wait()
	if err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Errorf("Wait() error = %v, want the caller's context canceled error", err)
	}
	if strings.Contains(err.Error(), "without an end event") {
		t.Errorf("Wait() error = %v, want the caller's cancellation attributed, not a missing end event", err)
	}
}

// TestNewCommandHandleFromConnectDisconnect pins that the exported Connect
// constructor wires cancelStream, so Disconnect releases a blocked Wait.
func TestNewCommandHandleFromConnectDisconnect(t *testing.T) {
	fake := &fakeProcess{}
	fake.connectEvents = func(ctx context.Context, req *connect.Request[process.ConnectRequest], stream *connect.ServerStream[process.ConnectResponse]) error {
		if err := stream.Send(connectResponse(connectStartEvent(7).GetEvent())); err != nil {
			return err
		}
		<-ctx.Done()
		return nil
	}
	commands := newFakeProcessServer(t, fake)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := connect.NewRequest(&process.ConnectRequest{Process: pidSelector(7)})
	commands.setHeaders(req)
	stream, err := commands.resolvedStreamRPC().Connect(ctx, req)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if !stream.Receive() {
		t.Fatalf("Connect() stream closed before the start event: %v", stream.Err())
	}
	handle := NewCommandHandleFromConnect(7, stream, func() bool { return true }, cancel)

	handle.Disconnect()
	waited := make(chan error, 1)
	go func() {
		_, err := handle.Wait()
		waited <- err
	}()
	select {
	case err := <-waited:
		if err == nil || !strings.Contains(err.Error(), "command stream disconnected") {
			t.Errorf("Wait() error = %v, want the disconnect error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Wait() still blocked after Disconnect: cancelStream was not wired")
	}
}

// TestConnectToProcessDispatchesOutputWithoutWait pins ConnectOpts.OnStdout /
// OnStderr: a reconnected handle dispatches the process's output like a
// started one.
func TestConnectToProcessDispatchesOutputWithoutWait(t *testing.T) {
	finish := make(chan struct{})
	fake := &fakeProcess{}
	fake.connectEvents = func(ctx context.Context, req *connect.Request[process.ConnectRequest], stream *connect.ServerStream[process.ConnectResponse]) error {
		for _, event := range []*process.ConnectResponse{
			connectResponse(connectStartEvent(7).GetEvent()),
			connectResponse(stdoutEvent("out\n").GetEvent()),
		} {
			if err := stream.Send(event); err != nil {
				return err
			}
		}
		<-finish
		return stream.Send(connectResponse(endEvent(0).GetEvent()))
	}
	commands := newFakeProcessServer(t, fake)
	unblock := finishOnce(finish)
	t.Cleanup(unblock)

	out := make(chan string, 2)
	handle, err := commands.ConnectToProcess(context.Background(), 7, ConnectOpts{
		OnStdout: func(text string) { out <- text },
	})
	if err != nil {
		t.Fatalf("ConnectToProcess() error = %v", err)
	}

	expectOutput(t, out, "out\n")
	unblock()

	res, err := handle.Wait()
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if res.Stdout != "out\n" {
		t.Errorf("Wait() Stdout = %q, want out\\n", res.Stdout)
	}
}

// TestStartSendsTag verifies RunOpts.Tag reaches the StartRequest, and that an
// unset tag leaves it unset.
func TestStartSendsTag(t *testing.T) {
	tags := make(chan *string, 2)
	fake := &fakeProcess{}
	fake.start = func(ctx context.Context, req *connect.Request[process.StartRequest], stream *connect.ServerStream[process.StartResponse]) error {
		tags <- req.Msg.Tag
		for _, event := range []*process.StartResponse{startEvent(42), endEvent(0)} {
			if err := stream.Send(event); err != nil {
				return err
			}
		}
		return nil
	}
	commands := newFakeProcessServer(t, fake)

	if _, err := commands.Run(context.Background(), "true", RunOpts{Tag: "worker"}); err != nil {
		t.Fatalf("Run() with a tag error = %v", err)
	}
	if tag := <-tags; tag == nil || *tag != "worker" {
		t.Errorf("StartRequest.Tag = %v, want worker", tag)
	}

	if _, err := commands.Run(context.Background(), "true"); err != nil {
		t.Fatalf("Run() without a tag error = %v", err)
	}
	if tag := <-tags; tag != nil {
		t.Errorf("StartRequest.Tag = %q, want it unset", *tag)
	}
}

// TestSendSignal verifies SendSignal delivers the signal by PID and reports
// a missing process as false rather than an error.
func TestSendSignal(t *testing.T) {
	const wantPid = uint32(7)
	signals := make(chan process.Signal, 2)
	fake := &fakeProcess{}
	fake.onSendSignal = func(req *process.SendSignalRequest) {
		if req.GetProcess().GetPid() != wantPid {
			signals <- process.Signal_SIGNAL_UNSPECIFIED
			return
		}
		signals <- req.GetSignal()
	}
	commands := newFakeProcessServer(t, fake)

	ok, err := commands.SendSignal(context.Background(), wantPid, process.Signal_SIGNAL_SIGTERM)
	if err != nil || !ok {
		t.Fatalf("SendSignal() = (%v, %v), want (true, nil)", ok, err)
	}
	if signal := <-signals; signal != process.Signal_SIGNAL_SIGTERM {
		t.Errorf("SendSignalRequest.Signal = %v, want SIGTERM", signal)
	}

	ok, err = commands.Kill(context.Background(), wantPid)
	if err != nil || !ok {
		t.Fatalf("Kill() = (%v, %v), want (true, nil)", ok, err)
	}
	if signal := <-signals; signal != process.Signal_SIGNAL_SIGKILL {
		t.Errorf("Kill() sent %v, want SIGKILL", signal)
	}
}

// deadlinePassedContext is a context whose deadline is over on the wall clock
// while Err() still reports nothing: the state a caller's context is in when
// envd, told the deadline through Connect-Timeout-Ms, has already closed the
// stream but the context's own timer goroutine has not run yet.
type deadlinePassedContext struct {
	context.Context
}

func (deadlinePassedContext) Err() error { return nil }

func (deadlinePassedContext) Deadline() (time.Time, bool) {
	return time.Now().Add(-time.Second), true
}

// TestFinishAttribution pins the order in which finish() names the cause of a
// stream that ended without an end event, straight on the handle: the
// overall timeout when it cut the stream, then the caller's context — even
// when the stream reports an error of its own meanwhile, and even when only
// the wall-clock deadline says it is over —, then the stream error, and only
// then a missing end event.
func TestFinishAttribution(t *testing.T) {
	streamErr := errors.New("connection reset")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	fired := func() *overallTimeout {
		overall := &overallTimeout{source: "RunOpts.Timeout", limit: time.Second}
		overall.fired.Store(true)
		return overall
	}

	cases := []struct {
		name      string
		callerCtx context.Context
		overall   *overallTimeout
		streamErr error
		want      string // a substring of the error; "" for the bare stream error
		wantIs    error  // an error the reported one must wrap, if any
		notIs     error  // an error the reported one must not wrap, if any
	}{
		{name: "no caller context, clean close", want: "without an end event"},
		{name: "no caller context, stream error", streamErr: streamErr, wantIs: streamErr},
		{name: "cancelled caller, clean close", callerCtx: cancelled, wantIs: context.Canceled},
		{name: "cancelled caller wins over the stream error", callerCtx: cancelled, streamErr: streamErr, wantIs: context.Canceled, notIs: streamErr},
		{name: "wall-clock deadline, clean close", callerCtx: deadlinePassedContext{context.Background()}, wantIs: context.DeadlineExceeded},
		{name: "wall-clock deadline wins over the stream error", callerCtx: deadlinePassedContext{context.Background()}, streamErr: streamErr, wantIs: context.DeadlineExceeded, notIs: streamErr},
		{name: "overall timeout wins over a clean close", overall: fired(), want: "RunOpts.Timeout"},
		{name: "overall timeout wins over the caller and the stream", callerCtx: cancelled, overall: fired(), streamErr: streamErr, want: "RunOpts.Timeout", notIs: context.Canceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &CommandHandle{callerCtx: tc.callerCtx, overall: tc.overall}
			h.finish(tc.streamErr)
			if h.err == nil {
				t.Fatal("finish() recorded no error")
			}
			if tc.want != "" && !strings.Contains(h.err.Error(), tc.want) {
				t.Errorf("error = %q, want it to mention %q", h.err, tc.want)
			}
			if tc.wantIs != nil && !errors.Is(h.err, tc.wantIs) {
				t.Errorf("error = %q, want it to wrap %v", h.err, tc.wantIs)
			}
			if tc.notIs != nil && errors.Is(h.err, tc.notIs) {
				t.Errorf("error = %q, want it not to wrap %v", h.err, tc.notIs)
			}
		})
	}
}
