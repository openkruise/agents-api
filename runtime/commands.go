package runtime

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/process"
	"github.com/openkruise/agents-api/runtime/envd/process/processconnect"
)

// ProcessInfo represents information about a running process.
type ProcessInfo struct {
	Pid  uint32
	Tag  string
	Cmd  string
	Args []string
	Envs map[string]string
	Cwd  string
}

// Commands provides command execution functionality in the sandbox via the
// envd process service: a unary client for request/response RPCs (List, Kill,
// SendSignal, SendStdin, CloseStdin) and a streaming client for the streaming
// process RPCs (Start, ConnectToProcess, StreamInput).
type Commands struct {
	// Rpc is the unary client used for request/response process RPCs
	// (List, Kill, SendStdin). Its HTTP client carries the client-level
	// request timeout.
	Rpc processconnect.ProcessClient
	// StreamRPC is the client used for server-streaming process RPCs
	// (Start, ConnectToProcess). It is built on the streaming HTTP client
	// with no overall timeout, so a long-running command's output stream is
	// not cut off; the wait for the stream to open is bounded separately by
	// the request-timeout watchdog (see RunOpts.RequestTimeout).
	StreamRPC processconnect.ProcessClient

	headers map[string]string
	// requestTimeout is the client-level time limit for opening a command
	// stream (the wait for the start event). RunOpts.RequestTimeout overrides
	// it per call; it falls back to defaultRequestTimeout when unset.
	requestTimeout time.Duration
}

// NewCommands creates a new Commands instance.
func NewCommands(rpc processconnect.ProcessClient, headers map[string]string) *Commands {
	return &Commands{
		Rpc:            rpc,
		StreamRPC:      rpc,
		headers:        headers,
		requestTimeout: defaultRequestTimeout,
	}
}

// NewCommandsWithStreaming creates a Commands instance that uses separate
// clients for unary and streaming process RPCs. requestTimeout is the
// client-level time limit for opening a command stream (the wait for the
// start event); values <= 0 fall back to defaultRequestTimeout.
func NewCommandsWithStreaming(rpc, streamRPC processconnect.ProcessClient, headers map[string]string, requestTimeout time.Duration) *Commands {
	if requestTimeout <= 0 {
		requestTimeout = defaultRequestTimeout
	}
	return &Commands{
		Rpc:            rpc,
		StreamRPC:      streamRPC,
		headers:        headers,
		requestTimeout: requestTimeout,
	}
}

// pidSelector selects a process by PID, the selector used by every per-pid
// process RPC of this SDK.
func pidSelector(pid uint32) *process.ProcessSelector {
	return &process.ProcessSelector{
		Selector: &process.ProcessSelector_Pid{Pid: pid},
	}
}

// List lists all running commands and PTY sessions.
func (c *Commands) List(ctx context.Context) ([]ProcessInfo, error) {
	req := connect.NewRequest(&process.ListRequest{})
	c.setHeaders(req)

	resp, err := c.Rpc.List(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to list processes: %w", err)
	}

	processes := make([]ProcessInfo, len(resp.Msg.Processes))
	for i, p := range resp.Msg.Processes {
		info := ProcessInfo{
			Pid: p.Pid,
		}
		if p.Tag != nil {
			info.Tag = *p.Tag
		}
		if p.Config != nil {
			info.Cmd = p.Config.Cmd
			info.Args = p.Config.Args
			info.Envs = p.Config.Envs
			if p.Config.Cwd != nil {
				info.Cwd = *p.Config.Cwd
			}
		}
		processes[i] = info
	}

	return processes, nil
}

// Kill kills a running command by PID using SIGKILL.
// It returns false when no process with that PID exists.
func (c *Commands) Kill(ctx context.Context, pid uint32) (bool, error) {
	return c.sendSignal(ctx, pid, process.Signal_SIGNAL_SIGKILL, "kill process")
}

// SendSignal sends a signal to a running command by PID: one of the
// process.Signal values envd defines (SIGNAL_SIGTERM, SIGNAL_SIGKILL).
// It returns false when no process with that PID exists, matching Kill.
func (c *Commands) SendSignal(ctx context.Context, pid uint32, signal process.Signal) (bool, error) {
	return c.sendSignal(ctx, pid, signal, "send signal")
}

func (c *Commands) sendSignal(ctx context.Context, pid uint32, signal process.Signal, action string) (bool, error) {
	req := connect.NewRequest(&process.SendSignalRequest{
		Process: pidSelector(pid),
		Signal:  signal,
	})
	c.setHeaders(req)

	_, err := c.Rpc.SendSignal(ctx, req)
	if err != nil {
		if connectErr, ok := err.(*connect.Error); ok && connectErr.Code() == connect.CodeNotFound {
			return false, nil
		}
		return false, fmt.Errorf("failed to %s: %w", action, err)
	}

	return true, nil
}

// SendStdin sends data to a command's stdin.
func (c *Commands) SendStdin(ctx context.Context, pid uint32, data string) error {
	req := connect.NewRequest(&process.SendInputRequest{
		Process: pidSelector(pid),
		Input: &process.ProcessInput{
			Input: &process.ProcessInput_Stdin{
				Stdin: []byte(data),
			},
		},
	})
	c.setHeaders(req)

	_, err := c.Rpc.SendInput(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to send stdin: %w", err)
	}

	return nil
}

// CloseStdin closes a command's stdin, signalling EOF to the process. The
// command must have been started with RunOpts.Stdin enabled.
//
// 此方法依赖目标沙箱中运行的 envd 实现 CloseStdin RPC。
// 若 envd 未实现该 RPC，调用会返回错误，不会发送 EOF。
func (c *Commands) CloseStdin(ctx context.Context, pid uint32) error {
	req := connect.NewRequest(&process.CloseStdinRequest{
		Process: pidSelector(pid),
	})
	c.setHeaders(req)

	_, err := c.Rpc.CloseStdin(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to close stdin: %w", err)
	}

	return nil
}

// StreamInput opens an ordered, long-lived input stream to a command's stdin
// and starts feeding it right away. Input is delivered in Send order, unlike
// SendStdin whose every call is a separate request.
//
// Sending input only queues it: a failure of the stream surfaces from the
// next Send or from Close. Close ends the stream and waits for the runtime
// to acknowledge it; it does not signal EOF to the process — use CloseStdin
// for that.
func (c *Commands) StreamInput(ctx context.Context, pid uint32, opts ...StreamInputOpts) *CommandInputHandle {
	opt := StreamInputOpts{}
	if len(opts) > 0 {
		opt = opts[0]
	}
	return newCommandInputHandle(c, pid, false, opt, ctx)
}

// RunOpts contains options for running a command.
type RunOpts struct {
	// Envs are environment variables for the command.
	Envs map[string]string
	// Cwd is the working directory for the command.
	Cwd string
	// User, when non-empty, runs the command as that user. The username is
	// sent via the Authorization header (Basic auth, matching the envd
	// convention) and must exist inside the sandbox image; usernames
	// containing ':' are rejected because Basic auth would split them into
	// a user:password pair. The override applies to the process start
	// request only (Run/Start); other process RPCs (List, Kill, SendStdin,
	// ConnectToProcess) keep the default header. When empty, the configured
	// Authorization header is used (root by default).
	User string
	// Shell is the shell program used to execute the command. Empty =
	// "/bin/bash", preserving the login environment via `-l -c <cmd>`.
	// Set "/bin/sh" or another shell when bash is not available in the
	// sandbox image. Matches Java RunOptions.shell().
	Shell string
	// Stdin enables stdin for the command.
	Stdin bool
	// Tag labels the command. The runtime reports it back in List and it
	// can select the process in requests that address a process by tag.
	// Empty leaves the command untagged.
	Tag string
	// RequestTimeout is the time limit for waiting the command to start —
	// the wait until envd confirms with a start event. Once the start event
	// arrives the limit is disarmed and does not restrict how long the
	// command may keep running or streaming output afterwards. Zero falls
	// back to the client-level request timeout (60s by default); Go has no
	// explicit-disable value for it — to relax the wait, set
	// RequestTimeout itself to a larger value (e.g. time.Hour). Note that a
	// deadline on the context passed to Start does NOT relax this wait: the
	// watchdog is armed independently of the caller's context. On timeout
	// the stream fails with an error while the process keeps running in the
	// sandbox (kill it explicitly via Commands.Kill or
	// CommandHandle.Kill). This matches the official E2B SDK's
	// request_timeout semantics.
	RequestTimeout time.Duration
	// Timeout is the time limit for the whole command stream — from the
	// moment the start request is issued until the end event arrives. This
	// matches the official E2B SDK's timeout semantics, except that zero
	// means no limit: the official SDK defaults to 60s, while unset keeps
	// the stream unbounded here — set it explicitly if you want the
	// official default. On timeout the stream fails with an error while the
	// process keeps running in the sandbox (kill it explicitly via
	// Commands.Kill or CommandHandle.Kill).
	Timeout time.Duration
	// OnStdout is called for each stdout chunk, as the chunk arrives.
	OnStdout func(string)
	// OnStderr is called for each stderr chunk, as the chunk arrives.
	OnStderr func(string)
}

// Run executes a command and waits for it to finish.
func (c *Commands) Run(ctx context.Context, cmd string, opts ...RunOpts) (*CommandResult, error) {
	opt := RunOpts{}
	if len(opts) > 0 {
		opt = opts[0]
	}

	handle, err := c.Start(ctx, cmd, opt)
	if err != nil {
		return nil, err
	}

	return handle.Wait()
}

// Start starts a command and returns a CommandHandle for interacting with it.
// The handle reads the command's output from the moment it is returned: the
// RunOpts callbacks are invoked as output arrives, without Wait. The handle
// keeps the stream's child context (and the opt.Timeout timer) alive until
// the command ends, its stream fails or Disconnect is called; dropping the
// handle without either leaves them to the parent context — call
// Disconnect to release them deterministically.
func (c *Commands) Start(ctx context.Context, cmd string, opts ...RunOpts) (*CommandHandle, error) {
	opt := RunOpts{}
	if len(opts) > 0 {
		opt = opts[0]
	}

	shell := opt.Shell
	if shell == "" {
		shell = "/bin/bash"
	}
	processConfig := &process.ProcessConfig{
		Cmd:  shell,
		Args: []string{"-l", "-c", cmd},
	}
	if opt.Cwd != "" {
		cwd := opt.Cwd
		processConfig.Cwd = &cwd
	}
	if opt.Envs != nil {
		processConfig.Envs = opt.Envs
	}

	startReq := &process.StartRequest{
		Process: processConfig,
		Stdin:   &opt.Stdin,
	}
	if opt.Tag != "" {
		tag := opt.Tag
		startReq.Tag = &tag
	}
	req := connect.NewRequest(startReq)
	c.setHeaders(req)
	if opt.User != "" {
		if strings.ContainsRune(opt.User, ':') {
			return nil, fmt.Errorf("invalid RunOpts.User %q: must not contain ':' (Basic auth would split it into a user:password pair)", opt.User)
		}
		req.Header().Set("Authorization", userAuthHeader(opt.User))
	}

	requestTimeout, requestTimeoutSource := c.requestTimeoutFor(opt.RequestTimeout, "RunOpts.RequestTimeout")
	overall := &overallTimeout{limit: opt.Timeout, source: "RunOpts.Timeout"}
	pid, stream, cancelStream, err := c.startProcess(ctx, req, overall, requestTimeout, requestTimeoutSource, "start command")
	if err != nil {
		return nil, err
	}

	// Kill decouples from the stream context: after a timeout or cancel
	// cuts the stream (or the caller's context dies), killing the process
	// must still work — kill stays an explicit, independent operation in
	// the official E2B contract. WithoutCancel drops the deadline and
	// cancellation but keeps the parent's values (its Value delegates to
	// the parent), so trace spans and context-carried credentials still
	// reach the kill RPC; only the cancellation/deadline is shed, which is
	// what lets the kill outlive a stream that was already cut.
	handleKill := func() bool {
		killed, _ := c.Kill(context.WithoutCancel(ctx), pid)
		return killed
	}
	return newStartCommandHandle(pid, stream, handleKill, cancelStream, overall, ctx,
		commandCallbacks{stdout: opt.OnStdout, stderr: opt.OnStderr}), nil
}

// startProcess opens a Start stream for req and waits for its start event. It
// returns the started PID, the stream positioned after the start event and
// the function releasing the stream's context, for the caller's handle to own.
func (c *Commands) startProcess(
	ctx context.Context,
	req *connect.Request[process.StartRequest],
	overall *overallTimeout,
	requestTimeout time.Duration,
	requestTimeoutSource string,
	action string,
) (uint32, *connect.ServerStreamForClient[process.StartResponse], context.CancelFunc, error) {
	var (
		stream     *connect.ServerStreamForClient[process.StartResponse]
		startEvent *process.StartResponse
	)
	cancelStream, err := c.openEventStream(ctx, overall, requestTimeout, requestTimeoutSource, "start event", func(streamCtx context.Context) error {
		s, err := c.resolvedStreamRPC().Start(streamCtx, req)
		if err != nil {
			return fmt.Errorf("failed to %s: %w", action, err)
		}
		if !s.Receive() {
			s.Close()
			if err := s.Err(); err != nil {
				return fmt.Errorf("failed to receive start event: %w", err)
			}
			return fmt.Errorf("stream closed without start event")
		}
		stream = s
		startEvent = s.Msg()
		return nil
	})
	if err != nil {
		return 0, nil, nil, err
	}

	if startEvent.GetEvent() == nil || startEvent.GetEvent().GetStart() == nil {
		cancelStream()
		stream.Close()
		return 0, nil, nil, fmt.Errorf("expected start event, got: %v", startEvent)
	}

	return startEvent.GetEvent().GetStart().GetPid(), stream, cancelStream, nil
}

// openEventStream opens a process output stream (Start or Connect) and waits
// for its start event. open issues the request on the context derived here and
// returns an already-wrapped error when the stream or its first event could
// not be received. On success it returns the function releasing the stream's
// context, for the handle to own.
func (c *Commands) openEventStream(
	ctx context.Context,
	overall *overallTimeout,
	requestTimeout time.Duration,
	requestTimeoutSource string,
	event string,
	open func(streamCtx context.Context) error,
) (context.CancelFunc, error) {
	// The output stream runs on the streaming HTTP client, which sets no
	// overall timeout (Config.StreamingHTTPClient uses Timeout: 0); the child
	// context still inherits any deadline on ctx. The request-timeout
	// watchdog below cancels it while waiting for the start event and is
	// disarmed as soon as the start event arrives, so it never limits how
	// long the command may keep running afterwards.
	streamCtx, cancelStream := overall.arm(ctx)
	// Arm the watchdog before the blocking RPC call: the opening RPC waits
	// for the response headers inside client.Do, so the watchdog must
	// already be running to bound that wait. Inherent narrow race: when
	// the watchdog fires in the same instant the start event arrives, the
	// stream is canceled and opening may succeed while the handle reports a
	// plain context-canceled stream error instead of a timeout message. The
	// window is microseconds, nothing leaks; accepted.
	watchdog := time.AfterFunc(requestTimeout, cancelStream)

	if err := open(streamCtx); err != nil {
		cancelStream()
		// Timer.Stop returns false when the timer already fired, so the
		// first Stop call distinguishes a request timeout from other stream
		// errors.
		if !watchdog.Stop() {
			return nil, fmt.Errorf("timed out after %s waiting for the %s (%s; the process may still be running in the sandbox)", requestTimeout, event, requestTimeoutSource)
		}
		if err := overall.err(); err != nil {
			return nil, err
		}
		// Same attribution as finish() once the start event arrived: a stream
		// closed by envd because the caller's deadline passed (it learns the
		// deadline through Connect-Timeout-Ms) is reported as the caller's, not
		// as a failed start event.
		if err := callerEnded(ctx); err != nil {
			return nil, err
		}
		return nil, err
	}
	// Start event arrived — disarm the request watchdog; the rest of the
	// stream is not bounded by it.
	watchdog.Stop()

	return cancelStream, nil
}

// requestTimeoutFor resolves the limit for opening a stream: the per-call
// option when set, else the client-level request timeout. It also returns
// the user-facing source named in the timeout message.
func (c *Commands) requestTimeoutFor(perCall time.Duration, source string) (time.Duration, string) {
	if perCall > 0 {
		return perCall, source
	}
	return c.resolvedRequestTimeout(), "client-level request timeout"
}

// resolvedRequestTimeout returns the effective client-level request timeout.
// The field is unexported and only set by the constructors, but Commands
// has exported fields (Rpc, StreamRPC), so a struct literal like
// &Commands{Rpc: rpc, StreamRPC: rpc} is a legal construction that leaves
// requestTimeout zero — and time.AfterFunc(0, ...) fires immediately,
// failing every Start/ConnectToProcess with "timed out after 0s". Guard
// that path by falling back to the package default, matching NewCommands.
func (c *Commands) resolvedRequestTimeout() time.Duration {
	if c.requestTimeout > 0 {
		return c.requestTimeout
	}
	return defaultRequestTimeout
}

// resolvedStreamRPC returns the client for server-streaming process RPCs,
// falling back to Rpc when StreamRPC is unset. A struct literal like
// &Commands{Rpc: rpc} is a legal construction (both fields are exported)
// that leaves StreamRPC nil — before the streaming-client split this value
// worked because Start/ConnectToProcess ran on Rpc, so the fallback keeps
// that construction working instead of panicking on a nil interface.
func (c *Commands) resolvedStreamRPC() processconnect.ProcessClient {
	if c.StreamRPC != nil {
		return c.StreamRPC
	}
	return c.Rpc
}

// ConnectOpts contains options for connecting to a running command. It
// mirrors the official E2B connect capability, which offers the same two
// per-call limits as start; previously only the client-level request
// timeout applied to ConnectToProcess.
type ConnectOpts struct {
	// RequestTimeout is the time limit for waiting for the connect start
	// event. Zero falls back to the client-level request timeout (60s by
	// default); Go has no explicit-disable value for it — to relax the
	// wait, set RequestTimeout itself to a larger value (e.g. time.Hour).
	// Like RunOpts.RequestTimeout, a deadline on the context passed to
	// ConnectToProcess does NOT relax this wait. This matches the official
	// E2B connect request_timeout semantics.
	RequestTimeout time.Duration
	// Timeout is the time limit for the whole connect stream — from the
	// moment the connect request is issued until the end event arrives.
	// Zero means no limit. On timeout the stream fails with an error while
	// the process keeps running in the sandbox (kill it explicitly via
	// Commands.Kill or CommandHandle.Kill).
	Timeout time.Duration
	// OnStdout is called for each stdout chunk of the process, as the chunk
	// arrives. Output produced before the connection was opened is not
	// replayed.
	OnStdout func(string)
	// OnStderr is called for each stderr chunk of the process, as the chunk
	// arrives.
	OnStderr func(string)
}

// ConnectToProcess connects to a running command by PID.
// The handle reads the command's output from the moment it is returned: the
// ConnectOpts callbacks are invoked as output arrives, without Wait. The
// handle keeps the stream's child context (and the opt.Timeout timer) alive
// until the command ends, its stream fails or Disconnect is called; dropping
// the handle without either leaves them to the parent context — call
// Disconnect to release them deterministically.
func (c *Commands) ConnectToProcess(ctx context.Context, pid uint32, opts ...ConnectOpts) (*CommandHandle, error) {
	opt := ConnectOpts{}
	if len(opts) > 0 {
		opt = opts[0]
	}
	req := connect.NewRequest(&process.ConnectRequest{
		Process: pidSelector(pid),
	})
	c.setHeaders(req)

	// The subscription runs on the streaming client (no overall HTTP
	// timeout) like Start: the process being watched may outlive any fixed
	// deadline. Opening the stream is still bounded by the request timeout
	// via the watchdog inside openEventStream — per call via
	// ConnectOpts.RequestTimeout, falling back to the client-level value
	// (the official E2B connect request_timeout role).
	requestTimeout, requestTimeoutSource := c.requestTimeoutFor(opt.RequestTimeout, "ConnectOpts.RequestTimeout")
	overall := &overallTimeout{limit: opt.Timeout, source: "ConnectOpts.Timeout"}
	var (
		stream     *connect.ServerStreamForClient[process.ConnectResponse]
		startEvent *process.ConnectResponse
	)
	cancelStream, err := c.openEventStream(ctx, overall, requestTimeout, requestTimeoutSource, "connect event", func(streamCtx context.Context) error {
		s, err := c.resolvedStreamRPC().Connect(streamCtx, req)
		if err != nil {
			return fmt.Errorf("failed to connect to process: %w", err)
		}
		if !s.Receive() {
			s.Close()
			if err := s.Err(); err != nil {
				return fmt.Errorf("failed to receive connect event: %w", err)
			}
			return fmt.Errorf("stream closed without connect event")
		}
		stream = s
		startEvent = s.Msg()
		return nil
	})
	if err != nil {
		return nil, err
	}

	if startEvent.GetEvent() == nil || startEvent.GetEvent().GetStart() == nil {
		cancelStream()
		stream.Close()
		return nil, fmt.Errorf("expected start event, got: %v", startEvent)
	}

	actualPid := startEvent.GetEvent().GetStart().GetPid()

	// Kill decouples from the stream context: after a timeout or cancel
	// cuts the stream (or the caller's context dies), killing the process
	// must still work — kill stays an explicit, independent operation in
	// the official E2B contract. WithoutCancel drops the deadline and
	// cancellation but keeps the parent's values (its Value delegates to
	// the parent), so trace spans and context-carried credentials still
	// reach the kill RPC; only the cancellation/deadline is shed, which is
	// what lets the kill outlive a stream that was already cut.
	handleKill := func() bool {
		killed, _ := c.Kill(context.WithoutCancel(ctx), actualPid)
		return killed
	}
	return newConnectCommandHandle(actualPid, stream, handleKill, cancelStream, overall, ctx,
		commandCallbacks{stdout: opt.OnStdout, stderr: opt.OnStderr}), nil
}

func (c *Commands) setHeaders(req interface{ Header() http.Header }) {
	c.setStreamHeaders(req.Header())
}

// setStreamHeaders applies the configured headers to a stream's request
// header, the header view client-streaming RPCs expose.
func (c *Commands) setStreamHeaders(header http.Header) {
	for k, v := range c.headers {
		header.Set(k, v)
	}
}

// userAuthHeader returns the Authorization header value that authenticates
// as the given user, matching the envd Basic-auth convention ("user:" with an
// empty password).
func userAuthHeader(user string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"))
}
