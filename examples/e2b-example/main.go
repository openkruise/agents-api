package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	sandbox "github.com/openkruise/agents-api/e2b"
	"github.com/openkruise/agents-api/runtime"
	"github.com/openkruise/agents-api/runtime/envd/process"
)

const (
	// Defaults can be overridden via environment variables so a prebuilt
	// binary can be pointed at any environment without recompiling:
	//
	//	E2B_API_KEY  -> apiKey
	//	E2B_DOMAIN   -> domain
	//	E2B_TEMPLATE -> template
	//	E2B_PROTOCOL -> routing (private by default, native for subdomain routing)
	//	E2B_SCHEME   -> scheme (derived from SSL_CERT_FILE when unset)
	//	SSL_CERT_FILE -> CA bundle trusted for https (PEM)
	defaultAPIKey   = "your-apiKey"
	defaultDomain   = "your.domain.com"
	defaultTemplate = "code-interpreter"
)

// envOr returns the value of the environment variable key, or fallback when
// unset or empty.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	ctx := context.Background()

	domain := envOr("E2B_DOMAIN", defaultDomain)
	template := envOr("E2B_TEMPLATE", defaultTemplate)

	fmt.Println("========== E2B Sandbox Go SDK Example ==========")
	fmt.Printf("Config: domain=%s, template=%s\n", domain, template)

	// ========== 1. Connection Configuration ==========
	// Defaults to the private path-gateway routing; buildConfig lists the
	// environment variables that override it.
	//
	//   Native  -> API: https://api.<domain>
	//              Sandbox: https://<port>-<sandboxID>.<domain>
	//   Private -> API: <scheme>://<domain>/kruise/api
	//              Sandbox: <scheme>://<domain>/kruise/<sandboxID>/<port>
	configOpts := buildConfig()

	// ========== 2. Sandbox Management API ==========
	api := sandbox.NewSandboxApi(sandbox.NewConnectionConfig(configOpts...))

	fmt.Println("\n--- Listing existing sandboxes ---")
	listSandboxes(ctx, api)

	// ========== 2.1. List with Pagination ==========
	fmt.Println("\n--- Listing sandboxes with pagination (2 per page) ---")
	listSandboxesWithPagination(ctx, api)

	// ========== 3. Create Sandbox ==========
	fmt.Println("\n--- Creating sandbox ---")
	// The example keeps one input stream idle for more than a minute (step 7 of
	// the command streaming demo), so the sandbox gets a generous lifetime.
	sb, err := sandbox.Create(ctx, template,
		sandbox.WithConfig(configOpts...),
		sandbox.WithTimeout(600),
	)
	if err != nil {
		log.Fatalf("Failed to create sandbox: %v", err)
	}
	fmt.Printf("Successfully created sandbox: %s (template: %s)\n", sb.SandboxID(), sb.TemplateID())

	// Ensure cleanup on exit.
	defer cleanup(ctx, sb)

	// ========== 4. Sandbox Info ==========
	fmt.Println("\n--- Sandbox Info ---")
	showSandboxInfo(ctx, sb)

	// ========== 5. Command Operations Demo ==========
	fmt.Println("\n--- Command Operations Demo ---")
	demonstrateCommandOperations(ctx, sb.Commands)

	// ========== 6. Filesystem Operations Demo ==========
	fmt.Println("\n--- Filesystem Operations Demo ---")
	demonstrateFileOperations(ctx, sb.Files)

	// ========== 7. Code Interpreter Demo ==========
	fmt.Println("\n--- Code Interpreter Demo ---")
	demonstrateCodeInterpreter(ctx, sb)

	// ========== 8. PTY Session Demo ==========
	fmt.Println("\n--- PTY Session Demo ---")
	demonstratePty(ctx, sb)

	// ========== 9. Command Streaming Demo ==========
	fmt.Println("\n--- Command Streaming Demo ---")
	demonstrateCommandStreaming(ctx, sb)

	// ========== 10. Directory Watch Demo ==========
	fmt.Println("\n--- Directory Watch Demo ---")
	demonstrateWatchDir(ctx, sb)

	// ========== 11. Snapshot Demo ==========
	fmt.Println("\n--- Snapshot Demo ---")
	snapshotID := demonstrateSnapshots(ctx, sb, api, configOpts)

	// ========== 12. Template Demo ==========
	fmt.Println("\n--- Template Demo ---")
	demonstrateTemplates(ctx, configOpts, template, snapshotID)

	// ========== 13. Network Update Demo ==========
	fmt.Println("\n--- Network Update Demo ---")
	demonstrateNetworkUpdate(ctx, sb)

	fmt.Println("\n========== Example completed ==========")
}

// buildConfig assembles the connection options from the environment.
//
// Default to the private path-gateway routing ({domain}/kruise/...);
// set E2B_PROTOCOL=native for subdomain-based routing. The scheme is
// derived from the presence of SSL_CERT_FILE unless set explicitly, and
// the CA bundle it points to is trusted (self-signed environments).
func buildConfig() []sandbox.ConnectionConfigOption {
	apiKey := envOr("E2B_API_KEY", defaultAPIKey)
	domain := envOr("E2B_DOMAIN", defaultDomain)
	protocol := envOr("E2B_PROTOCOL", string(sandbox.ProtocolPrivate))

	// Derive scheme from SSL_CERT_FILE presence unless set explicitly.
	scheme := envOr("E2B_SCHEME", "")
	certFile := os.Getenv("SSL_CERT_FILE")
	if scheme == "" {
		if certFile != "" {
			scheme = "https"
		} else {
			scheme = "http"
		}
	}

	fmt.Printf("Config: domain=%s, protocol=%s, scheme=%s\n", domain, protocol, scheme)

	configOpts := []sandbox.ConnectionConfigOption{
		sandbox.WithAPIKey(apiKey),
		sandbox.WithDomain(domain),
		sandbox.WithProtocol(sandbox.Protocol(protocol)),
		sandbox.WithScheme(scheme),
	}

	// Trust the CA bundle from SSL_CERT_FILE (self-signed environments).
	if certFile != "" && scheme == "https" {
		pem, err := os.ReadFile(certFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to read SSL_CERT_FILE %s: %v\n", certFile, err)
			os.Exit(1)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			fmt.Fprintf(os.Stderr, "No certificates found in SSL_CERT_FILE %s\n", certFile)
			os.Exit(1)
		}
		// HTTP/2 is asked for on purpose: a transport of one's own speaks
		// HTTP/1.1 only otherwise, and on an HTTP/1.1 connection an input
		// stream that stays open did not get its input through to the
		// sandbox on the test bench — the input arrived only once the
		// stream was closed.
		configOpts = append(configOpts, sandbox.WithHTTPClient(&http.Client{
			Transport: &http.Transport{
				TLSClientConfig:   &tls.Config{RootCAs: pool},
				ForceAttemptHTTP2: true,
			},
		}))
	}
	return configOpts
}

// ptyOutput accumulates the output of a PTY so that the example can check
// what the shell printed. A terminal echoes the typed input and emits escape
// sequences, so the raw output is not printed.
type ptyOutput struct {
	mu  sync.Mutex
	out strings.Builder
}

// append records one chunk of PTY output.
func (o *ptyOutput) append(data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.out.Write(data)
}

// String returns everything the PTY printed so far.
func (o *ptyOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.out.String()
}

// outputMarker is an output callback of a command that prints every chunk
// and notes whether output containing marker has arrived.
type outputMarker struct {
	mu     sync.Mutex
	marker string
	seen   bool
}

// onStdout prints the chunk and notes the marker.
func (m *outputMarker) onStdout(chunk string) {
	fmt.Printf("    [stdout] %s", chunk)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen = m.seen || strings.Contains(chunk, m.marker)
}

// found reports whether output containing the marker has arrived.
func (m *outputMarker) found() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seen
}

// waitFor blocks until done returns true, polling every 50ms, and reports
// whether done became true before the timeout.
func waitFor(timeout time.Duration, done func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if done() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return done()
}

// waitBounded waits for a command to end for at most timeout. timedOut
// reports that the command did not end in time; the command is killed then,
// as nothing else would end it.
func waitBounded(h *runtime.CommandHandle, timeout time.Duration) (res *runtime.CommandResult, err error, timedOut bool) {
	done := make(chan struct{})
	go func() {
		res, err = h.Wait()
		close(done)
	}()
	select {
	case <-done:
		return res, err, false
	case <-time.After(timeout):
		h.Kill()
		<-done
		return nil, nil, true
	}
}

// demonstratePty exercises the PTY API surface (sb.Pty), which is separate
// from Commands: a PTY has its own input methods and its own output callback.
func demonstratePty(ctx context.Context, sb *sandbox.Sandbox) {
	out := &ptyOutput{}

	// [1] Create: an interactive login shell (/bin/bash) in a pseudo-terminal.
	// Its output is delivered to OnData, as bytes, as it arrives; it does not
	// go to a command's stdout callback.
	fmt.Println("\n[1] Creating a PTY: an interactive /bin/bash, 80x24...")
	h, err := sb.Pty.Create(ctx, runtime.PtyCreateOpts{
		Cols:   80,
		Rows:   24,
		OnData: out.append,
		// The limit on the PTY's output stream. Zero applies the default
		// of 60s, like the official E2B SDK.
		Timeout: 2 * time.Minute,
	})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	pid := h.Pid()
	fmt.Printf("    PTY started with PID: %d\n", pid)

	// [2] Send input with Pty.SendInput: one request carrying one piece of
	// input. The terminal echoes what was typed, so the marker is spelled
	// out by the shell only, not by the typed line.
	fmt.Println("\n[2] Sending input (Pty.SendInput)...")
	if err := sb.Pty.SendInput(ctx, pid, []byte("echo pty-hello-$((6*7))\n")); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else if waitFor(15*time.Second, func() bool { return strings.Contains(out.String(), "pty-hello-42") }) {
		fmt.Println("    The shell answered: pty-hello-42")
	} else {
		fmt.Println("    The shell did not answer within 15s")
	}

	// [3] Resize the PTY, then ask the terminal for its size.
	fmt.Println("\n[3] Resizing the PTY to 120x40 (Pty.Resize)...")
	if err := sb.Pty.Resize(ctx, pid, 120, 40); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else if err := sb.Pty.SendInput(ctx, pid, []byte("stty size\n")); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else if waitFor(15*time.Second, func() bool { return strings.Contains(out.String(), "40 120") }) {
		fmt.Println("    stty size reports: 40 120 (rows columns)")
	} else {
		fmt.Println("    The shell did not report the new size within 15s")
	}

	// [4] Send input through an input stream: Pty.StreamInput keeps one
	// ordered stream open, unlike SendInput whose every call is a separate
	// request. The input reaches the shell while the stream is open; it does
	// not wait for Close.
	fmt.Println("\n[4] Sending input through an input stream (Pty.StreamInput)...")
	in := sb.Pty.StreamInput(ctx, pid)
	if err := in.Send([]byte("echo from-stream-$((1))input\n")); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	fmt.Println("    The stream stays open; waiting up to 15s for the shell to answer...")
	if waitFor(15*time.Second, func() bool { return strings.Contains(out.String(), "from-stream-1input") }) {
		fmt.Println("    The shell answered while the stream was open: from-stream-1input")
	} else {
		fmt.Println("    FAIL: the shell did not answer within 15s while the stream was open")
	}
	// Close ends the stream and waits for the runtime to acknowledge it. It
	// does not end the shell session.
	if err := in.Close(); err != nil {
		fmt.Printf("    Error closing the input stream: %v\n", err)
	} else {
		fmt.Println("    Input stream closed")
	}

	// [5] Disconnect stops receiving the PTY's output; the shell keeps
	// running.
	fmt.Println("\n[5] Disconnecting from the PTY (the shell keeps running)...")
	h.Disconnect()

	// [6] Connect to the running PTY by its PID.
	fmt.Println("\n[6] Connecting to the running PTY by PID (Pty.Connect)...")
	h2, err := sb.Pty.Connect(ctx, pid, runtime.PtyConnectOpts{
		OnData:  out.append,
		Timeout: 2 * time.Minute,
	})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	defer h2.Disconnect()
	if err := sb.Pty.SendInput(ctx, pid, []byte("echo re$((2))connected\n")); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else if waitFor(15*time.Second, func() bool { return strings.Contains(out.String(), "re2connected") }) {
		fmt.Println("    The shell answered after the reconnect: re2connected")
	} else {
		fmt.Println("    The shell did not answer within 15s")
	}

	// [7] Kill the PTY.
	fmt.Println("\n[7] Killing the PTY (Pty.Kill)...")
	if killed, err := sb.Pty.Kill(ctx, pid); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Kill PID %d: %v\n", pid, killed)
	}

	// [8] Create a PTY with the remaining creation options: the user, the
	// working directory, environment variables and the wait for the PTY to
	// start.
	fmt.Println("\n[8] Creating a PTY with User, Cwd, Envs and RequestTimeout...")
	opts := &ptyOutput{}
	h3, err := sb.Pty.Create(ctx, runtime.PtyCreateOpts{
		Cols:    80,
		Rows:    24,
		OnData:  opts.append,
		Timeout: 2 * time.Minute,
		// The limit on the wait for the PTY to start; it does not bound the
		// session.
		RequestTimeout: 10 * time.Second,
		User:           "root",
		Cwd:            "/tmp",
		Envs:           map[string]string{"PTY_DEMO": "pty-env-demo"},
	})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	defer h3.Disconnect()
	pid3 := h3.Pid()
	fmt.Printf("    PTY started with PID: %d\n", pid3)
	// The typed line spells none of the expected answers out.
	if err := sb.Pty.SendInput(ctx, pid3, []byte("whoami; pwd; echo $PTY_DEMO\n")); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else if waitFor(15*time.Second, func() bool {
		got := opts.String()
		return strings.Contains(got, "root") && strings.Contains(got, "/tmp") && strings.Contains(got, "pty-env-demo")
	}) {
		got := opts.String()
		fmt.Printf("    In the PTY output: user is root: %v, cwd is /tmp: %v, $PTY_DEMO is set: %v\n",
			strings.Contains(got, "root"), strings.Contains(got, "/tmp"), strings.Contains(got, "pty-env-demo"))
	} else {
		fmt.Println("    The PTY did not answer within 15s")
	}

	// [9] An input stream with a time limit: once the limit passed, Send and
	// Close report the failure.
	fmt.Println("\n[9] Opening an input stream with a 3s time limit (Pty.StreamInput, StreamInputOpts.Timeout)...")
	limited := sb.Pty.StreamInput(ctx, pid3, runtime.StreamInputOpts{Timeout: 3 * time.Second})
	if err := limited.Send([]byte("echo before-the-limit\n")); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	fmt.Println("    Waiting 5s for the 3s limit of the stream to pass...")
	time.Sleep(5 * time.Second)
	if err := limited.Send([]byte("echo after-the-limit\n")); err != nil {
		fmt.Printf("    Send after the limit failed as expected: %v\n", err)
	} else {
		fmt.Println("    FAIL: Send after the limit did not fail")
	}
	if err := limited.Close(); err != nil {
		fmt.Printf("    Close reports the failure: %v\n", err)
	} else {
		fmt.Println("    FAIL: Close after the limit did not fail")
	}

	// [10] Kill reports false for a process that does not exist.
	fmt.Println("\n[10] Killing the PTY twice (Pty.Kill reports false the second time)...")
	for attempt := 1; attempt <= 2; attempt++ {
		killed, err := sb.Pty.Kill(ctx, pid3)
		if err != nil {
			fmt.Printf("    Error on kill #%d: %v\n", attempt, err)
			break
		}
		fmt.Printf("    Kill #%d: %v\n", attempt, killed)
		time.Sleep(time.Second)
	}
}

// demonstrateCommandStreaming exercises the command features around a
// running command: tags, background output callbacks, input streams, the
// completed state, signals and closing stdin.
func demonstrateCommandStreaming(ctx context.Context, sb *sandbox.Sandbox) {
	// [1] Start a command with a tag and output callbacks. The callbacks are
	// invoked as output arrives; Wait does not have to be called for them.
	// answered notes the line step 3 writes, so that the step can tell when
	// the command has printed it.
	fmt.Println("\n[1] Starting a tagged command with output callbacks...")
	answered := &outputMarker{marker: "got: hello from the input stream"}
	h, err := sb.Commands.Start(ctx, `IFS= read -r line; echo "got: $line"; sleep 1; echo finished`, runtime.RunOpts{
		Stdin:    true,
		Tag:      "stream-input-demo",
		OnStdout: answered.onStdout,
		OnStderr: func(chunk string) { fmt.Printf("    [stderr] %s", chunk) },
	})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	pid := h.Pid()
	fmt.Printf("    Started with PID: %d, IsCompleted: %v\n", pid, h.IsCompleted())

	// [2] List: the command can be found by its tag.
	fmt.Println("\n[2] Listing processes (looking for the tag)...")
	if found := findProcessByTag(ctx, sb.Commands, "stream-input-demo"); found != 0 {
		fmt.Printf("    Found the command by its tag, PID: %d\n", found)
	} else {
		fmt.Println("    No process with the tag was found")
	}

	// [3] Write to stdin through an input stream: Commands.StreamInput
	// delivers everything sent through it in order, on one stream. The input
	// reaches the command while the stream is open; it does not wait for
	// Close.
	fmt.Println("\n[3] Writing to stdin through an input stream (Commands.StreamInput)...")
	in := sb.Commands.StreamInput(ctx, pid)
	if err := in.Send([]byte("hello ")); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	if err := in.Send([]byte("from the input stream\n")); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	fmt.Println("    The stream stays open; waiting up to 15s for the command to print the line...")
	if waitFor(15*time.Second, answered.found) {
		fmt.Println("    The command printed the line while the stream was open")
	} else {
		fmt.Println("    FAIL: the command did not print the line within 15s while the stream was open")
	}
	// Close ends the stream and waits for the runtime to acknowledge it. It
	// does not signal EOF to the process.
	if err := in.Close(); err != nil {
		fmt.Printf("    Error closing the input stream: %v\n", err)
	} else {
		fmt.Println("    Input stream closed")
	}

	// [4] Wait for the command to end.
	fmt.Println("\n[4] Waiting for the command to finish (Wait)...")
	res, err := h.Wait()
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	fmt.Printf("    Exit: %d, Stdout: %s", res.ExitCode, res.Stdout)
	fmt.Printf("    IsCompleted: %v\n", h.IsCompleted())

	// [5] 关闭进程的 stdin，使 cat 收到 EOF 后退出。此操作需要 envd
	// 实现 CloseStdin RPC；调用失败时，示例会终止 cat 以完成清理。
	fmt.Println("\n[5] Signalling EOF to the stdin of `cat` (Commands.CloseStdin)...")
	cat, err := sb.Commands.Start(ctx, "cat", runtime.RunOpts{Stdin: true})
	if err != nil {
		fmt.Printf("    Error starting `cat`: %v\n", err)
		return
	}
	if err := sb.Commands.SendStdin(ctx, cat.Pid(), "line for cat\n"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	if err := sb.Commands.CloseStdin(ctx, cat.Pid()); err != nil {
		fmt.Printf("    CloseStdin is not available here: %v\n", err)
		fmt.Println("    `cat` keeps waiting for stdin: killing it instead")
		cat.Kill()
		cat.Disconnect()
	} else {
		res, werr, timedOut := waitBounded(cat, 15*time.Second)
		switch {
		case timedOut:
			fmt.Println("    FAIL: `cat` did not end within 15s after CloseStdin; killed it")
		case werr != nil:
			fmt.Printf("    Error: %v\n", werr)
		default:
			fmt.Printf("    `cat` ended on EOF, exit code %d, stdout: %s", res.ExitCode, res.Stdout)
		}
	}

	// [6] Send a signal other than SIGKILL to a running process.
	fmt.Println("\n[6] Sending SIGTERM to a running process (Commands.SendSignal)...")
	sleeper, err := sb.Commands.Start(ctx, "sleep 60", runtime.RunOpts{Tag: "signal-demo"})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	defer sleeper.Disconnect()
	if sent, err := sb.Commands.SendSignal(ctx, sleeper.Pid(), process.Signal_SIGNAL_SIGTERM); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Signal sent: %v\n", sent)
	}
	_, werr, timedOut := waitBounded(sleeper, 15*time.Second)
	switch {
	case timedOut:
		fmt.Println("    The process did not end within 15s: killed it")
	case werr != nil:
		var exitErr *runtime.CommandExitError
		if errors.As(werr, &exitErr) {
			fmt.Printf("    The process ended with exit code %d\n", exitErr.ExitCode)
		} else {
			fmt.Printf("    Error: %v\n", werr)
		}
	default:
		fmt.Println("    The process ended")
	}

	// [7] An input stream left idle ends at the default limit of 60s: a Send
	// after that reports the timeout. The SDK sends a keepalive every 50s
	// while a stream is idle. This step takes about 65s.
	fmt.Println("\n[7] Leaving an input stream idle past the default limit of 60s, then writing on it (about 65s)...")
	reader, err := sb.Commands.Start(ctx, "cat", runtime.RunOpts{Stdin: true, Tag: "idle-input-demo"})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	defer reader.Disconnect()
	idle := sb.Commands.StreamInput(ctx, reader.Pid()) // no Timeout: the default of 60s
	time.Sleep(65 * time.Second)
	if err := idle.Send([]byte("sent after the limit\n")); err != nil {
		fmt.Printf("    Send after the limit failed as expected: %v\n", err)
	} else {
		fmt.Println("    FAIL: Send after the limit did not fail")
	}
	if err := idle.Close(); err != nil {
		fmt.Printf("    Close reports the failure: %v\n", err)
	} else {
		fmt.Println("    FAIL: Close after the limit did not fail")
	}
	reader.Kill()

	// [8] Connect to a running command with output callbacks. Output produced
	// while nobody is connected is not replayed.
	fmt.Println("\n[8] Connecting to a running command with output callbacks (ConnectToProcess, ConnectOpts)...")
	ticker, err := sb.Commands.Start(ctx,
		`for i in 1 2 3; do echo "tick-$i"; echo "tock-$i" >&2; sleep 1; done`,
		runtime.RunOpts{Tag: "connect-demo"})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	ticker.Disconnect()
	if _, werr := ticker.Wait(); werr != nil {
		fmt.Printf("    Wait on the disconnected handle: %v\n", werr)
	} else {
		fmt.Println("    FAIL: Wait on the disconnected handle did not fail")
	}
	fmt.Printf("    IsCompleted of the disconnected handle: %v\n", ticker.IsCompleted())
	// Let the first pair pass while nobody is connected.
	time.Sleep(1500 * time.Millisecond)
	connected, err := sb.Commands.ConnectToProcess(ctx, ticker.Pid(), runtime.ConnectOpts{
		RequestTimeout: 10 * time.Second,
		Timeout:        30 * time.Second,
		OnStdout:       func(chunk string) { fmt.Printf("    [stdout] %s", chunk) },
		OnStderr:       func(chunk string) { fmt.Printf("    [stderr] %s", chunk) },
	})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	defer connected.Disconnect()
	cres, cwerr, ctimedOut := waitBounded(connected, 15*time.Second)
	switch {
	case ctimedOut:
		fmt.Println("    FAIL: the command did not end within 15s")
	case cwerr != nil:
		fmt.Printf("    Error: %v\n", cwerr)
	default:
		fmt.Printf("    Wait: exit %d, stdout: %s", cres.ExitCode, cres.Stdout)
		fmt.Printf("    IsCompleted: %v\n", connected.IsCompleted())
	}
	// Wait may be called again once the command ended.
	if again, werr := connected.Wait(); werr == nil && cres != nil && again.Stdout == cres.Stdout {
		fmt.Println("    A second Wait returns the same result")
	} else {
		fmt.Printf("    FAIL: the second Wait returned %v, %v\n", again, werr)
	}
}

// findProcessByTag returns the PID of the first running process carrying the
// tag, or 0 when there is none.
func findProcessByTag(ctx context.Context, commands *runtime.Commands, tag string) uint32 {
	processes, err := commands.List(ctx)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return 0
	}
	for _, p := range processes {
		if p.Tag == tag {
			return p.Pid
		}
	}
	return 0
}

// demonstrateWatchDir exercises Files.WatchDir: the changes of a directory
// are delivered to a callback until the watch ends — on Stop, on the time
// limit, or on a failed start.
func demonstrateWatchDir(ctx context.Context, sb *sandbox.Sandbox) {
	dir := fmt.Sprintf("/tmp/watch_%d", time.Now().UnixNano())
	if _, err := sb.Files.MakeDir(ctx, dir); err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}

	// [1] Watch the directory and its subdirectories.
	fmt.Printf("\n[1] Watching %s recursively (Files.WatchDir)...\n", dir)
	events := make(chan runtime.FilesystemEvent, 64)
	exited := make(chan error, 1)
	watch, err := sb.Files.WatchDir(ctx, dir, func(e runtime.FilesystemEvent) {
		events <- e
	}, runtime.WatchOpts{
		Recursive: true,
		// The limit on the watch. Zero applies the default of 60s, like
		// the official E2B SDK; a negative value leaves it unbounded.
		Timeout: 30 * time.Second,
		// OnExit is called once when the watch has ended.
		OnExit: func(err error) { exited <- err },
	})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	fmt.Println("    Watch started")

	// [2] Change files: the events reach the callback as the changes happen.
	fmt.Println("\n[2] Changing files in the watched directory...")
	changes := []struct {
		what string
		do   func() error
	}{
		{"create a.txt", func() error { _, err := sb.Files.WriteText(ctx, dir+"/a.txt", "a"); return err }},
		{"create sub", func() error { _, err := sb.Files.MakeDir(ctx, dir+"/sub"); return err }},
		{"create sub/b.txt", func() error { _, err := sb.Files.WriteText(ctx, dir+"/sub/b.txt", "b"); return err }},
		{"write a.txt", func() error { _, err := sb.Files.WriteText(ctx, dir+"/a.txt", "changed"); return err }},
		{"rename a.txt to renamed.txt", func() error {
			_, err := sb.Files.Rename(ctx, dir+"/a.txt", dir+"/renamed.txt")
			return err
		}},
		{"remove renamed.txt", func() error { return sb.Files.Remove(ctx, dir+"/renamed.txt") }},
	}
	for _, c := range changes {
		fmt.Printf("    %s\n", c.what)
		if err := c.do(); err != nil {
			fmt.Printf("    Error: %v\n", err)
		}
	}
	// Collect the events until none has arrived for 2s.
	seen := collectEvents(events)
	for e := range seen {
		fmt.Printf("    event: %s %s\n", e.Type, e.Name)
	}
	fmt.Printf("    %d different events received\n", len(seen))

	// [3] Stop the watch: OnExit is then called once, without an error.
	fmt.Println("\n[3] Stopping the watch (WatchHandle.Stop)...")
	watch.Stop()
	select {
	case err := <-exited:
		if err != nil {
			fmt.Printf("    The watch ended with an error: %v\n", err)
		} else {
			fmt.Println("    The watch ended cleanly")
		}
	case <-time.After(15 * time.Second):
		fmt.Println("    The watch did not end within 15s")
	}

	// [4] Remove the directory.
	fmt.Println("\n[4] Removing the watched directory...")
	if err := sb.Files.Remove(ctx, dir); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Println("    Directory removed")
	}

	dir2 := fmt.Sprintf("/tmp/watch-flat_%d", time.Now().UnixNano())
	if _, err := sb.Files.MakeDir(ctx, dir2); err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	defer sb.Files.Remove(ctx, dir2)

	// [5] Without Recursive, only the entries of the directory itself are
	// reported, not those of its subdirectories.
	fmt.Printf("\n[5] Watching %s without recursion (expect no event for sub/nested.txt)...\n", dir2)
	events2 := make(chan runtime.FilesystemEvent, 64)
	exited2 := make(chan error, 1)
	flat, err := sb.Files.WatchDir(ctx, dir2, func(e runtime.FilesystemEvent) {
		events2 <- e
	}, runtime.WatchOpts{
		Timeout: 30 * time.Second,
		OnExit:  func(err error) { exited2 <- err },
	})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	if _, err := sb.Files.MakeDir(ctx, dir2+"/sub"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	for _, path := range []string{dir2 + "/top.txt", dir2 + "/sub/nested.txt"} {
		if _, err := sb.Files.WriteText(ctx, path, "x"); err != nil {
			fmt.Printf("    Error: %v\n", err)
		}
	}
	seen2 := collectEvents(events2)
	nested := 0
	for e := range seen2 {
		if strings.Contains(e.Name, "nested.txt") {
			nested++
		}
	}
	for e := range seen2 {
		fmt.Printf("    event: %s %s\n", e.Type, e.Name)
	}
	fmt.Printf("    %d different events received, %d of them for sub/nested.txt (expect 0)\n", len(seen2), nested)
	flat.Stop()
	select {
	case err := <-exited2:
		if err != nil {
			fmt.Printf("    The watch ended with an error: %v\n", err)
		} else {
			fmt.Println("    The watch ended cleanly")
		}
	case <-time.After(15 * time.Second):
		fmt.Println("    The watch did not end within 15s")
	}

	// [6] A watch with a time limit ends by itself when the limit passes:
	// OnExit is called with the timeout error, without Stop being called.
	fmt.Println("\n[6] Watching with a 3s limit and without calling Stop (expect the watch to end on its limit)...")
	exited3 := make(chan error, 1)
	if _, err := sb.Files.WatchDir(ctx, dir2, func(runtime.FilesystemEvent) {}, runtime.WatchOpts{
		Timeout: 3 * time.Second,
		OnExit:  func(err error) { exited3 <- err },
	}); err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	if _, err := sb.Files.WriteText(ctx, dir2+"/during.txt", "x"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	started := time.Now()
	select {
	case err := <-exited3:
		if err != nil && strings.Contains(err.Error(), "WatchOpts.Timeout") {
			fmt.Printf("    The watch ended after %s on its limit: %v\n", time.Since(started).Round(time.Second), err)
		} else {
			fmt.Printf("    FAIL: the watch ended after %s with: %v\n", time.Since(started).Round(time.Second), err)
		}
	case <-time.After(15 * time.Second):
		fmt.Println("    FAIL: the watch did not end within 15s")
	}

	// [7] RequestTimeout bounds only the wait for the watch to start.
	fmt.Println("\n[7] Watching with RequestTimeout=1ms (expect an error naming WatchOpts.RequestTimeout)...")
	if _, err := sb.Files.WatchDir(ctx, dir2, func(runtime.FilesystemEvent) {}, runtime.WatchOpts{
		RequestTimeout: time.Millisecond,
	}); err != nil {
		if strings.Contains(err.Error(), "WatchOpts.RequestTimeout") {
			fmt.Printf("    The wait for the start was cut as expected: %v\n", err)
		} else {
			fmt.Printf("    Error: %v\n", err)
		}
	} else {
		fmt.Println("    The watch started within 1ms, so the limit was not hit")
	}
}

// collectEvents returns the different events received on events, after none
// has arrived for 2s.
func collectEvents(events <-chan runtime.FilesystemEvent) map[runtime.FilesystemEvent]bool {
	seen := map[runtime.FilesystemEvent]bool{}
	for {
		select {
		case e := <-events:
			seen[e] = true
		case <-time.After(2 * time.Second):
			return seen
		}
	}
}

// demonstrateSnapshots exercises the snapshot API: create a snapshot, list
// the snapshots of a sandbox, restore one by creating a sandbox from it and
// delete it — through the Sandbox, then through the sandbox API with the
// snapshots listed page by page. It returns the ID of the snapshot that was
// created, or "" when there is none.
func demonstrateSnapshots(ctx context.Context, sb *sandbox.Sandbox, api *sandbox.SandboxApi, configOpts []sandbox.ConnectionConfigOption) string {
	// A file written before the snapshot proves that the restored sandbox
	// has the sandbox's state at that moment.
	markerPath := "/tmp/snapshot-marker.txt"
	marker := fmt.Sprintf("snapshot-%d", time.Now().UnixNano())
	if _, err := sb.Files.WriteText(ctx, markerPath, marker); err != nil {
		fmt.Printf("    Error writing %s: %v\n", markerPath, err)
		return ""
	}

	// [1] Create a snapshot of the running sandbox.
	fmt.Println("\n[1] Creating a snapshot named \"e2b-example-snapshot\" (Sandbox.CreateSnapshot)...")
	snap, err := sb.CreateSnapshot(ctx, sandbox.CreateSnapshotOpts{Name: "e2b-example-snapshot"})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		sb.Files.Remove(ctx, markerPath)
		return ""
	}
	fmt.Printf("    Snapshot ID: %s\n", snap.SnapshotID)
	// Kruise Agents does not store the name of a snapshot: it answers with an
	// empty Names list, even though the request carried the name above. The
	// name is sent by the SDK; only the snapshot ID identifies a snapshot.
	fmt.Printf("    Names: %v\n", snap.Names)

	// [2] List the snapshots of this sandbox.
	fmt.Println("\n[2] Listing the snapshots of this sandbox (Sandbox.ListSnapshots)...")
	list, err := sb.ListSnapshots(ctx)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Snapshots: %d\n", len(list.Snapshots))
		for _, s := range list.Snapshots {
			fmt.Printf("      - ID: %s, Names: %v\n", s.SnapshotID, s.Names)
		}
	}

	// [3] Restore: create a sandbox with the snapshot ID as the template ID.
	// Whether the restored sandbox carries the files written before the
	// snapshot is a server-side setting: the sandbox controller passes the
	// snapshot ID to the runtime through a pod annotation only when it is
	// started with --checkpoint-id-annotation-key <key>. Without that flag the
	// restored sandbox starts from the template image and the marker file is
	// missing. The E2B API does not report the flag, so the SDK cannot check
	// it beforehand; the read below is the only signal.
	fmt.Println("\n[3] Restoring the snapshot (sandbox created with the snapshot ID as template)...")
	restored, err := sandbox.Create(ctx, snap.SnapshotID,
		sandbox.WithConfig(configOpts...),
		sandbox.WithTimeout(120),
	)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Restored sandbox: %s\n", restored.SandboxID())
		content, err := restored.Files.ReadText(ctx, markerPath)
		switch {
		case err != nil:
			fmt.Printf("    Error reading %s in the restored sandbox: %v\n", markerPath, err)
			fmt.Println("    Hint: when the file is missing, the server most likely does not restore the filesystem; check whether the sandbox controller runs with --checkpoint-id-annotation-key <key>")
		case strings.TrimSpace(content) == marker:
			fmt.Printf("    PASS: %s holds %q in the restored sandbox\n", markerPath, marker)
		default:
			fmt.Printf("    FAIL: %s holds %q in the restored sandbox, expected %q\n", markerPath, content, marker)
		}
		if _, err := restored.Kill(ctx); err != nil {
			fmt.Printf("    Error killing the restored sandbox: %v\n", err)
		} else {
			fmt.Println("    Restored sandbox destroyed")
		}
	}

	// [4] Delete the snapshot. Like in the official E2B SDK, deleting is an
	// operation of the sandbox API rather than of the sandbox.
	fmt.Println("\n[4] Deleting the snapshot (SandboxApi.DeleteSnapshot)...")
	if deleted, err := api.DeleteSnapshot(ctx, snap.SnapshotID); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Deleted: %v\n", deleted)
	}
	sb.Files.Remove(ctx, markerPath)

	// [5] The same operations on the sandbox API, which takes the sandbox ID
	// instead of working through the Sandbox.
	fmt.Println("\n[5] Creating an unnamed snapshot through the sandbox API (SandboxApi.CreateSnapshot)...")
	unnamed, err := api.CreateSnapshot(ctx, sb.SandboxID())
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return snap.SnapshotID
	}
	fmt.Printf("    Snapshot ID: %s\n", unnamed.SnapshotID)

	// [6] The snapshots of the sandbox, one per page.
	fmt.Println("\n[6] Listing the snapshots page by page, one per page (SandboxApi.ListSnapshots)...")
	total, pages := 0, 0
	for next := ""; pages < 20; {
		opts := sandbox.ListSnapshotsOpts{SandboxID: sb.SandboxID(), Limit: 1}
		if next != "" {
			opts.NextToken = next
		}
		page, err := api.ListSnapshots(ctx, opts)
		if err != nil {
			fmt.Printf("    Error on page %d: %v\n", pages+1, err)
			break
		}
		pages++
		total += len(page.Snapshots)
		fmt.Printf("    Page %d: %d snapshot(s)\n", pages, len(page.Snapshots))
		if page.NextToken == "" {
			break
		}
		next = page.NextToken
	}
	fmt.Printf("    %d snapshot(s) on %d page(s) (expect at least 1)\n", total, pages)

	// [7] Delete the unnamed snapshot.
	fmt.Println("\n[7] Deleting that snapshot (SandboxApi.DeleteSnapshot)...")
	if deleted, err := api.DeleteSnapshot(ctx, unnamed.SnapshotID); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Deleted: %v\n", deleted)
	}
	return snap.SnapshotID
}

// demonstrateTemplates exercises the template API: list the templates and
// get the details of one. Deleting is shown on the snapshot created by step
// 11: a snapshot is restored as a template, and deleting one uses the same
// endpoint.
func demonstrateTemplates(ctx context.Context, configOpts []sandbox.ConnectionConfigOption, templateID, snapshotID string) {
	templates := sandbox.NewTemplateApi(sandbox.NewConnectionConfig(configOpts...))

	// [1] List the templates.
	fmt.Println("\n[1] Listing templates (TemplateApi.List)...")
	list, err := templates.List(ctx)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	fmt.Printf("    Templates: %d\n", len(list))
	for i, t := range list {
		if i == 5 {
			fmt.Printf("      ... and %d more\n", len(list)-5)
			break
		}
		fmt.Printf("      - ID: %s, Build: %s, Status: %s, CPU: %d, Memory: %d MB\n",
			t.TemplateID, t.BuildID, t.BuildStatus, t.CpuCount, t.MemoryMB)
	}

	// [2] Get the details of the template this sandbox was created from.
	fmt.Printf("\n[2] Getting the details of template %q (TemplateApi.GetInfo)...\n", templateID)
	info, err := templates.GetInfo(ctx, templateID)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Public: %v, Names: %v, Builds: %d, Spawned %d times\n",
			info.Public, info.Names, len(info.Builds), info.SpawnCount)
	}

	// [3] Delete a template. The snapshot of step 11 is deleted again, so
	// that no template in use is removed: Kruise Agents answers the deletion
	// of a template that does not exist with success, so deleted is true
	// there; the official E2B reports it as false.
	fmt.Println("\n[3] Deleting a template (TemplateApi.Delete)...")
	if snapshotID == "" {
		fmt.Println("    Skipped: step 11 created no snapshot")
		return
	}
	deleted, err := templates.Delete(ctx, snapshotID)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Deleted %s: %v\n", snapshotID, deleted)
	}
}

// demonstrateNetworkUpdate replaces the egress configuration of the sandbox.
func demonstrateNetworkUpdate(ctx context.Context, sb *sandbox.Sandbox) {
	// [1] Replace the egress configuration as a whole: the fields that are not
	// given are cleared, so the allow list of the creation is gone after the
	// call. allowOut and denyOut apply to every sandbox; allowInternetAccess
	// only to a sandbox created with the network-policy annotation (see
	// "Differences with the official E2B SDK on Kruise Agents" in
	// e2b/README.md). A sandbox that cannot be updated answers 409.
	fmt.Println("\n[1] Denying a destination range (Sandbox.UpdateNetwork)...")
	err := sb.UpdateNetwork(ctx, sandbox.SandboxNetworkUpdate{
		DenyOut: []string{"203.0.113.0/24"},
	})
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	fmt.Println("    Network updated: the egress configuration was replaced")
}

// demonstrateCodeInterpreter executes Python code in the sandbox via the
// code-interpreter service (routed to port 49999 automatically based on the
// configured Protocol).
func demonstrateCodeInterpreter(ctx context.Context, sb *sandbox.Sandbox) {
	exec, err := sb.CodeInterpreter.RunCode(ctx, "import math\nmath.sqrt(16)")
	if err != nil {
		fmt.Printf("Error running code: %v\n", err)
		return
	}
	fmt.Printf("Main result: %s\n", exec.Text())
	fmt.Printf("Stdout: %v\n", exec.Logs.Stdout)

	// Streaming callbacks fire in real time while the aggregated
	// Execution is still returned.
	exec, err = sb.CodeInterpreter.RunCode(ctx, "for i in range(3):\n    print(f'line {i}')", runtime.RunCodeOpts{
		OnStdout: func(e runtime.StdoutEvent) { fmt.Printf("  [stdout] %s", e.Text) },
	})
	if err != nil {
		fmt.Printf("Error running streaming code: %v\n", err)
		return
	}
	fmt.Printf("Streamed %d stdout chunks\n", len(exec.Logs.Stdout))
}

// listSandboxes lists all running sandboxes.
func listSandboxes(ctx context.Context, api *sandbox.SandboxApi) {
	result, err := api.List(ctx)
	if err != nil {
		fmt.Printf("Error listing sandboxes: %v\n", err)
		return
	}
	fmt.Printf("Total sandboxes: %d\n", len(result.Sandboxes))
	for _, s := range result.Sandboxes {
		fmt.Printf("  - ID: %s, Template: %s, State: %s\n", s.SandboxID, s.TemplateID, s.State)
	}
	if result.NextToken != "" {
		fmt.Printf("  Next page token: %s\n", result.NextToken)
	}
}

// listSandboxesWithPagination demonstrates paginated listing of all sandboxes.
// Example: List all 6 sandboxes with 2 per page.
func listSandboxesWithPagination(ctx context.Context, api *sandbox.SandboxApi) {
	var allSandboxes []sandbox.SandboxInfo
	pageSize := int32(2)
	nextToken := ""
	page := 1

	fmt.Println("\n--- Listing all sandboxes with pagination ---")
	for {
		opts := sandbox.ListSandboxOpts{
			Limit: pageSize,
		}
		if nextToken != "" {
			opts.NextToken = nextToken
		}

		result, err := api.List(ctx, opts)
		if err != nil {
			fmt.Printf("Error listing sandboxes on page %d: %v\n", page, err)
			return
		}

		fmt.Printf("Page %d: fetched %d sandboxes\n", page, len(result.Sandboxes))
		allSandboxes = append(allSandboxes, result.Sandboxes...)

		// Check if there are more pages
		if result.NextToken == "" {
			break
		}
		nextToken = result.NextToken
		page++
	}

	fmt.Printf("\nTotal sandboxes fetched: %d\n", len(allSandboxes))
	for i, s := range allSandboxes {
		fmt.Printf("  %d. ID: %s, Template: %s, State: %s\n", i+1, s.SandboxID, s.TemplateID, s.State)
	}
}

// showSandboxInfo prints detailed information about the sandbox.
func showSandboxInfo(ctx context.Context, sb *sandbox.Sandbox) {
	info, err := sb.GetInfo(ctx)
	if err != nil {
		fmt.Printf("Error getting info: %v\n", err)
		return
	}
	fmt.Printf("SandboxID:  %s\n", info.SandboxID)
	fmt.Printf("TemplateID: %s\n", info.TemplateID)
	fmt.Printf("State:      %s\n", info.State)
	fmt.Printf("CPU:        %d cores\n", info.CpuCount)
	fmt.Printf("Memory:     %d MB\n", info.MemoryMB)
	fmt.Printf("Disk:       %d MB\n", info.DiskSizeMB)
	fmt.Printf("Metadata:   %v\n", info.Metadata)
	fmt.Printf("Envd:       %s\n", sb.EnvdVersion())
}

// demonstrateCommandOperations exercises the Commands API surface.
func demonstrateCommandOperations(ctx context.Context, commands *runtime.Commands) {
	// 1. Run a simple foreground command.
	fmt.Println("\n[1] Running 'pwd'...")
	if result, err := commands.Run(ctx, "pwd"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Exit: %d, Stdout: %s", result.ExitCode, result.Stdout)
	}

	// 2. Run a command with custom envs and cwd.
	fmt.Println("\n[2] Running with env vars and cwd...")
	if result, err := commands.Run(ctx, "echo $TEST_VAR && pwd", runtime.RunOpts{
		Cwd:  "/tmp",
		Envs: map[string]string{"TEST_VAR": "hello-from-go-sdk"},
	}); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Exit: %d, Stdout: %s", result.ExitCode, result.Stdout)
	}

	// 3. List current processes.
	fmt.Println("\n[3] Listing current processes...")
	listProcesses(ctx, commands)

	// 4. Start a long-running background process.
	fmt.Println("\n[4] Starting background process: sleep 60...")
	handle, err := commands.Start(ctx, "sleep 60")
	if err != nil {
		fmt.Printf("    Error starting background process: %v\n", err)
		return
	}
	pid := handle.Pid()
	fmt.Printf("    Started background process with PID: %d\n", pid)
	time.Sleep(time.Second)

	// 5. Verify the process appears in the list.
	fmt.Println("\n[5] Listing processes again (should include new one)...")
	listProcesses(ctx, commands)

	// 6. Try sending input (expected to be a no-op for `sleep`).
	fmt.Println("\n[6] Sending stdin to background process...")
	if err := commands.SendStdin(ctx, pid, "sample input\n"); err != nil {
		fmt.Printf("    Send stdin failed (expected for non-interactive process): %v\n", err)
	} else {
		fmt.Printf("    Sent input to PID: %d\n", pid)
	}

	// 7. Kill the background process.
	fmt.Println("\n[7] Killing background process...")
	if killed, err := commands.Kill(ctx, pid); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Kill PID %d: %v\n", pid, killed)
	}

	// 8. Verify the process is gone.
	time.Sleep(time.Second)
	fmt.Println("\n[8] Verifying process termination...")
	if running := isProcessRunning(ctx, commands, pid); running {
		fmt.Printf("    Warning: Process %d still running\n", pid)
	} else {
		fmt.Printf("    Verified: Process %d is no longer running\n", pid)
	}
}

// listProcesses prints the currently running processes.
func listProcesses(ctx context.Context, commands *runtime.Commands) {
	processes, err := commands.List(ctx)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	fmt.Printf("    Running processes: %d\n", len(processes))
	for _, p := range processes {
		fmt.Printf("      - PID: %d, Cmd: %s, Cwd: %s\n", p.Pid, p.Cmd, p.Cwd)
	}
}

// isProcessRunning checks whether a process with the given PID is in the list.
func isProcessRunning(ctx context.Context, commands *runtime.Commands, pid uint32) bool {
	processes, err := commands.List(ctx)
	if err != nil {
		return false
	}
	for _, p := range processes {
		if p.Pid == pid {
			return true
		}
	}
	return false
}

// demonstrateFileOperations exercises the official envd Filesystem gRPC API
// (Stat / MakeDir / Move / ListDir / Remove). File content read/write is not
// part of the protobuf contract, so it is intentionally not demonstrated here.
func demonstrateFileOperations(ctx context.Context, files *runtime.Filesystem) {
	testDir := fmt.Sprintf("/tmp/test_%d", time.Now().UnixNano())
	subDir := testDir + "/subdir"
	renamedDir := testDir + "/renamed_subdir"

	// 1. Create a test directory.
	fmt.Printf("\n[1] Creating directory: %s\n", testDir)
	if created, err := files.MakeDir(ctx, testDir); err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	} else {
		fmt.Printf("    Directory created: %v\n", created)
	}

	// 2. Check existence.
	fmt.Printf("\n[2] Checking directory exists: %s\n", testDir)
	if exists, err := files.Exists(ctx, testDir); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Exists: %v\n", exists)
	}

	// 3. Get directory info.
	fmt.Printf("\n[3] Getting info: %s\n", testDir)
	if info, err := files.GetInfo(ctx, testDir); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Name: %s, Type: %s, Size: %d\n", info.Name, info.Type, info.Size)
	}

	// 4. Create a subdirectory and list parent.
	fmt.Printf("\n[4] Creating subdirectory: %s\n", subDir)
	if _, err := files.MakeDir(ctx, subDir); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	listEntries(ctx, files, testDir)

	// 5. Rename the subdirectory.
	fmt.Printf("\n[5] Renaming %s -> %s\n", subDir, renamedDir)
	if _, err := files.Rename(ctx, subDir, renamedDir); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Println("    Rename successful")
	}
	listEntries(ctx, files, testDir)

	// 6. Remove the test directory recursively.
	fmt.Printf("\n[6] Removing directory: %s\n", testDir)
	if err := files.Remove(ctx, testDir); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Println("    Directory removed")
	}

	// 7. Verify removal.
	fmt.Printf("\n[7] Verifying removal: %s\n", testDir)
	if exists, err := files.Exists(ctx, testDir); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Exists after removal: %v\n", exists)
	}
}

// listEntries lists the entries in a directory.
func listEntries(ctx context.Context, files *runtime.Filesystem, path string) {
	entries, err := files.List(ctx, path)
	if err != nil {
		fmt.Printf("    Error listing %s: %v\n", path, err)
		return
	}
	fmt.Printf("    Entries in %s: %d\n", path, len(entries))
	for _, e := range entries {
		fmt.Printf("      - %s %s (size: %d)\n", e.Type, e.Name, e.Size)
	}
}

// cleanup kills the sandbox at the end of execution.
func cleanup(ctx context.Context, sb *sandbox.Sandbox) {
	fmt.Println("\n--- Cleaning up ---")
	killed, err := sb.Kill(ctx)
	if err != nil {
		fmt.Printf("Failed to kill sandbox: %v\n", err)
		return
	}
	fmt.Printf("Sandbox %s killed: %v\n", sb.SandboxID(), killed)
}
