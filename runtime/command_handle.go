package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/process"
)

// CommandResult represents the result of a command execution.
type CommandResult struct {
	Stdout   string
	Stderr   string
	ExitCode int32
	Error    string
}

// CommandExitError is returned when a command exits with a non-zero exit code.
type CommandExitError struct {
	Stdout       string
	Stderr       string
	ExitCode     int32
	ErrorMessage string
}

func (e *CommandExitError) Error() string {
	msg := fmt.Sprintf("command exited with code %d", e.ExitCode)
	if e.ErrorMessage != "" {
		msg += fmt.Sprintf(": %s", e.ErrorMessage)
	}
	if e.Stderr != "" {
		msg += fmt.Sprintf("\nstderr: %s", e.Stderr)
	}
	return msg
}

// errCommandDisconnected is what Wait reports after Disconnect: the stream
// was dropped on purpose and the process was left running.
var errCommandDisconnected = errors.New("command stream disconnected; the process may still be running in the sandbox")

// overallTimeout is the per-call limit on a whole output stream — from the
// moment the request is issued until the end event arrives (RunOpts.Timeout,
// ConnectOpts.Timeout or PtyCreateOpts.Timeout). Unlike a context deadline
// derived from the caller's context, it records that it was this limit — not
// the caller's own deadline — that cut the stream, so the error can name the
// user-facing option (source).
type overallTimeout struct {
	source string
	limit  time.Duration
	fired  atomic.Bool
}

// arm derives the context a stream runs on and a function releasing it. With
// a positive limit a timer cuts the context when the limit expires; without
// one (nil receiver or non-positive limit) the stream is only bounded by the
// caller's context.
func (o *overallTimeout) arm(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	if o == nil || o.limit <= 0 {
		return ctx, cancel
	}
	timer := time.AfterFunc(o.limit, func() {
		o.fired.Store(true)
		cancel()
	})
	return ctx, func() {
		timer.Stop()
		cancel()
	}
}

// err returns the timeout error once this limit cut its stream, nil
// otherwise. It never reports a caller's own context deadline.
func (o *overallTimeout) err() error {
	if o == nil || !o.fired.Load() {
		return nil
	}
	return fmt.Errorf("timed out after %s (%s; the process may still be running in the sandbox)", o.limit, o.source)
}

// commandCallbacks are the output callbacks of a CommandHandle. They are
// fixed when the handle is created and invoked from its read goroutine.
type commandCallbacks struct {
	stdout func(string)
	stderr func(string)
	pty    func([]byte)
}

// CommandHandle provides a handle to interact with a running command.
// It abstracts over both Start and Connect server-streaming responses.
//
// The handle reads the command's output stream on a background goroutine from
// the moment it is created: stdout, stderr and PTY chunks are accumulated and
// dispatched to the callbacks as they arrive, without Wait having to be
// called. Wait only waits for the stream to finish and returns the result.
type CommandHandle struct {
	pid        uint32
	handleKill func() bool
	callbacks  commandCallbacks

	startStream   *connect.ServerStreamForClient[process.StartResponse]
	connectStream *connect.ServerStreamForClient[process.ConnectResponse]
	// overall is the per-call limit on the whole stream, nil-able.
	overall *overallTimeout
	// callerCtx is the context Start / ConnectToProcess / the PTY calls were
	// made with, nil for handles built by the exported constructors. It lets
	// finish tell the caller's own deadline or cancellation from a stream that
	// ended without an end event, whichever reached the stream first.
	callerCtx context.Context
	// cancelStream releases the child context the output stream (Start or
	// Connect) runs on. It is invoked when the read goroutine leaves the
	// stream and by Disconnect. Nil for handles constructed directly
	// without one.
	cancelStream func()
	// disconnected is set by Disconnect so the read goroutine stops
	// dispatching the callbacks.
	disconnected atomic.Bool
	// done is closed when the read goroutine has left the stream.
	done chan struct{}

	mu     sync.Mutex
	stdout strings.Builder
	stderr strings.Builder
	// result carries the end event's exit code and error; nil until the
	// end event arrives. Wait fills in the accumulated output.
	result *CommandResult
	// err is why the stream ended without a usable result: the overall
	// timeout, a disconnect, a stream failure or a missing end event.
	err error
}

// newCommandHandle binds an output stream to a handle without reading it;
// start must be called once the stream fields are set.
func newCommandHandle(
	pid uint32,
	handleKill func() bool,
	cancelStream func(),
	overall *overallTimeout,
	callerCtx context.Context,
	callbacks commandCallbacks,
) *CommandHandle {
	return &CommandHandle{
		pid:          pid,
		handleKill:   handleKill,
		callbacks:    callbacks,
		overall:      overall,
		callerCtx:    callerCtx,
		cancelStream: cancelStream,
		done:         make(chan struct{}),
	}
}

// start launches the read goroutine. The stream fields must be set first.
func (h *CommandHandle) start() {
	go h.readLoop()
}

// newStartCommandHandle creates a handle reading a Start stream.
func newStartCommandHandle(
	pid uint32,
	stream *connect.ServerStreamForClient[process.StartResponse],
	handleKill func() bool,
	cancelStream func(),
	overall *overallTimeout,
	callerCtx context.Context,
	callbacks commandCallbacks,
) *CommandHandle {
	h := newCommandHandle(pid, handleKill, cancelStream, overall, callerCtx, callbacks)
	h.startStream = stream
	h.start()
	return h
}

// newConnectCommandHandle creates a handle reading a Connect stream.
func newConnectCommandHandle(
	pid uint32,
	stream *connect.ServerStreamForClient[process.ConnectResponse],
	handleKill func() bool,
	cancelStream func(),
	overall *overallTimeout,
	callerCtx context.Context,
	callbacks commandCallbacks,
) *CommandHandle {
	h := newCommandHandle(pid, handleKill, cancelStream, overall, callerCtx, callbacks)
	h.connectStream = stream
	h.start()
	return h
}

// NewCommandHandle creates a CommandHandle from a Start stream and starts
// reading it. cancelStream releases the child context behind the stream; it
// is invoked when the handle is finished with (stream end or Disconnect) and
// must interrupt the stream for Disconnect to stop an idle one.
func NewCommandHandle(
	pid uint32,
	stream *connect.ServerStreamForClient[process.StartResponse],
	handleKill func() bool,
	cancelStream func(),
) *CommandHandle {
	return newStartCommandHandle(pid, stream, handleKill, cancelStream, nil, nil, commandCallbacks{})
}

// NewCommandHandleFromConnect creates a CommandHandle from a Connect stream
// and starts reading it. cancelStream releases the child context behind the
// stream; it is invoked when the handle is finished with (stream end or
// Disconnect) and must interrupt the stream for Disconnect to stop an idle one.
func NewCommandHandleFromConnect(
	pid uint32,
	stream *connect.ServerStreamForClient[process.ConnectResponse],
	handleKill func() bool,
	cancelStream func(),
) *CommandHandle {
	return newConnectCommandHandle(pid, stream, handleKill, cancelStream, nil, nil, commandCallbacks{})
}

// Pid returns the process ID of the command.
func (h *CommandHandle) Pid() uint32 {
	return h.pid
}

// Wait waits for the command to finish and returns the result. It may be
// called more than once and returns the same result or error each time; the
// output callbacks keep firing independently of it. Once the end event has
// been received the command is finished: Wait returns its result even when the
// stream was cut between the end event and its close (a late Disconnect or
// Timeout does not undo a completed command).
// If the command exits with a non-zero exit code, a CommandExitError is returned.
func (h *CommandHandle) Wait() (*CommandResult, error) {
	<-h.done
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.err != nil {
		return nil, h.err
	}

	result := *h.result
	result.Stdout = h.stdout.String()
	result.Stderr = h.stderr.String()

	if result.ExitCode != 0 {
		return &result, &CommandExitError{
			Stdout:       result.Stdout,
			Stderr:       result.Stderr,
			ExitCode:     result.ExitCode,
			ErrorMessage: result.Error,
		}
	}

	return &result, nil
}

// IsCompleted reports whether the command has finished, i.e. its end event
// has been received and the stream has closed since. Between the end event
// and the stream's close it still reports false, while Wait, once the
// stream closes, returns the result. It stays false when the stream was cut
// without an end event
// (Disconnect, timeout or failure) — the process may still be running in the
// sandbox, so Kill remains usable — and it does not wait: call Wait to block
// until the command finishes.
func (h *CommandHandle) IsCompleted() bool {
	select {
	case <-h.done:
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.result != nil
	default:
		return false
	}
}

// readLoop drains the output stream until it ends. It is the only reader of
// the stream: closing the stream here keeps Close from racing Receive.
func (h *CommandHandle) readLoop() {
	defer close(h.done)
	defer h.cancel()
	if h.startStream == nil && h.connectStream == nil {
		h.finish(errors.New("no stream available"))
		return
	}

	next := h.nextConnectEvent
	if h.startStream != nil {
		next = h.nextStartEvent
	}
	for {
		event, ok := next()
		if !ok {
			break
		}
		h.processEvent(event)
	}

	h.finish(h.streamError())
}

// nextStartEvent advances the Start stream and returns its next event.
func (h *CommandHandle) nextStartEvent() (*process.ProcessEvent, bool) {
	if !h.startStream.Receive() {
		return nil, false
	}
	return h.startStream.Msg().GetEvent(), true
}

// nextConnectEvent advances the Connect stream and returns its next event.
func (h *CommandHandle) nextConnectEvent() (*process.ProcessEvent, bool) {
	if !h.connectStream.Receive() {
		return nil, false
	}
	return h.connectStream.Msg().GetEvent(), true
}

// streamError closes the finished stream and returns the stream failure, if
// any. It must only run on the read goroutine, after Receive returned false.
func (h *CommandHandle) streamError() error {
	if h.startStream != nil {
		defer h.startStream.Close()
		return h.startStream.Err()
	}
	defer h.connectStream.Close()
	return h.connectStream.Err()
}

// finish records how the stream ended. It runs on the read goroutine; nothing
// writes the state after it returns. The command is finished as soon as its end
// event arrived, whatever happened to the stream afterwards. Otherwise Wait
// reports a failure: a disconnect first — tearing the stream down is what
// Disconnect asks for —, then the overall timeout when it was what cut the
// stream (whatever the stream reports), then the caller's own context ending
// (reported alike whether it reached the stream as an error or only closed
// it, and whatever the stream reports meanwhile), then the stream error
// itself. A stream closed without an end event and without any of these is
// reported as such.
func (h *CommandHandle) finish(streamErr error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	callerErr := h.callerEnded()
	switch {
	case h.result != nil:
		// The command finished.
	case h.disconnected.Load():
		h.err = errCommandDisconnected
	case h.overall.err() != nil:
		h.err = h.overall.err()
	case callerErr != nil:
		h.err = fmt.Errorf("stream error: %w", callerErr)
	case streamErr != nil:
		h.err = fmt.Errorf("stream error: %w", streamErr)
	default:
		h.err = errors.New("command ended without an end event")
	}
}

// callerEnded reports whether the caller's own context is over.
func (h *CommandHandle) callerEnded() error {
	return callerEnded(h.callerCtx)
}

// callerEnded returns the error of ctx when it is over, nil otherwise.
// Err() alone is not enough: envd learns the caller's deadline
// through the Connect-Timeout-Ms header and may close the stream cleanly
// before the context's own timer goroutine has set Err(), so a deadline that
// passed on the wall clock counts as expired too.
func callerEnded(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

// processEvent accumulates one event's output and records its end event.
// It runs on the read goroutine.
func (h *CommandHandle) processEvent(event *process.ProcessEvent) {
	if event == nil {
		return
	}

	if data := event.GetData(); data != nil {
		h.deliver(&h.stdout, data.GetStdout(), h.callbacks.stdout)
		h.deliver(&h.stderr, data.GetStderr(), h.callbacks.stderr)
		// PTY output is not command output: it is not accumulated and only
		// goes to the PTY callback.
		h.deliverPty(data.GetPty())
	}

	if end := event.GetEnd(); end != nil {
		h.mu.Lock()
		h.result = &CommandResult{
			ExitCode: end.GetExitCode(),
			Error:    end.GetError(),
		}
		h.mu.Unlock()
	}
}

// deliver accumulates a stdout/stderr chunk (builder nil for PTY output) and
// invokes the callback for it.
func (h *CommandHandle) deliver(builder *strings.Builder, out []byte, onOutput func(string)) {
	if len(out) == 0 {
		return
	}

	if builder != nil {
		h.mu.Lock()
		builder.Write(out)
		h.mu.Unlock()
	}
	if onOutput == nil || h.disconnected.Load() {
		return
	}
	onOutput(string(out))
}

// deliverPty invokes the PTY callback for one PTY chunk.
func (h *CommandHandle) deliverPty(out []byte) {
	if len(out) == 0 || h.callbacks.pty == nil || h.disconnected.Load() {
		return
	}
	// The callback receives its own copy so later stream reads cannot
	// alias what it keeps.
	chunk := make([]byte, len(out))
	copy(chunk, out)
	h.callbacks.pty(chunk)
}

// Disconnect disconnects from the command without killing it.
// You can reconnect using Commands.ConnectToProcess.
//
// The command keeps running in the sandbox and a blocked Wait fails with an
// error — unless the end event was already received, in which case Wait
// returns the result (see Wait). Output that arrives after Disconnect is not
// dispatched to the callbacks (a callback that has already started may still
// run to completion); a chunk already in flight may still be accumulated.
// The stream itself is released by the read goroutine.
func (h *CommandHandle) Disconnect() {
	h.disconnected.Store(true)
	h.cancel()
}

// cancel releases the child context behind the stream. It is idempotent and
// safe to call on handles without one.
func (h *CommandHandle) cancel() {
	if h.cancelStream != nil {
		h.cancelStream()
	}
}

// Kill kills the command using SIGKILL. It calls the kill function the handle
// was created with; a handle built by NewCommandHandle or
// NewCommandHandleFromConnect with a nil kill function panics here.
func (h *CommandHandle) Kill() bool {
	return h.handleKill()
}
