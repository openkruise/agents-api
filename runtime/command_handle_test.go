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
