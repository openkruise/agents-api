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
├── traffic_token.go              #   TrafficTokenProvider & transport wrapper: inject traffic JWT header
├── commands.go                   #   Commands: Run / Start / Kill / SendStdin / List / ConnectToProcess
├── command_handle.go             #   CommandHandle: Wait / Disconnect / Kill
├── filesystem.go                 #   Filesystem: List / Exists / GetInfo / MakeDir / Rename / Remove / Read / Write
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
| `WithTrafficTokenProvider(p TrafficTokenProvider)` | Attach short-lived traffic JWTs (see below) |
| `WithConfig(cfg *Config)`             | Pass a pre-built Config to replace defaults    |

### Traffic Token (JWT Auth)

For sandboxes created with metadata `"security.agents.kruise.io/enable-jwt-auth": "true"`, every data-plane request
must carry a short-lived Traffic JWT in the `e2b-traffic-access-token` header. `WithTrafficTokenProvider` installs a
provider invoked immediately before each request, so tokens can be fetched/refreshed transparently:

```go
c, err := runtime.NewWithConfig(sandboxID, &runtime.Config{
    Domain: "sandbox-gateway.sandbox-system.svc:7788",
    TrafficTokenProvider: func(ctx context.Context) (string, error) {
        return fetchOrRefreshTrafficToken(ctx, sandboxID) // your token source
    },
})
```

Returning `("", nil)` sends no traffic header (legacy behavior); returning an error fails the request before it
leaves the process (fail-closed). The provider must be set at client construction time — it is installed as a
Transport wrapper in `New` / `NewWithConfig`, not applied retroactively.

> The `e2b` package wires this option automatically for JWT-protected sandboxes (transparent refresh, concurrency
> coalescing, backoff). See the [E2B SDK Traffic JWT Refresh](https://github.com/openkruise/agents-api/blob/master/e2b/README.md#traffic-jwt-refresh)
> section for the high-level machinery.

---

## Command Execution (Commands)

Operate in-container processes via `c.Commands`. Uses the envd `Process` gRPC service under the hood.

### Methods

| Method                                                      | Description                                                                 |
|-------------------------------------------------------------|-----------------------------------------------------------------------------|
| `Run(ctx, cmd, opts...) (*CommandResult, error)`            | **Foreground**: run and wait for completion, returns stdout/stderr/exitCode |
| `Start(ctx, cmd, opts...) (*CommandHandle, error)`          | **Background**: returns a handle, caller decides when to `Wait`             |
| `List(ctx) ([]ProcessInfo, error)`                          | List all running processes                                                  |
| `Kill(ctx, pid uint32) (bool, error)`                       | Send SIGKILL to PID; returns `false, nil` if not found                      |
| `SendStdin(ctx, pid uint32, data string) error`             | Write data to a process's stdin                                             |
| `ConnectToProcess(ctx, pid uint32, opts ...ConnectOpts) (*CommandHandle, error)` | Reconnect to a running process, subscribe to output (per-call options) |

### `RunOpts` Fields

```go
type RunOpts struct {
Envs       map[string]string // Process environment variables
Cwd        string            // Working directory
User       string            // Run as this user (must exist in the image, must not contain ':'); applies to Run/Start only; empty = default (root)
Shell      string            // Shell program (default /bin/bash via `-l -c <cmd>`; set /bin/sh etc. when bash is unavailable)
Stdin      bool // Allow writing via SendStdin
RequestTimeout time.Duration // Time limit for waiting the command to start; once the command starts it is disarmed and does not limit the rest of the run. Zero = client default (60s); Go has no disable value — to relax the wait set it large (Java: requestTimeoutMs(0) disables the wait)
Timeout    time.Duration // Whole-stream time limit (start request to end event). Zero = no limit (the official E2B SDK defaults to 60s; set it explicitly if wanted). On timeout the stream fails; the process keeps running
OnStdout   func (string) // Streaming stdout callback (foreground)
OnStderr   func (string) // Streaming stderr callback (foreground)
}
```

> Commands are executed via `<shell> -l -c <cmd>` (default shell `/bin/bash`), preserving the login environment.

### `ConnectOpts` Fields

`ConnectToProcess` supports the same two per-call limits as `Start`, configured via `ConnectOpts`:

```go
type ConnectOpts struct {
RequestTimeout time.Duration // Time limit for waiting the connect start event; disarmed once it arrives. Zero = client default (60s); Go has no disable value (Java: requestTimeoutMs(0) disables the wait)
Timeout        time.Duration // Whole connect-stream time limit (connect request to end event). Zero = no limit. On timeout the stream fails; the process keeps running
}

// Pass as optional trailing arguments: c.Commands.ConnectToProcess(ctx, pid, runtime.ConnectOpts{Timeout: 30 * time.Second})
```

### `CommandHandle`

Returned by `Start` / `ConnectToProcess` for interaction or waiting:

| Method                                             | Description                                                  |
|----------------------------------------------------|--------------------------------------------------------------|
| `Pid() uint32`                                     | Returns the process PID                                      |
| `Wait(onStdout, onStderr) (*CommandResult, error)` | Block until exit; non-zero exit includes `*CommandExitError` |
| `Disconnect()`                                     | Disconnect subscription but **do not kill** process          |
| `Kill() bool`                                      | Kill the process                                             |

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
res, _ := h2.Wait(nil, nil)
```

Lifecycle notes:

- `Disconnect`, a timeout, or a dropped connection only cut the output stream — the process keeps running in the sandbox. Killing is always an explicit operation (`CommandHandle.Kill` / `Commands.Kill`).
- `Wait` releases the output stream when it returns — on completion and on error alike; `Disconnect` is only needed to stop reading before the command ends.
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

