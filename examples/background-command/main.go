// Background command usage example for the Go e2b + runtime SDK, following
// the official E2B background command contract (commands.run(background=True)).
//
// One binary, two phases, two separate client processes:
//
//	./background-command -phase start      # client process 1
//	./background-command -phase reconnect  # client process 2 (any later time)
//	./background-command -phase reconnect -kill  # same, but kill the process instead of waiting
//
// The full lifecycle demonstrated (the official E2B semantics), numbered as
// the [1]..[7] steps printed at runtime — the start phase (client process 1)
// covers [1]–[3], the reconnect phase (client process 2) covers [4]–[7]:
//
//		[1] background start → [2] immediate return → [3] disconnect →
//		[4] reconnect from a new process → [5] wait → [6] read the result
//		file → [7] kill
//
//	  - Start: Commands.Start returns a handle as soon as envd confirms the
//	    start event (the process is running in the sandbox); it does NOT wait
//	    for the command to finish. RunOpts.Timeout=0 disables the command
//	    timeout — the equivalent of the official timeout=0 (the official SDK
//	    defaults to 60s; this SDK keeps unset/zero unbounded).
//	  - Detach: CommandHandle.Disconnect() drops the output subscription
//	    without killing the process; the client process may then exit.
//	  - Reconnect: a NEW client process attaches with e2b.Connect(sandboxID)
//	    + Commands.ConnectToProcess(pid) and Wait()s for completion.
//	    Streaming stdout/stderr is delivered only to the connection that
//	    started the command — a reconnect receives no historical output — so
//	    this example redirects the job's output to a file and reads it back
//	    with Files.Read after the command finishes.
//	  - Kill: with -kill, the reconnected handle kills the process early
//	    (CommandHandle.Kill, SIGKILL); Wait then reports the non-zero exit
//	    code (envd reports -1 for a SIGKILL — the raw Unix status, not the
//	    shell-style 137) as a *CommandExitError carrying the result.
//	  - Cleanup: the process ends on its own (or via kill); the sandbox is
//	    killed explicitly at the end of the reconnect phase.
//
// Command timeout vs sandbox lifetime — two different clocks:
//
//   - RunOpts.Timeout (data plane) bounds the command's output stream only;
//     when it fires the stream fails while the process keeps running.
//   - The sandbox lifetime (control plane, set at creation via
//     sandbox.WithTimeout, 600s here) bounds everything: when the sandbox
//     expires it is destroyed and the background process dies with it.
//     Run the reconnect phase within that window.
//
// The sandboxID + pid pair must be persisted OUTSIDE the client process
// (a file here; a DB in real deployments) — without it a new process cannot
// reconnect. This example writes background-state.json in the working
// directory.
//
// Environment variables (defaults in parentheses) so a prebuilt binary can
// be pointed at any environment without recompiling:
//
//	E2B_API_KEY     -> apiKey   (your-apiKey)
//	E2B_DOMAIN      -> domain   (your.domain.com)
//	E2B_TEMPLATE    -> template (code-interpreter)
//	E2B_PROTOCOL    -> protocol (private; native for subdomain routing)
//	E2B_SCHEME      -> scheme   (derived: https when SSL_CERT_FILE is set, else http)
//	SSL_CERT_FILE   -> CA bundle trusted for https (PEM)
//	BG_STATE_FILE   -> state file path (background-state.json)
//	BG_RESULT_FILE  -> result file path inside the sandbox (/tmp/bg-result.txt)
//	BG_JOB_SECONDS  -> how long the background job sleeps (60)
//	BG_READ_USER    -> user for the result-file read (empty: no username
//	                   is sent and envd's default user applies; set a
//	                   specific user when that default cannot access the
//	                   file, e.g. root)
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	sandbox "github.com/openkruise/agents-api/e2b"
	"github.com/openkruise/agents-api/runtime"
)

const (
	defaultAPIKey   = "your-apiKey"
	defaultDomain   = "your.domain.com"
	defaultTemplate = "code-interpreter"
	defaultStateFmt = "background-state.json"
	defaultResultFn = "/tmp/bg-result.txt"

	// sandboxLifetime is the control-plane sandbox timeout (seconds). It is
	// deliberately generous: the reconnect phase must run inside it.
	sandboxLifetime = 600

	// marker is embedded in the job command so the process stays
	// recognizable in List output (Cmd/Args); listAndReport itself matches
	// by Pid.
	marker = "background-command-demo"
)

// envOr returns the value of the environment variable key, or fallback when
// unset or empty.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); "" != v {
		return v
	}
	return fallback
}

// state is the persisted reconnection handle: everything a NEW client
// process needs to attach to the background command. It must outlive the
// process that started the command.
type state struct {
	SandboxID  string `json:"sandboxID"`
	Pid        uint32 `json:"pid"`
	ResultFile string `json:"resultFile"`
}

func main() {
	phase := flag.String("phase", "", "phase to run: start | reconnect")
	killEarly := flag.Bool("kill", false,
		"reconnect phase: kill the reconnected process via CommandHandle.Kill instead of waiting for natural completion")
	flag.Parse()

	switch *phase {
	case "start":
		os.Exit(runStart())
	case "reconnect":
		os.Exit(runReconnect(*killEarly))
	default:
		fmt.Fprintln(os.Stderr, "usage: background-command -phase start|reconnect [-kill]")
		flag.Usage()
		os.Exit(2)
	}
}

// buildConfig assembles the shared connection options for both phases. The
// start and reconnect phases run in different processes, so the same
// environment must be present for both.
func buildConfig() []sandbox.ConnectionConfigOption {
	apiKey := envOr("E2B_API_KEY", defaultAPIKey)
	domain := envOr("E2B_DOMAIN", defaultDomain)

	// Default to the private path-gateway routing ({domain}/kruise/...);
	// set E2B_PROTOCOL=native for subdomain-based routing.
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
		configOpts = append(configOpts, sandbox.WithHTTPClient(&http.Client{
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}},
		}))
	}
	return configOpts
}

// runStart is the first client process: create the sandbox, start the
// background job, persist the reconnection state, detach, and exit. The
// command keeps running inside the sandbox after this process is gone.
func runStart() int {
	ctx := context.Background()
	template := envOr("E2B_TEMPLATE", defaultTemplate)
	stateFile := envOr("BG_STATE_FILE", defaultStateFmt)
	resultFile := envOr("BG_RESULT_FILE", defaultResultFn)
	jobSeconds := 60
	if v := envOr("BG_JOB_SECONDS", ""); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
			jobSeconds = n
		}
	}

	fmt.Println("========== Background command example: phase start ==========")

	// The sandbox lifetime (control plane) is a different clock than the
	// command timeout: the sandbox — and with it the background process —
	// is destroyed when this expires, no matter what RunOpts.Timeout says.
	sb, err := sandbox.Create(ctx, template,
		sandbox.WithConfig(buildConfig()...),
		sandbox.WithTimeout(sandboxLifetime),
	)
	if err != nil {
		fmt.Printf("Failed to create sandbox: %v\n", err)
		return 1
	}
	fmt.Printf("Sandbox created: %s (lifetime %ds)\n", sb.SandboxID(), sandboxLifetime)

	// Informational probe (not part of the [1]–[7] chain): which user does
	// envd run commands as when no user is passed? The job below runs as this
	// user and owns the result file, while a Files.Read without an explicit
	// user runs as envd's default user — printing both makes any user
	// mismatch (401 unknown user / permission denied) obvious.
	if res, err := sb.Commands.Run(ctx, "id"); err == nil {
		fmt.Printf("Commands execute as: %s\n", strings.TrimSpace(res.Stdout))
	} else {
		fmt.Printf("User probe failed (informational only): %v\n", err)
	}

	// The job sleeps, then writes its result to a file. The redirect is the
	// key pattern for background commands: streaming output is delivered
	// only to the connection that STARTED the command, so anything a later
	// reconnect needs must go to a file (read back via Files.Read).
	jobCmd := fmt.Sprintf("sleep %d; echo done $(date +%%s) > %s 2>&1 # %s",
		jobSeconds, resultFile, marker)

	// [1] Background start. Start = the official run(background=True): returns
	// as soon as envd confirms the start event, without waiting for the
	// command to finish. Timeout=0 disables the command timeout (official
	// timeout=0; unset and zero are both unbounded here, while the official
	// SDK defaults to 60s).
	fmt.Println("\n[1] background start (Start, the official run(background=True))...")
	started := time.Now()
	handle, err := sb.Commands.Start(ctx, jobCmd, runtime.RunOpts{Timeout: 0})
	if err != nil {
		fmt.Printf("    FAIL: %v\n", err)
		killSandbox(ctx, sb)
		return 1
	}
	pid := handle.Pid()
	fmt.Printf("    pid=%d (sleeps %ds, result -> %s)\n", pid, jobSeconds, resultFile)

	// [2] Immediate return: Start came back in milliseconds while the command
	// itself runs for jobSeconds — proof that Start does not wait. The
	// reconnection state must be persisted now: without sandboxID + pid, no
	// new client process can ever attach to this command again.
	fmt.Println("\n[2] immediate return (Start does not wait for completion)...")
	fmt.Printf("    Start returned in %s\n", time.Since(started))
	st := state{SandboxID: sb.SandboxID(), Pid: pid, ResultFile: resultFile}
	if err := writeState(stateFile, st); err != nil {
		fmt.Printf("    FAIL: %v\n", err)
		killSandbox(ctx, sb)
		return 1
	}
	fmt.Printf("    State persisted to %s (sandboxID + pid)\n", stateFile)

	// [3] Disconnect: drop the output subscription WITHOUT killing the
	// process; this client process may exit right after.
	fmt.Println("\n[3] disconnect (drop the subscription, keep the process running)...")
	handle.Disconnect()

	// Informational: the process is still alive in the sandbox.
	listAndReport(ctx, sb, pid)

	fmt.Printf("\nClient process exiting; the command keeps running in the sandbox.\n"+
		"Run the reconnect phase within the sandbox lifetime (%ds):\n"+
		"  background-command -phase reconnect\n", sandboxLifetime)
	return 0
}

// runReconnect is the second client process: attach to the background
// command from the persisted state, wait for it to finish (or kill it early
// with -kill), read the result file, and clean up.
func runReconnect(killEarly bool) int {
	ctx := context.Background()
	stateFile := envOr("BG_STATE_FILE", defaultStateFmt)

	fmt.Println("========== Background command example: phase reconnect ==========")

	st, err := readState(stateFile)
	if err != nil {
		fmt.Printf("Failed to read state file %s: %v\n", stateFile, err)
		return 1
	}

	// [4] Reconnect from a NEW client process: re-attach the sandbox with
	// e2b.Connect(sandboxID) (resumes it if paused), then subscribe to the
	// running command by pid via ConnectToProcess.
	fmt.Println("\n[4] reconnect from a new process (e2b.Connect + ConnectToProcess)...")
	fmt.Printf("    sandboxID=%s, pid=%d (from %s)\n", st.SandboxID, st.Pid, stateFile)
	sb, err := sandbox.Connect(ctx, st.SandboxID, sandbox.WithConfig(buildConfig()...))
	if err != nil {
		fmt.Printf("    FAIL: %v\n", err)
		return 1
	}

	handle, err := sb.Commands.ConnectToProcess(ctx, st.Pid)
	if err != nil {
		fmt.Printf("    FAIL: %v\n", err)
		killSandbox(ctx, sb)
		return 1
	}
	fmt.Printf("    attached to pid %d from a brand-new client process\n", st.Pid)

	// [5] Wait for the command to end. Output produced BEFORE this connect is
	// not replayed (streaming goes only to the starting connection), so the
	// result is read from the file in [6], not from res.Stdout: output the
	// job produces from now on would arrive through ConnectOpts.OnStdout /
	// OnStderr and in res.Stdout.
	// With -kill the reconnected handle kills the process first — kill is an
	// explicit, connection-independent operation, so the handle that just
	// attached can terminate a process started by a different connection.
	if killEarly {
		fmt.Println("\n[5] wait (with -kill: kill the process first, then wait for the end event)...")
		fmt.Println("    killing the process via CommandHandle.Kill() (SIGKILL)...")
		if handle.Kill() {
			fmt.Println("    kill signal sent")
		} else {
			fmt.Println("    kill returned false — the process had already completed")
		}
	} else {
		fmt.Println("\n[5] wait for the command to finish (Wait)...")
	}
	res, err := handle.Wait()
	if err != nil {
		// A non-zero exit surfaces as *CommandExitError with the full result
		// attached. The expected case here is the -kill path: envd reports
		// exit code -1 for a SIGKILL (the raw Unix status, not the
		// shell-style 137).
		var exitErr *runtime.CommandExitError
		if errors.As(err, &exitErr) {
			fmt.Printf("    exit code %d (envd reports -1 for a SIGKILL)\n", exitErr.ExitCode)
			fmt.Printf("    stdout: %q, stderr: %q\n", exitErr.Stdout, exitErr.Stderr)
		} else {
			fmt.Printf("    FAIL: %v\n", err)
			killSandbox(ctx, sb)
			return 1
		}
	} else {
		fmt.Printf("    exit code %d\n", res.ExitCode)
		fmt.Printf("    stdout seen after reconnect: %q (empty here: the job's output went to a file at start time)\n",
			res.Stdout)
	}
	// Resource release note: Wait's return already released the output stream
	// — both Wait paths close the stream and cancel its child context on
	// completion AND on error, so no explicit Disconnect is needed after
	// Wait. Disconnect is only for stopping the subscription before the
	// command ends (see [3]); killing the sandbox in [7] is the remaining
	// cleanup.

	// [6] Read the result file: the job redirected its output to a file at
	// start time; read it back now. Skipped with -kill — the process was
	// killed before it could write the file.
	if killEarly {
		fmt.Println("\n[6] read the result file (skipped: killed before writing it)...")
		fmt.Printf("    %s was never written\n", st.ResultFile)
	} else {
		fmt.Printf("\n[6] read the result file (Files.Read)...\n")
		// The read runs as the given user (username query param to envd).
		// Without an explicit user no username is sent — envd runs the read
		// as its configured default user; pass BG_READ_USER when that
		// default cannot access the file (ownership or permissions).
		readUser := envOr("BG_READ_USER", "")
		var content []byte
		if readUser != "" {
			fmt.Printf("    reading as user %q\n", readUser)
			content, err = sb.Files.Read(ctx, st.ResultFile, readUser)
		} else {
			// No BG_READ_USER: no username param is sent; envd's default
			// user runs the read (official E2B semantics).
			fmt.Printf("    reading as envd's default user (no username sent; override with BG_READ_USER)\n")
			content, err = sb.Files.Read(ctx, st.ResultFile)
		}
		if err != nil {
			fmt.Printf("    FAIL: %v\n", err)
			fmt.Printf("    hint: rerun with BG_READ_USER=<a user that exists in the sandbox image, e.g. root> if the default user cannot read the file\n")
			killSandbox(ctx, sb)
			return 1
		}
		fmt.Printf("    %s: %s", st.ResultFile, content)
	}

	// [7] Kill (explicit cleanup): the background process has ended (on its
	// own in [5], or via the -kill path); the sandbox is still alive and must
	// be killed explicitly.
	fmt.Println("\n[7] kill (explicit cleanup: destroy the sandbox)...")
	killSandbox(ctx, sb)
	fmt.Println("    Sandbox destroyed. Example completed.")
	return 0
}

// writeState persists the reconnection handle as JSON.
func writeState(path string, st state) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// readState loads the persisted reconnection handle.
func readState(path string) (state, error) {
	var st state
	data, err := os.ReadFile(path)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, err
	}
	return st, nil
}

// listAndReport lists the sandbox processes and reports whether pid is among
// them — evidence that the command survived the client's Disconnect.
func listAndReport(ctx context.Context, sb *sandbox.Sandbox, pid uint32) {
	processes, err := sb.Commands.List(ctx)
	if err != nil {
		fmt.Printf("    List failed (informational only): %v\n", err)
		return
	}
	for _, p := range processes {
		if p.Pid == pid {
			fmt.Printf("    process %d still running in the sandbox (List)\n", pid)
			return
		}
	}
	fmt.Printf("    process %d not found in List (it may have already finished)\n", pid)
}

// killSandbox destroys the sandbox, reporting (not failing) on error: it is
// a best-effort cleanup at the end of a phase.
func killSandbox(ctx context.Context, sb *sandbox.Sandbox) {
	if _, err := sb.Kill(ctx); err != nil {
		fmt.Printf("Failed to kill sandbox (it will expire on its own): %v\n", err)
	}
}
