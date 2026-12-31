# Runtime Go SDK (Runtime Client)

## Installation

Add the `agents-api` dependency to your `go.mod`: [View Releases](https://github.com/openkruise/agents-api/releases)

```
require github.com/openkruise/agents-api <tag>
```

| Package     | Import Path                                | Description                                                                              |
|-------------|--------------------------------------------|------------------------------------------------------------------------------------------|
| **runtime** | `github.com/openkruise/agents-api/runtime` | **Runtime Client**: Directly operate the envd service inside a running sandbox container |

---

## Package Structure

```
runtime/
├── client.go                     #   Client struct: New / NewWithConfig
├── k8s.go                        #   NewFromK8s: auto-resolve sandboxID and runtimeToken from K8s
├── config.go                     #   Config & Options: Domain / Scheme / RuntimeToken / ...
├── commands.go                   #   Commands: Run / Start / List / Kill / SendSignal / SendStdin / CloseStdin / StreamInput / ConnectToProcess
├── command_handle.go             #   CommandHandle: Wait / IsCompleted / Disconnect / Kill
├── input_handle.go               #   CommandInputHandle: the ordered input stream opened by StreamInput (Send / Close)
├── pty.go                        #   Pty: Create / Connect / SendInput / StreamInput / Resize / Kill
├── filesystem.go                 #   Filesystem: List / Exists / GetInfo / MakeDir / Rename / Remove / Read / Write
├── watch.go                      #   Filesystem.WatchDir: directory change events (WatchHandle / WatchOpts)
├── codeinterpreter.go            #   CodeInterpreter: RunCode / RunCodeStreaming / CreateContext / RemoveContext / ListContexts
├── codeinterpreter_types.go      #   Code Interpreter types: Execution / Result / Logs / Context / events
└── envd/                         #   protobuf generated code
    ├── process/                  #   envd Process gRPC
    │   ├── process.pb.go
    │   └── processconnect/
    └── filesystem/               #   envd Filesystem gRPC
        ├── filesystem.pb.go
        └── filesystemconnect/
```

---

## Quick Start

When running in-cluster or with kubeconfig access, use `NewFromK8s` to automatically resolve `sandboxID` and
`runtimeToken` from the Sandbox CR:

```go
package main

import (
	"context"
	"fmt"

	"github.com/openkruise/agents-api/runtime"
)

func main() {
	ctx := context.Background()

	// domain is the sandbox gateway address.
	// In-cluster: use K8s Service DNS, e.g. "sandbox-gateway.sandbox-system.svc:7788"
	// Local dev: use port-forward address, e.g. "127.0.0.1:7788"
	domain := "sandbox-gateway.sandbox-system.svc:7788"
	namespace := "default"
	sandboxName := "your-sandbox-name"
	c, err := runtime.NewFromK8s(ctx, namespace, sandboxName,
		runtime.WithDomain(domain),
	)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}

	fmt.Printf("Runtime URL: %s\n", c.RuntimeURL())

	res, _ := c.Commands.Run(ctx, "uname -a")
	fmt.Println(res.Stdout)
}
```

**Key Notes:**

- `NewFromK8s` queries the Sandbox CR and extracts `runtimeToken` from annotation
  `agents.kruise.io/runtime-access-token`
- `sandboxID` format is `namespace--name` (double-dash separator)
- kubeconfig resolution order: `KUBECONFIG` env var → `~/.kube/config` → in-cluster config

Full
example: [Runtime Client Example](https://github.com/openkruise/agents-api/blob/master/runtime/examples/runtime-example/main.go)

---

## Connection Configuration

The runtime client **does not involve Protocol** — only `Scheme` + `Domain` are needed to determine the envd address (
`<scheme>://<domain>`).

### Option List

| Option                                | Description                                    |
|---------------------------------------|------------------------------------------------|
| `WithDomain(domain string)`           | envd domain, defaults to `your.domain.com`     |
| `WithScheme(scheme string)`           | URL scheme, defaults to `http`                 |
| `WithRuntimeToken(token string)`      | Runtime token, sent as `X-Access-Token` header |
| `WithRuntimePort(port int)`           | Runtime port, defaults to `49983`              |
| `WithCodeInterpreterPort(port int)`   | Code interpreter port, defaults to `49999`     |
| `WithAPIKey(apiKey string)`           | Optional API Key                               |
| `WithAuthHeader(header string)`       | Override default Authorization header          |
| `WithSandboxBaseURL(url string)`      | Completely override URL assembly               |
| `WithCodeInterpreterBaseURL(url string)` | Override code interpreter base URL (E2B NATIVE/PRIVATE embed the port in the URL) |
| `WithHeader(key, value string)`       | Add a single custom header                     |
| `WithHeaders(headers map)`            | Merge multiple custom headers                  |
| `WithRequestTimeout(d time.Duration)` | Timeout for single requests (list/kill/sendInput); also limits how long Start/ConnectToProcess wait for a command to start. Default 60s. 0 disables single-request timeouts — the wait for a command to start then still falls back to the 60s default |
| `WithConfig(cfg *Config)`             | Pass a pre-built Config to replace defaults    |

---

## Command Execution (Commands)

Operate in-container processes via `c.Commands`. Uses the envd `Process` gRPC service under the hood.

### Methods

| Method                                                      | Description                                                                 |
|-------------------------------------------------------------|-----------------------------------------------------------------------------|
| `Run(ctx, cmd, opts...) (*CommandResult, error)`            | **Foreground**: run and wait for completion, returns stdout/stderr/exitCode |
| `Start(ctx, cmd, opts...) (*CommandHandle, error)`          | **Background**: returns a handle; the output callbacks run without `Wait`  |
| `List(ctx) ([]ProcessInfo, error)`                          | List all running processes                                                  |
| `Kill(ctx, pid uint32) (bool, error)`                       | Send SIGKILL to PID; returns `false, nil` if not found                      |
| `SendSignal(ctx, pid uint32, signal process.Signal) (bool, error)` | Send a signal to PID (`process.Signal_SIGNAL_SIGTERM`, ...); returns `false, nil` if not found |
| `SendStdin(ctx, pid uint32, data string) error`             | Write data to a process's stdin (one request per call)                     |
| `CloseStdin(ctx, pid uint32) error`                          | Close the process's stdin, signalling EOF. Requires envd support (see Differences below) |
| `StreamInput(ctx, pid uint32, opts ...StreamInputOpts) *CommandInputHandle` | Open an ordered input stream to a process's stdin and start feeding it     |
| `ConnectToProcess(ctx, pid uint32, opts ...ConnectOpts) (*CommandHandle, error)` | Reconnect to a running process, subscribe to output (per-call options) |

### `RunOpts` Fields

```go
type RunOpts struct {
Envs       map[string]string // Process environment variables
Cwd        string            // Working directory
User       string            // Run as this user (must exist in the image, must not contain ':'); applies to Run/Start only; empty = default (root)
Shell      string            // Shell program (default /bin/bash via `-l -c <cmd>`; set /bin/sh etc. when bash is unavailable)
Stdin      bool // Allow writing to stdin (SendStdin, StreamInput, CloseStdin)
Tag        string // Label of the command; reported back by List (ProcessInfo.Tag). Empty leaves it untagged
RequestTimeout time.Duration // Time limit for waiting the command to start; once the command starts it is disarmed and does not limit the rest of the run. Zero = client default (60s); Go has no disable value — to relax the wait set it large (Java: requestTimeoutMs(0) disables the wait)
Timeout    time.Duration // Whole-stream time limit (start request to end event). Zero = no limit (the official E2B SDK defaults to 60s; set it explicitly if wanted). On timeout the stream fails; the process keeps running
OnStdout   func (string) // stdout callback, invoked as each chunk arrives (Run and Start alike, without Wait)
OnStderr   func (string) // stderr callback, invoked as each chunk arrives (Run and Start alike, without Wait)
}
```

> Commands are executed via `<shell> -l -c <cmd>` (default shell `/bin/bash`), preserving the login environment.

### `ConnectOpts` Fields

`ConnectToProcess` supports the same two per-call limits as `Start`, configured via `ConnectOpts`:

```go
type ConnectOpts struct {
RequestTimeout time.Duration // Time limit for waiting the connect start event; disarmed once it arrives. Zero = client default (60s); Go has no disable value (Java: requestTimeoutMs(0) disables the wait)
Timeout        time.Duration // Whole connect-stream time limit (connect request to end event). Zero = no limit. On timeout the stream fails; the process keeps running
OnStdout       func (string) // stdout callback, invoked as each chunk arrives (output produced before the connect is not replayed)
OnStderr       func (string) // stderr callback, invoked as each chunk arrives
}

// Pass as optional trailing arguments: c.Commands.ConnectToProcess(ctx, pid, runtime.ConnectOpts{Timeout: 30 * time.Second})
```

### `CommandHandle`

Returned by `Start` / `ConnectToProcess` for interaction or waiting:

| Method                                             | Description                                                  |
|----------------------------------------------------|--------------------------------------------------------------|
| `Pid() uint32`                                     | Returns the process PID                                      |
| `Wait() (*CommandResult, error)`                    | Block until the stream ends; non-zero exit includes `*CommandExitError`. May be called more than once |
| `IsCompleted() bool`                                | Whether the end event has been received and the stream has closed since; never blocks |
| `Disconnect()`                                     | Disconnect subscription but **do not kill** process          |
| `Kill() bool`                                      | Kill the process (SIGKILL)                                   |

The handle reads the output stream on a background goroutine from the moment it is created, like the official E2B
SDK: the `RunOpts` / `ConnectOpts` callbacks are invoked as output arrives, and `Wait` only waits for the end and
returns the accumulated result. `Wait` fails — with no result — when the stream was cut before the end event:
after `Disconnect`
(`command stream disconnected; the process may still be running in the sandbox`), on `Timeout`
(`timed out ... (RunOpts.Timeout; ...)`), or on a stream error. `IsCompleted` stays `false` in all of these cases.

### `CommandResult` / `CommandExitError`

```go
type CommandResult struct {
Stdout   string
Stderr   string
ExitCode int32
Error    string
}

// Returned when exit code is non-zero (alongside *CommandResult)
type CommandExitError struct {
Stdout, Stderr string
ExitCode       int32
ErrorMessage   string
}
```

### Background Commands

`Commands.Start` alone is the equivalent of the official E2B SDK's
`commands.run(cmd, background=True)`: it starts the command and returns a
handle (carrying the pid) without waiting for it. `Commands.Run` is the
blocking convenience that also waits; the wait/no-wait choice is expressed in
the method layer — the same shape as the Java SDK's `run` vs `runBackground`.
`Disconnect` and `ConnectToProcess` are not needed to start a background
command: they are the counterparts of the official `CommandHandle.disconnect()`
/ `commands.connect(pid)` for the later lifecycle (detach without killing,
re-attach by pid). There is no `RunOpts.Background` flag.

```go
// Background start: Start returns as soon as envd confirms the start event
// (carrying the pid); the command keeps running in the sandbox afterwards.
// Timeout: 0 disables the command timeout (the official timeout=0; unset and
// zero are both unbounded here, while the official SDK defaults to 60s).
h, _ := c.Commands.Start(ctx, "sleep 60; echo done > /tmp/result.txt", runtime.RunOpts{Timeout: 0})
fmt.Println("pid =", h.Pid())

// Disconnect drops the output subscription without killing the process;
// this client process may exit now.
h.Disconnect()

// Later, from a NEW client process bound to the same sandbox: re-attach by
// pid (persist the pid outside the process yourself) and wait for the end.
h2, _ := c.Commands.ConnectToProcess(ctx, pid)
res, _ := h2.Wait()
```

Lifecycle notes:

- `Disconnect`, a timeout, or a dropped connection only cut the output stream — the process keeps running in the sandbox. Killing is always an explicit operation (`CommandHandle.Kill` / `Commands.Kill`).
- `Wait` returns when the stream ends and only waits: the output callbacks are invoked from the handle's background reader, without `Wait`. A blocked `Wait` fails once `Disconnect`, a timeout or a stream failure cuts the stream; `Disconnect` is only needed to stop reading before the command ends.
- A non-zero exit code makes `Wait` return `*CommandExitError` alongside the result.
- Streaming stdout/stderr is delivered only to the connection that started the command; a reconnect receives no historical output. Redirect the command's output to a file and read it back with `Files.Read` after reconnecting.
- To reconnect from a new client process, the sandboxID and pid must be persisted outside the process (file/DB); without them the command cannot be attached to again.

Command timeout vs sandbox lifetime — two different clocks:

| Clock | Bounds | On expiry |
|---|---|---|
| `RunOpts.Timeout` (0 = no limit) | the command's output stream | the stream fails; the process keeps running in the sandbox |
| sandbox lifetime (control plane, set at sandbox creation) | the whole sandbox | the sandbox is destroyed and the background process dies with it |

A complete runnable two-phase example (background start → disconnect → reconnect from a new process → wait → read the result file → kill) is in [examples/background-command](../examples/background-command); run its reconnect phase with `-kill` to kill the reconnected process early via `CommandHandle.Kill` (surfacing envd's -1 exit for the killed process as `*CommandExitError`) instead of waiting for natural completion.

### Examples

```go
// Foreground execution + streaming output
res, err := c.Commands.Run(ctx, "ls -la /tmp", runtime.RunOpts{
Cwd:      "/tmp",
Envs:     map[string]string{"LANG": "C"},
OnStdout: func (line string) { fmt.Print(line) },
})

// Background start + manual Kill
h, _ := c.Commands.Start(ctx, "sleep 60")
fmt.Println("pid =", h.Pid())
h.Kill()
```

### Input Streams, Signals and Closing stdin

`SendStdin` sends one piece of input per request. For an interactive command, open one ordered input stream with
`StreamInput` and write to it through the returned `*CommandInputHandle`, like the official
`sandbox.commands.streamInput(pid)`:

```go
h, _ := c.Commands.Start(ctx, "cat", runtime.RunOpts{Stdin: true})

in := c.Commands.StreamInput(ctx, h.Pid()) // optional: StreamInputOpts{Timeout: ...}
in.Send([]byte("hello ")) // only queues the input, in call order
in.Send([]byte("world\n"))
err := in.Close()         // ends the stream and waits for the runtime to acknowledge it

// Send a signal to a running process (the same "not found" result as Kill: false, nil)
sent, _ := c.Commands.SendSignal(ctx, h.Pid(), process.Signal_SIGNAL_SIGTERM)

// Signal EOF to a process started with Stdin: true. Requires envd support (see Differences below).
// The official SDK has this call on the command handle; here it sits next to SendStdin, which
// also addresses the process by PID.
err = c.Commands.CloseStdin(ctx, h.Pid())
```

- `Send` returns the stream's failure once the stream failed, and an error once the handle is closed or its stream
  has ended. The bytes are copied, so the slice may be reused right after `Send`.
- `Close` may be called more than once and returns the same result. **Ending the stream does not signal EOF to the
  process**: `cat` keeps running until `CloseStdin` closes its stdin, or until it is killed. The context passed to
  `StreamInput` also bounds the stream: canceling it fails the stream.
- `StreamInputOpts.Timeout` bounds the whole input stream. Zero applies the default of 60s like the official SDK,
  a negative value disables the limit. While the stream is idle the client sends keepalives.
- `ProcessInfo.Tag` carries the `RunOpts.Tag` given at start, so a command can be told apart in `List`.
- `RunOpts.Stdin` must be true for the process to read the input.

---

## PTY (Pseudo-Terminal)

`c.Pty` runs an interactive shell in a pseudo-terminal, like the official `sandbox.pty.create` / `sandbox.pty.connect`. A PTY
has its own input methods and its own output callback: its output is one stream of bytes, delivered to `OnData` —
it is not command output, so it goes neither to the stdout callbacks nor to the `Wait` result.

### Methods

| Method                                                                 | Description                                                            |
|------------------------------------------------------------------------|------------------------------------------------------------------------|
| `Create(ctx, opts PtyCreateOpts) (*CommandHandle, error)`               | Start an interactive login shell (`/bin/bash -i -l`) in a new PTY       |
| `Connect(ctx, pid uint32, opts ...PtyConnectOpts) (*CommandHandle, error)` | Connect to a running PTY by PID (listed by `Commands.List`)         |
| `SendInput(ctx, pid uint32, data []byte) error`                         | Send input to the PTY (one request per call)                           |
| `StreamInput(ctx, pid uint32, opts ...StreamInputOpts) *CommandInputHandle` | Open an ordered input stream to the PTY (same handle as for stdin) |
| `Resize(ctx, pid uint32, cols, rows uint16) error`                      | Resize the terminal                                                      |
| `Kill(ctx, pid uint32) (bool, error)`                                   | Kill the PTY with SIGKILL; returns `false, nil` if not found            |

```go
type PtyCreateOpts struct {
Cols, Rows uint16     // Size of the terminal (required)
OnData      func([]byte) // Receives the PTY's output as it arrives; without it the output is dropped
Timeout     time.Duration // Limit on the output stream. Zero = default 60s (as the official SDK); negative = no limit
RequestTimeout time.Duration // Limit on the wait for the PTY to start; zero = client default (60s)
User        string      // Run the shell as this user (same rules as RunOpts.User)
Envs        map[string]string // Environment; TERM, LANG and LC_ALL default to xterm-256color and C.UTF-8
Cwd         string      // Working directory; empty = the user's home directory
}

type PtyConnectOpts struct {
OnData      func([]byte) // Receives the PTY's output as it arrives
Timeout     time.Duration // Same semantics as PtyCreateOpts.Timeout
RequestTimeout time.Duration // Same semantics as PtyCreateOpts.RequestTimeout
}
```

The returned `CommandHandle` is the handle of the shell process: `Pid`, `Wait` (until the shell exits),
`IsCompleted`, `Disconnect` (stop receiving output, the shell keeps running) and `Kill`.

### Example

```go
var out bytes.Buffer
h, _ := c.Pty.Create(ctx, runtime.PtyCreateOpts{
Cols:   80,
Rows:   24,
OnData: func(data []byte) { out.Write(data) },
Timeout: 2 * time.Minute,
})
pid := h.Pid()

c.Pty.SendInput(ctx, pid, []byte("echo hello\n"))
c.Pty.Resize(ctx, pid, 120, 40)

// Input through one ordered stream, instead of one request per piece of input
in := c.Pty.StreamInput(ctx, pid)
in.Send([]byte("echo more\n"))
in.Close()

h.Disconnect() // the shell keeps running
h2, _ := c.Pty.Connect(ctx, pid, runtime.PtyConnectOpts{OnData: func(data []byte) { out.Write(data) }})
h2.Kill()
```

---

## Differences with the official E2B SDK

The data-plane API follows the official E2B JS SDK; the official Python SDK it is compared with in this version is
2.68.0. Where the two differ, or where a call behaves differently on Kruise Agents than on the E2B cloud:

- **`CloseStdin` requires envd support.** On Kruise Agents, availability depends on whether the envd running in
  the target sandbox implements the `CloseStdin` RPC. If it does not, the call fails without signalling EOF.
  Ending an input stream with `CommandInputHandle.Close` does not signal EOF, regardless of RPC support.
  The official E2B Python SDK 2.68.0 also refuses the call when the envd version reported by the management API
  is below 0.5.2. This SDK does not check a version: the one the management API reports is fixed on Kruise Agents
  (`0.2.10` for a sandbox, `0.1.1` for a template) and does not follow the envd actually running in the sandbox.
- **Time limits of the new streams default to 60 seconds.** `PtyCreateOpts.Timeout`, `PtyConnectOpts.Timeout`,
  `StreamInputOpts.Timeout` and `WatchOpts.Timeout` follow the official default: zero applies 60s, a negative value
  disables the limit (the official SDKs take 0 for "no limit"; in Go a zero `time.Duration` cannot be told apart
  from an unset option). `RunOpts.Timeout` and `ConnectOpts.Timeout` keep their own rule: zero means no limit.
- **`Keepalive-Ping-Interval` is sent on the new streams only**: PTY create/connect, the input streams and the
  directory watch. The existing `run`, `start` and `connect` requests do not send it yet.
- **`WatchDir` takes neither `include_entry` nor `allow_network_mounts`**; the official SDK's two options are not
  supported.
- **Compared with the official Python SDK 2.68.0:** its synchronous `send_input` takes a list of chunks in one call
  and has no input stream object, and its synchronous `watch_dir` returns a handle to pull events from with
  `get_new_events` instead of taking a callback. This SDK follows the JS SDK in both cases. Its `rename` and
  `get_info` return an empty file info instead of an error when the server returns none; `Rename` and `GetInfo` do
  the same here.

---

## Filesystem

Operate in-container files via `c.Files`. Metadata operations use envd Filesystem gRPC; file content read/write uses
the HTTP `/files` endpoint.

### Methods

| Method                                                              | Description                                                  |
|---------------------------------------------------------------------|--------------------------------------------------------------|
| `List(ctx, path, depth...) ([]EntryInfo, error)`                    | List directory entries; `depth` defaults to 1                |
| `Exists(ctx, path) (bool, error)`                                   | Check if path exists (via `Stat`, 404 → false)               |
| `GetInfo(ctx, path) (*EntryInfo, error)`                            | Get file/directory info                                      |
| `MakeDir(ctx, path) (bool, error)`                                  | Recursively create directory; returns `false, nil` if exists |
| `Rename(ctx, oldPath, newPath) (*EntryInfo, error)`                 | Rename / move                                                |
| `Remove(ctx, path) error`                                           | Delete file or directory                                     |
| `Read(ctx, path, user...) ([]byte, error)`                          | Read file content (binary); `user` optional, omitted → envd's default user      |
| `ReadText(ctx, path, user...) (string, error)`                      | Read file content (text)                                     |
| `ReadStream(ctx, path, user...) (io.ReadCloser, error)`             | Stream file content; caller must Close                      |
| `Write(ctx, path, data []byte, user...) (*WriteInfo, error)`        | Write file content (binary); auto-creates parent dirs        |
| `WriteText(ctx, path, content string, user...) (*WriteInfo, error)` | Write file content (text)                                    |
| `WatchDir(ctx, path, onEvent, opts ...WatchOpts) (*WatchHandle, error)` | Watch a directory for changes and call `onEvent` for each one |

As in the official E2B Python SDK 2.68.0, `Rename` and `GetInfo` return an empty `EntryInfo`, rather than an error,
when the server does not return the information of the file or directory. The `Type` of that entry is empty.

### Directory Watching

`WatchDir` reports the changes of a directory to a callback, from a background goroutine, until the watch ends:

```go
exited := make(chan error, 1)
watch, err := c.Files.WatchDir(ctx, "/tmp/work", func(e runtime.FilesystemEvent) {
fmt.Printf("%s %s\n", e.Type, e.Name) // e.g. "create sub/b.txt"
}, runtime.WatchOpts{
Recursive: true,
Timeout:   30 * time.Second, // zero = default 60s, negative = no limit
OnExit:    func(err error) { exited <- err },
})
if err != nil { /* the watch could not be started */ }
// ...
watch.Stop() // OnExit is called once, with a nil error
err = <-exited // the error that ended the watch: the timeout, a stream failure, nil after Stop
```

```go
type FilesystemEvent struct {
Name string             // Path of the changed entry, relative to the watched directory
Type FilesystemEventType // FilesystemEventChmod, FilesystemEventCreate, FilesystemEventRemove, FilesystemEventRename or FilesystemEventWrite
}

type WatchOpts struct {
Recursive      bool          // Also watch the subdirectories
Timeout        time.Duration // Limit on the whole watch; zero = default 60s, negative = no limit
RequestTimeout time.Duration // Limit on the wait for the watch to start; zero or negative = client default (60s). No value disables the wait: to relax it, set a larger one
OnExit         func(error)   // Called exactly once when the watch has ended, with the error that ended it or nil
}
```

- `WatchDir` returns once the runtime has confirmed the watch; events are delivered afterwards. Event kinds this
  SDK does not know are skipped.
- The watch ends when `WatchHandle.Stop` is called (`OnExit(nil)`), when `WatchOpts.Timeout` expires, when the
  context passed to `WatchDir` is canceled or when the stream fails. Canceling the context passes its error to
  `OnExit`.
- `Stop` may be called more than once.

### Examples

```go
// Directory operations
c.Files.MakeDir(ctx, "/tmp/work")

entries, _ := c.Files.List(ctx, "/tmp")
for _, e := range entries {
fmt.Printf("%s %s (%d bytes)\n", e.Type, e.Name, e.Size)
}

c.Files.Rename(ctx, "/tmp/work", "/tmp/done")
c.Files.Remove(ctx, "/tmp/done")

// File content read/write
c.Files.WriteText(ctx, "/tmp/hello.txt", "Hello, World!")
content, _ := c.Files.ReadText(ctx, "/tmp/hello.txt")
fmt.Println(content) // Hello, World!

// Binary read/write
c.Files.Write(ctx, "/tmp/data.bin", []byte{0x00, 0x01, 0x02})
data, _ := c.Files.Read(ctx, "/tmp/data.bin")

// Stream large files (caller must Close)
rc, _ := c.Files.ReadStream(ctx, "/tmp/large.log")
defer rc.Close()
io.Copy(os.Stdout, rc)
```

---

## Code Interpreter

Execute code inside the sandbox via `c.CodeInterpreter`. The code-interpreter service runs on its own port (default
`49999`) routed through the `e2b-sandbox-port` header, and the `/execute` endpoint answers with an NDJSON stream — each
line is one JSON event (`stdout`, `stderr`, `result`, `error`, `number_of_executions`, `end_of_execution`).

Supported languages: `python` (default), `javascript`, `typescript`, `r`, `java`, `bash`.

### Methods

| Method                                                                            | Description                                                          |
|-------------------------------------------------------------------|----------------------------------------------------------------------|
| `RunCode(ctx, code, opts...) (*Execution, error)`                 | **Blocking**: collect all events into a structured Execution         |
| `RunCodeStreaming(ctx, code, opts...) error`                      | **Streaming**: process events via callbacks, low memory footprint    |
| `CreateContext(ctx, cwd, language) (*Context, error)`             | Create an isolated execution context (persistent state across runs)  |
| `ListContexts(ctx) ([]*Context, error)`                           | List all execution contexts                                          |
| `RemoveContext(ctx, contextID) error`                             | Remove an execution context by ID                                    |

### `RunCodeOpts` Fields

```go
type RunCodeOpts struct {
Language  string            // python / javascript / typescript / r / java / bash
Cwd       string            // Working directory
Envs      map[string]string // Environment variables
Timeout   time.Duration     // Server-side execution timeout (seconds)
ContextID string            // Execute inside an existing context (overrides Language)
OnStdout  func (StdoutEvent)  // Real-time stdout callback
OnStderr  func (StderrEvent)  // Real-time stderr callback
OnResult  func (*Result)      // Real-time result callback
OnError   func (*ExecutionError) // Callback when the code raises an error
OnEvent   func (ExecutionEvent)  // Callback for every event (including start/end)
}
```

> An error raised by the executed code is reported through `Execution.Error`, not as a Go error. Go errors are reserved
> for transport-level failures (HTTP status, network, ctx cancellation).

### `Execution` / `Result`

```go
type Execution struct {
Results        []*Result      // All displayable results (Jupyter-like output)
Logs           Logs           // Stdout / Stderr chunks in arrival order
Error          *ExecutionError // Error raised by the code (nil on success)
ExecutionCount int            // Number of executions in the context
}

type Result struct {
Text, HTML, Markdown, SVG, PNG, JPEG, PDF, LaTeX, Javascript string
JSON, Data, Extra map[string]interface{}
MainResult bool // true for the main (final) result
}

// Formats() returns the names of the formats present in the Result,
// e.g. ["text", "png"] (same as Java getFormats() / Python formats())
res.Formats() []string
```

### Examples

```go
// Blocking execution: aggregated result
exec, err := c.CodeInterpreter.RunCode(ctx, "import math\nmath.sqrt(16)")
if err != nil { /* transport error */ }
fmt.Println(exec.Text())   // "4.0"
fmt.Println(exec.Logs.Stdout)

// Options + real-time callbacks (aggregation still happens)
exec, err = c.CodeInterpreter.RunCode(ctx, "console.log('hi')", runtime.RunCodeOpts{
Language: runtime.LanguageJavaScript,
Envs:     map[string]string{"KEY": "value"},
Timeout:  30 * time.Second,
OnStdout: func(e runtime.StdoutEvent) { fmt.Print(e.Text) },
OnResult: func(res *runtime.Result) { fmt.Println(res.Text) },
})

// Pure streaming: no aggregation, constant memory
err = c.CodeInterpreter.RunCodeStreaming(ctx, "for i in range(3):\n    print(i)", runtime.RunCodeOpts{
OnStdout: func(e runtime.StdoutEvent) { fmt.Print(e.Text) },
})

// Contexts keep state (variables, imports) across runs
ctxObj, _ := c.CodeInterpreter.CreateContext(ctx, "/home/user/proj", runtime.LanguagePython)
c.CodeInterpreter.RunCode(ctx, "counter = 40", runtime.RunCodeOpts{ContextID: ctxObj.ID})
exec, _ = c.CodeInterpreter.RunCode(ctx, "counter + 2", runtime.RunCodeOpts{ContextID: ctxObj.ID})
fmt.Println(exec.Text()) // "42"
c.CodeInterpreter.RemoveContext(ctx, ctxObj.ID)
```

