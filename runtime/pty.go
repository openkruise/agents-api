package runtime

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/process"
)

// Pty provides PTY (pseudo-terminal) sessions in the sandbox via the envd
// process service. A PTY is an interactive /bin/bash shell whose output is a
// single byte stream, delivered to the callback given when the session is
// created or connected to.
type Pty struct {
	commands *Commands
}

// NewPty creates a Pty working through the given Commands client.
func NewPty(commands *Commands) *Pty {
	return &Pty{commands: commands}
}

// PtyCreateOpts contains options for creating a PTY.
type PtyCreateOpts struct {
	// Cols is the number of columns of the PTY. Required.
	Cols uint16
	// Rows is the number of rows of the PTY. Required.
	Rows uint16
	// OnData receives the PTY's output, as it arrives. Required in practice:
	// without it the output is dropped.
	OnData func([]byte)
	// Timeout is the maximum duration of the PTY session's output stream.
	// Once it expires the stream fails and Wait returns an error, while the
	// process keeps running in the sandbox (kill it via Pty.Kill or
	// CommandHandle.Kill). Zero uses the default of 60s, like the official
	// E2B SDK; a negative value disables the limit.
	Timeout time.Duration
	// RequestTimeout is the time limit for waiting for the PTY to start —
	// the wait until the runtime confirms with a start event. Zero falls
	// back to the client-level request timeout (60s by default); to relax
	// the wait, set RequestTimeout itself to a larger value. Like
	// RunOpts.RequestTimeout, a deadline on the context passed to Create
	// does NOT relax this wait.
	RequestTimeout time.Duration
	// User, when non-empty, runs the PTY as that user, with the same
	// constraints as RunOpts.User.
	User string
	// Envs are environment variables for the PTY. TERM, LANG and LC_ALL
	// default to xterm-256color and C.UTF-8 when not set here.
	Envs map[string]string
	// Cwd is the working directory for the PTY. Empty uses the user's home
	// directory.
	Cwd string
}

// PtyConnectOpts contains options for connecting to a running PTY.
type PtyConnectOpts struct {
	// OnData receives the PTY's output, as it arrives.
	OnData func([]byte)
	// Timeout is the maximum duration of the connected output stream, with
	// the same semantics as PtyCreateOpts.Timeout.
	Timeout time.Duration
	// RequestTimeout is the time limit for waiting for the connect event,
	// with the same semantics as PtyCreateOpts.RequestTimeout.
	RequestTimeout time.Duration
}

// Create creates a PTY running an interactive login bash shell
// (/bin/bash -i -l) and returns a handle to it. The handle delivers the
// PTY's output to opts.OnData from the moment it is returned, without Wait.
//
// Wait on the returned handle waits for the shell to exit; Disconnect stops
// receiving its output without ending the session.
func (p *Pty) Create(ctx context.Context, opts PtyCreateOpts) (*CommandHandle, error) {
	// Copy the environment before filling in the defaults, so the caller's
	// map is not changed.
	envs := make(map[string]string, len(opts.Envs)+3)
	for k, v := range opts.Envs {
		envs[k] = v
	}
	for _, name := range []string{"LANG", "LC_ALL"} {
		if _, ok := envs[name]; !ok {
			envs[name] = "C.UTF-8"
		}
	}
	if _, ok := envs["TERM"]; !ok {
		envs["TERM"] = "xterm-256color"
	}

	config := &process.ProcessConfig{
		Cmd:  "/bin/bash",
		Args: []string{"-i", "-l"},
		Envs: envs,
	}
	if opts.Cwd != "" {
		cwd := opts.Cwd
		config.Cwd = &cwd
	}

	req := connect.NewRequest(&process.StartRequest{
		Process: config,
		Pty: &process.PTY{
			Size: &process.PTY_Size{
				Cols: uint32(opts.Cols),
				Rows: uint32(opts.Rows),
			},
		},
	})
	p.commands.setHeaders(req)
	if opts.User != "" {
		if strings.ContainsRune(opts.User, ':') {
			return nil, fmt.Errorf("invalid PtyCreateOpts.User %q: must not contain ':' (Basic auth would split it into a user:password pair)", opts.User)
		}
		req.Header().Set("Authorization", userAuthHeader(opts.User))
	}
	// The runtime sends keepalives on the PTY stream so that an idle shell
	// is not dropped by a proxy in between.
	req.Header().Set(keepalivePingHeader, keepalivePingHeaderValue)

	requestTimeout, requestTimeoutSource := p.commands.requestTimeoutFor(opts.RequestTimeout, "PtyCreateOpts.RequestTimeout")
	overall := &overallTimeout{limit: streamTimeout(opts.Timeout), source: "PtyCreateOpts.Timeout"}
	pid, stream, cancelStream, err := p.commands.startProcess(ctx, req, overall, requestTimeout, requestTimeoutSource, "create pty")
	if err != nil {
		return nil, err
	}

	return newStartCommandHandle(pid, stream, p.handleKill(ctx, pid), cancelStream, overall, ctx,
		commandCallbacks{pty: opts.OnData}), nil
}

// Connect connects to a running PTY by PID and returns a handle to it. The
// list of running PTYs is available through Commands.List.
// The handle delivers the PTY's output to opts.OnData from the moment it is
// returned, without Wait.
func (p *Pty) Connect(ctx context.Context, pid uint32, opts ...PtyConnectOpts) (*CommandHandle, error) {
	opt := PtyConnectOpts{}
	if len(opts) > 0 {
		opt = opts[0]
	}
	req := connect.NewRequest(&process.ConnectRequest{
		Process: pidSelector(pid),
	})
	p.commands.setHeaders(req)
	req.Header().Set(keepalivePingHeader, keepalivePingHeaderValue)

	requestTimeout, requestTimeoutSource := p.commands.requestTimeoutFor(opt.RequestTimeout, "PtyConnectOpts.RequestTimeout")
	overall := &overallTimeout{limit: streamTimeout(opt.Timeout), source: "PtyConnectOpts.Timeout"}
	var (
		stream     *connect.ServerStreamForClient[process.ConnectResponse]
		startEvent *process.ConnectResponse
	)
	cancelStream, err := p.commands.openEventStream(ctx, overall, requestTimeout, requestTimeoutSource, "connect event", func(streamCtx context.Context) error {
		s, err := p.commands.resolvedStreamRPC().Connect(streamCtx, req)
		if err != nil {
			return fmt.Errorf("failed to connect to pty: %w", err)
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
	return newConnectCommandHandle(actualPid, stream, p.handleKill(ctx, actualPid), cancelStream, overall, ctx,
		commandCallbacks{pty: opt.OnData}), nil
}

// SendInput sends input to a PTY by PID.
func (p *Pty) SendInput(ctx context.Context, pid uint32, data []byte) error {
	req := connect.NewRequest(&process.SendInputRequest{
		Process: pidSelector(pid),
		Input: &process.ProcessInput{
			Input: &process.ProcessInput_Pty{
				Pty: data,
			},
		},
	})
	p.commands.setHeaders(req)

	_, err := p.commands.Rpc.SendInput(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to send pty input: %w", err)
	}

	return nil
}

// StreamInput opens an ordered, long-lived input stream to a PTY and starts
// feeding it right away. Input is delivered in Send order, unlike SendInput
// whose every call is a separate request. It behaves like Commands.StreamInput
// otherwise.
func (p *Pty) StreamInput(ctx context.Context, pid uint32, opts ...StreamInputOpts) *CommandInputHandle {
	opt := StreamInputOpts{}
	if len(opts) > 0 {
		opt = opts[0]
	}
	return newCommandInputHandle(p.commands, pid, true, opt, ctx)
}

// Resize sets the size of a PTY, for when its terminal window is resized.
func (p *Pty) Resize(ctx context.Context, pid uint32, cols, rows uint16) error {
	req := connect.NewRequest(&process.UpdateRequest{
		Process: pidSelector(pid),
		Pty: &process.PTY{
			Size: &process.PTY_Size{
				Cols: uint32(cols),
				Rows: uint32(rows),
			},
		},
	})
	p.commands.setHeaders(req)

	_, err := p.commands.Rpc.Update(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to resize pty: %w", err)
	}

	return nil
}

// Kill kills a running PTY by PID using SIGKILL.
// It returns false when no process with that PID exists.
func (p *Pty) Kill(ctx context.Context, pid uint32) (bool, error) {
	return p.commands.Kill(ctx, pid)
}

// handleKill builds a handle's kill callback, independent of the handle's
// stream context (see Commands.Start for why).
func (p *Pty) handleKill(ctx context.Context, pid uint32) func() bool {
	return func() bool {
		killed, _ := p.commands.Kill(context.WithoutCancel(ctx), pid)
		return killed
	}
}

// streamTimeout resolves the timeout of a stream that defaults to
// defaultStreamTimeout when unset: zero is the default, a negative value
// disables the limit.
func streamTimeout(timeout time.Duration) time.Duration {
	switch {
	case timeout == 0:
		return defaultStreamTimeout
	case timeout < 0:
		return 0
	default:
		return timeout
	}
}
