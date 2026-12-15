# E2B Go SDK (Management Client)

## Installation

Add the `agents-api` dependency to your `go.mod`: [View Releases](https://github.com/openkruise/agents-api/releases)

```
require github.com/openkruise/agents-api <tag>
```

| Package | Import Path                            | Description                                                                                                                 |
|---------|----------------------------------------|-----------------------------------------------------------------------------------------------------------------------------|
| **e2b** | `github.com/openkruise/agents-api/e2b` | **Management Client**: Sandbox lifecycle management (Create / Connect / Pause / Kill) + in-container ops (Commands / Files) |

---

## Package Structure

```
e2b/
├── api/                              #   OpenAPI-generated REST client (sandbox management)
├── sandbox.go                        #   Sandbox struct: Create / Connect / Pause / Kill
├── sandbox_api.go                    #   Low-level REST client (SandboxApi): List / GetInfo / Kill / ...
├── volume.go                         #   VolumeApi (Create / Connect / List / Destroy) + Volume content operations
├── errors.go                         #   Typed errors: AuthenticationError / RateLimitError / VolumeError / ...
└── config.go                         #   ConnectionConfig: Protocol / Scheme / Domain / API URL
```

---

## Quick Start

```go
package main

import (
	"context"
	"fmt"
	"github.com/openkruise/agents-api/e2b"
	"log"
)

func main() {
	ctx := context.Background()

	sb, err := e2b.Create(ctx, "code-interpreter",
		e2b.WithConfig(
			e2b.WithAPIKey("your-api-key"),
			e2b.WithDomain("your.domain.com"),
		),
	)
	if err != nil {
		log.Fatal(err)
	}
	defer sb.Close(ctx)

	res, _ := sb.Commands.Run(ctx, "echo hello")
	fmt.Println(res.Stdout)

	sb.Files.MakeDir(ctx, "/tmp/demo")
}
```

Full
example: [Management Client Example](https://github.com/openkruise/agents-api/blob/master/examples/e2b-example/main.go)

---

## Connection Configuration

### Scheme & Protocol

Connection behavior is controlled by `ConnectionConfig`, determined by two orthogonal dimensions: **Scheme** and *
*Protocol**.

#### Protocol (Routing)

| Value                | Constant              | API URL                          | Sandbox URL                                     |
|----------------------|-----------------------|----------------------------------|-------------------------------------------------|
| **Native (default)** | `e2b.ProtocolNative`  | `https://api.<domain>`           | `https://<port>-<sandboxID>.<domain>`           |
| **Private**          | `e2b.ProtocolPrivate` | `<scheme>://<domain>/kruise/api` | `<scheme>://<domain>/kruise/<sandboxID>/<port>` |

- **Native**: Subdomain-based routing for public cloud deployments
- **Private**: Path-prefix routing (`/kruise/...`) via a unified gateway, suitable for private deployments or local
  port-forwarding

> The code interpreter (`sb.CodeInterpreter`) uses its own port (default `49999`), so its URL differs from the sandbox
> URL above: `https://49999-<sandboxID>.<domain>` (Native) or `<scheme>://<domain>/kruise/<sandboxID>/49999` (Private).
> This is handled automatically by `sb.CodeInterpreter` — see
> the [Runtime SDK Code Interpreter](https://github.com/openkruise/agents-api/blob/master/runtime/README.md#code-interpreter)
> section for the API surface.

#### Scheme

| Value                   | Use Case                                 |
|-------------------------|------------------------------------------|
| **`"https"` (default)** | Production / public network              |
| **`"http"`**            | Local port-forward, intranet without TLS |

#### ConnectionConfigOption List

Applied via `e2b.NewConnectionConfig(opts...)` or embedded in `Create/Connect` with `WithConfig(...)`:

| Option                                | Description                                                    |
|---------------------------------------|----------------------------------------------------------------|
| `WithAPIKey(key string)`              | API Key, sent as `X-API-Key` header                            |
| `WithDomain(domain string)`           | Domain name, defaults to `your.domain.com`                     |
| `WithScheme(scheme string)`           | URL scheme, defaults to `https`                                |
| `WithProtocol(p Protocol)`            | Routing protocol, defaults to `ProtocolNative`                 |
| `WithAPIURL(url string)`              | **Highest priority**: directly overrides API base URL          |
| `WithSandboxBaseURL(url string)`      | **Highest priority**: directly overrides sandbox envd base URL |
| `WithVolumeAPIURL(url string)`       | Base URL of the volume content API (`E2B_VOLUME_API_URL`); defaults to `https://api.<volume domain>` (BYOC) or the API URL |
| `WithCodeInterpreterPort(port int)`   | Code interpreter port, defaults to `49999`                     |
| `WithRequestTimeout(d time.Duration)` | Timeout for single requests (list/kill/sendInput); also limits how long Start/ConnectToProcess wait for a command to start. Default 60s. 0 disables single-request timeouts — the wait for a command to start then still falls back to the 60s default |
| `WithHTTPClient(client *http.Client)` | Custom HTTP client for API requests                            |

#### Priority

`WithAPIURL` / `WithSandboxBaseURL` (explicit override) > `WithProtocol` + `WithDomain` assembly > environment
variables > defaults

---

## Create / Connect Sandbox

### `Create(ctx, template, opts...) (*Sandbox, error)`

Creates a new sandbox from a template. Defaults to `"code-interpreter"` when `template` is empty.

```go
package main

import (
	"github.com/openkruise/agents-api/e2b"
)

func main() {
	sb, err := e2b.Create(ctx, "code-interpreter",
		e2b.WithConfig(
			e2b.WithAPIKey("xxx"),
			e2b.WithDomain("example.com"),
			e2b.WithProtocol(e2b.ProtocolPrivate),
		),
		e2b.WithTimeout(600),
		e2b.WithMetadata(map[string]string{"k": "v"}),
		e2b.WithEnvVars(map[string]string{"FOO": "1"}),
		e2b.WithAutoPause(true),
		e2b.WithSecure(true),
	)
}
```

### `Connect(ctx, sandboxID, opts...) (*Sandbox, error)`

Connects to an existing sandbox.

```go
sb, err := e2b.Connect(ctx, "default--xxx-xxx",
e2b.WithConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")),
)
```

### SandboxOption List

| Option                       | Description                                 |
|------------------------------|---------------------------------------------|
| `WithConfig(opts...)`        | Embed a set of `ConnectionConfigOption`     |
| `WithTimeout(seconds int32)` | Sandbox TTL, defaults to 300s               |
| `WithMetadata(map)`          | Sandbox metadata                            |
| `WithEnvVars(map)`           | Environment variables injected into sandbox |
| `WithAutoPause(bool)`        | Enable auto-pause                           |
| `WithSecure(bool)`           | Enable secure mode                          |
| `WithVolumeMounts([]api.SandboxVolumeMount)` | Mount volumes into the sandbox, see [Volumes](#volumes-volumeapi--volume) |

### Sandbox Instance Methods

| Method                                 | Description                              |
|----------------------------------------|------------------------------------------|
| `SandboxID() string`                   | Returns the sandbox ID                   |
| `TemplateID() string`                  | Returns the template ID                  |
| `GetInfo(ctx) (*SandboxInfo, error)`   | Get sandbox details                      |
| `SetTimeout(ctx, timeout int32) error` | Update timeout                           |
| `Pause(ctx) (string, error)`           | Pause the sandbox                        |
| `Kill(ctx) (bool, error)`              | Destroy the sandbox                      |
| `Close(ctx) error`                     | Alias for `Kill`, convenient for `defer` |

`Sandbox` exposes two sub-modules:

- `sb.Commands` — Command execution (`*Commands`)
- `sb.Files` — Filesystem operations (`*Filesystem`)

---

## Sandbox Management API (SandboxApi)

`SandboxApi` is a low-level REST client that can be used independently without creating a Sandbox instance (e.g.,
listing all sandboxes).

```go
api := e2b.NewSandboxApi(e2b.NewConnectionConfig(
e2b.WithAPIKey("xxx"),
e2b.WithDomain("example.com"),
))
```

| Method                                                                       | Description                                   |
|------------------------------------------------------------------------------|-----------------------------------------------|
| `List(ctx, opts ...ListSandboxOpts) (*ListResult, error)`                    | List sandboxes with pagination support        |
| `GetInfo(ctx, sandboxID) (*SandboxInfo, error)`                              | Get sandbox details; 404 returns `not found`  |
| `Kill(ctx, sandboxID) (bool, error)`                                         | Destroy sandbox; returns `true` in Debug mode |
| `SetTimeout(ctx, sandboxID, timeout int32) error`                            | Update timeout                                |
| `CreateSandbox(ctx, opts CreateSandboxOpts) (*SandboxCreateResponse, error)` | Low-level create API                          |
| `ConnectSandbox(ctx, sandboxID, timeout int32) (*client.Sandbox, error)`     | Low-level connect API                         |
| `Pause(ctx, sandboxID) (string, error)`                                      | Pause sandbox                                 |

### ListSandboxOpts

Options for paginated listing:

```go
type ListSandboxOpts struct {
    // Metadata filters sandboxes by metadata key-value pairs.
    // Keys and values will be URL encoded automatically.
    Metadata map[string]string
    // State filters sandboxes by one or more states (e.g., "running", "paused").
    State []api.SandboxState
    // NextToken is the cursor to start the list from (for pagination).
    NextToken string
    // Limit is the maximum number of items to return per page.
    Limit int32
}
```

### ListResult

Result of a list operation with pagination support:

```go
type ListResult struct {
    Sandboxes []SandboxInfo  // List of sandboxes in this page
    NextToken string         // Token for fetching the next page (empty if no more pages)
}
```

### Pagination Example

```go
// Fetch all sandboxes with pagination
var allSandboxes []e2b.SandboxInfo
nextToken := ""
pageSize := int32(10)

for {
    result, err := api.List(ctx, e2b.ListSandboxOpts{
        Limit:     pageSize,
        NextToken: nextToken,
    })
    if err != nil {
        log.Fatal(err)
    }
    
    allSandboxes = append(allSandboxes, result.Sandboxes...)
    
    // Check if there are more pages
    if result.NextToken == "" {
        break
    }
    nextToken = result.NextToken
}

fmt.Printf("Total: %d sandboxes\n", len(allSandboxes))
```

---

## Volumes (VolumeApi / Volume)

Volumes are persistent filesystems that can be mounted into sandboxes. The API follows the official E2B SDK's `Volume`: `VolumeApi` manages the volume lifecycle on the control plane, and a `Volume` instance operates on the volume content through the volume content API — no running sandbox is needed for content operations.

Full example: [examples/volume-example](../examples/volume-example) (create → content operations → mount into a sandbox and verify → reconnect → destroy; `-keep` leaves the volume and sandbox running). Mounting one volume several times with different subPaths: [examples/volume-subpath-example](../examples/volume-subpath-example).

```go
volApi := e2b.NewVolumeApi(e2b.NewConnectionConfig(
	e2b.WithAPIKey("xxx"),
	e2b.WithDomain("example.com"),
))

// Create a volume and write a file into it
vol, err := volApi.Create(ctx, "my-vol")
if err != nil {
	log.Fatal(err)
}
if _, err := vol.WriteFile(ctx, "data/hello.txt", []byte("Hello, volume!"), nil); err != nil {
	log.Fatal(err)
}

// Mount it into a new sandbox at /mnt/my-data
sb, err := e2b.Create(ctx, "code-interpreter",
	e2b.WithConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")),
	e2b.WithVolumeMounts([]api.SandboxVolumeMount{{Name: vol.Name, Path: "/mnt/my-data"}}),
)
```

### Mounting one volume several times with a subPath (Agents)

`SandboxVolumeMount` carries a name and a path only, like the official SDK. On Agents the same volume can additionally be mounted at several paths, each exposing a `subPath` of it (or the whole volume), through the CSI mount metadata `e2b.agents.kruise.io/csi-volume-config`: a JSON array of `CSIMountConfig` whose `pvName` is the volume ID. The server merges each `subPath` into the volume's CSI path, so the mounts are views into the same volume. A mount path that also appears in `WithVolumeMounts` is served by this config, not by the `volumeMount`.

```go
import agentsv1alpha1 "github.com/openkruise/agents-api/agents/v1alpha1"

csiMounts := []agentsv1alpha1.CSIMountConfig{
	{PvName: vol.VolumeID, MountPath: "/mnt/my-vol/whole"},
	{PvName: vol.VolumeID, MountPath: "/mnt/my-vol/data", SubPath: "data"},
}
raw, _ := json.Marshal(csiMounts)
metadata := map[string]string{agentsv1alpha1.AnnotationCSIVolumeConfig: string(raw)}

sb, err := e2b.Create(ctx, "code-interpreter",
	e2b.WithConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")),
	e2b.WithMetadata(metadata),
)
```

### VolumeApi

Every method accepts per-call `ConnectionConfigOption` overrides (`opts ...ConnectionConfigOption`), the counterpart of the official per-call connection opts.

| Method                                                      | Description                                                                                   |
|-------------------------------------------------------------|-----------------------------------------------------------------------------------------------|
| `Create(ctx, name, opts...) (*Volume, error)`               | Create a volume (official: `Volume.create`); accepts the Agents storage options below |
| `Connect(ctx, volumeID, opts...) (*Volume, error)`          | Connect to an existing volume by ID, resolved through `GET /volumes/{volumeID}` (official: `Volume.connect`); 404 returns `*VolumeNotFoundError` |
| `GetInfo(ctx, volumeID, opts...) (*VolumeAndToken, error)`  | Volume info + token; 404 returns `*VolumeNotFoundError` (official: `Volume.getInfo`)            |
| `List(ctx, opts...) ([]VolumeInfo, error)`                  | List all volumes; a null or empty body yields an empty list (official: `Volume.list`) |
| `Destroy(ctx, volumeID, opts...) (bool, error)`             | Delete a volume; returns `false, nil` when it does not exist (official: `Volume.destroy`)       |

Agents storage options for `Create` (the `x-e2b-kruise-volume-*` extension headers). A header left out is filled from the StorageClass annotations `e2b.agents.kruise.io/default-volume-size` and `e2b.agents.kruise.io/default-volume-access-mode` when they exist; the access mode is required, so a `Create` without either the header or the annotation fails with 400, as does an omitted size without its annotation. An explicit zero or negative size is rejected, and only StorageClasses with the `Immediate` binding mode are supported (`WaitForFirstConsumer` is rejected):

| Option                                        | Header                                     | Meaning                                                        |
|-----------------------------------------------|--------------------------------------------|----------------------------------------------------------------|
| `WithVolumeStorageClass(name)`                | `x-e2b-kruise-volume-storage-class`        | StorageClass to use; empty resolves the Agents default class   |
| `WithVolumeAccessMode(mode)`                  | `x-e2b-kruise-volume-access-mode`          | `ReadWriteOnce`, `ReadOnlyMany`, `ReadWriteMany`, `ReadWriteOncePod` |
| `WithVolumeSize(size)`                        | `x-e2b-kruise-volume-size`                 | PVC size as a Kubernetes quantity, e.g. `"10Gi"`              |
| `WithVolumeWaitSuccessSeconds(seconds)`       | `x-e2b-kruise-volume-wait-success-seconds` | How long to wait for the PVC to bind; 0 uses the server default |

```go
vol, err := volApi.Create(ctx, "my-volume",
	e2b.WithVolumeStorageClass("standard"), e2b.WithVolumeAccessMode("ReadWriteMany"), e2b.WithVolumeSize("10Gi"))
```

`Volume` holds `VolumeID`, `Name`, `Token`, `Domain` (BYOC content host) and is also constructible locally with `NewVolume(volumeID, name, token, domain string, config *ConnectionConfig)` — the official `new Volume(...)` constructor, without an API call.

### Volume Content Methods

| Method                                                                                             | Description                                                                              |
|----------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------|
| `GetInfo(ctx, path, opts...) (*VolumeEntryStat, error)`                                            | File/directory info; 404 returns `*VolumePathNotFoundError`                              |
| `Exists(ctx, path, opts...) (bool, error)`                                                        | Whether the path exists; `false, nil` when missing                                       |
| `List(ctx, path, depth, opts...) ([]VolumeEntryStat, error)`                                      | List a directory; `depth` 0 leaves the recursion depth to the server (default 1)         |
| `MakeDir(ctx, path, opts *VolumeWriteOpts, cfgOpts...) (*VolumeEntryStat, error)`                  | Create a directory; `Force` creates missing parents                                      |
| `UpdateMetadata(ctx, path, metadata VolumeMetadataOpts, opts...) (*VolumeEntryStat, error)`       | Update uid / gid / mode                                                                  |
| `Remove(ctx, path, opts...) error`                                                                | Delete a file or directory; a missing path is `*VolumePathNotFoundError`                 |
| `ReadFile(ctx, path, opts...) ([]byte, error)`                                                    | Read a file into memory; an empty file yields an empty slice                             |
| `ReadFileStream(ctx, path, opts *VolumeReadOpts, cfgOpts...) (io.ReadCloser, error)`              | Stream a file; the caller must `Close` the reader                                        |
| `WriteFile(ctx, path, data []byte, opts *VolumeWriteOpts, cfgOpts...) (*VolumeEntryStat, error)`  | Write bytes; an existing file is overwritten only when `Force` is set                    |
| `WriteFileStream(ctx, path, data io.Reader, opts *VolumeWriteOpts, cfgOpts...) (*VolumeEntryStat, error)` | Stream bytes without buffering them in memory                                       |

Options mirror the official `VolumeWriteOpts` / `VolumeMetadataOpts` / `VolumeReadOpts` (nil fields are not sent):

```go
type VolumeMetadataOpts struct {
    UID  *uint32
    GID  *uint32
    Mode *uint32
}

type VolumeWriteOpts struct {
    VolumeMetadataOpts
    Force *bool // MakeDir: create missing parents; WriteFile: overwrite an existing file
}

type VolumeReadOpts struct {
    StreamIdleTimeout *time.Duration // ReadFileStream: fail when no chunk arrives within this window; nil = file timeout (1 hour, or the request timeout passed to the call), 0 = disabled
}
```

`VolumeEntryStat` carries `Name`, `Type` (`VolumeFileTypeFile` / `VolumeFileTypeDirectory` / `VolumeFileTypeSymlink`), `Path`, `Size`, `Mode`, `UID`, `GID`, `Atime`, `Mtime`, `Ctime` and the symlink `Target`.

### Errors

Volume failures are returned as typed errors, following the official error hierarchy:

| HTTP            | Error type                                       |
|-----------------|--------------------------------------------------|
| 401             | `*AuthenticationError`                           |
| 429             | `*RateLimitError`                                |
| 503             | `*ServiceBusyError`                              |
| 404 on a volume | `*VolumeNotFoundError` (embeds `VolumeError`)     |
| 404 on a path   | `*VolumePathNotFoundError` (embeds `VolumeError`) |
| other           | `*VolumeError{StatusCode, Message}`              |

The message is the body's `message` field, falling back to the status text (`"<status>: <message>"` for `VolumeError`). Use `e2b.AsVolumeError(err)` to unwrap the embedded `VolumeError`:

```go
if _, err := vol.GetInfo(ctx, "missing.txt"); err != nil {
    var pathErr *e2b.VolumePathNotFoundError
    if errors.As(err, &pathErr) {
        // path does not exist
    }
}
if volErr, ok := e2b.AsVolumeError(err); ok {
    // any volume error (VolumeError / VolumeNotFoundError / VolumePathNotFoundError)
    fmt.Println(volErr.StatusCode, volErr.Message)
}
```

### Timeouts and Content API URL

- Metadata operations (info / list / mkdir / remove) use the request timeout (default 60s). A custom `WithHTTPClient` client is used as is for them, so its own timeouts apply.
- Buffered file read/write default to 1 hour (official: `FILE_TIMEOUT_MS`). Like the official SDK, the connection-wide `WithRequestTimeout` does not apply to file requests; only a timeout passed to the call itself (official: `opts.requestTimeoutMs`) overrides it, e.g. `vol.ReadFile(ctx, "a.txt", e2b.WithRequestTimeout(5*time.Minute))`.
- `WriteFileStream` carries no client-side timeout (official behaviour) — cancel it through `ctx`.
- `ReadFileStream` is bounded per chunk by `StreamIdleTimeout` (default: the file timeout, i.e. 1 hour or the request timeout passed to the call; `0` disables it); the request timeout only bounds the wait for the response headers. The timer only runs while a read waits for data; when it fires the read fails with a `*VolumeStreamIdleTimeoutError` (`"Stream idle for <ms>ms"`, `errors.As`), distinguishable from a caller-side `ctx` cancellation.
- The content API base URL is resolved in the official order: `WithVolumeAPIURL` / `E2B_VOLUME_API_URL` → `https://api.<volume domain>` when the volume lives on a custom (BYOC) cluster → the API URL.

Differences from the official JS SDK: `ReadFile` returns `[]byte` (the official `format: "blob"` has no Go counterpart; `text` / `bytes` both map to `ReadFile`, `stream` to `ReadFileStream`), the same as the official Python SDK.

> Platform note (OpenKruise Agents): the volume API is served only when the controller runs with `--e2b-enable-volume-api`; the current upstream does not serve the `/volumecontent` routes, returns an empty volume token, and does not return `volumeMounts` in sandbox detail/list responses, so content operations need a deployment that provides them. On Agents, `Connect` and `GetInfo` only resolve a volume by its ID (a name yields `VolumeNotFoundError`), whereas the official control plane accepts either. Mounting volumes into sandboxes works on the current upstream but needs a CSI-enabled template; the official default template name (`code-interpreter`) may not exist on a given cluster, so pick one from `GET /templates`.

---

## Command Execution (Commands)

Operate in-container processes via `sb.Commands`. Uses the envd `Process` gRPC service under the hood.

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

// Pass as optional trailing arguments: sb.Commands.ConnectToProcess(ctx, pid, runtime.ConnectOpts{Timeout: 30 * time.Second})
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
h, _ := sb.Commands.Start(ctx, "sleep 60; echo done > /tmp/result.txt", runtime.RunOpts{Timeout: 0})
fmt.Println("pid =", h.Pid())

// Disconnect drops the output subscription without killing the process;
// this client process may exit now.
h.Disconnect()

// Later, from a NEW client process: re-attach the sandbox by ID (resumes it
// if paused), then subscribe to the running command by pid and wait.
sb2, _ := e2b.Connect(ctx, sandboxID) // persist sandboxID + pid outside the process yourself
h2, _ := sb2.Commands.ConnectToProcess(ctx, pid)
res, _ := h2.Wait(nil, nil)
```

Lifecycle notes:

- `Disconnect`, a timeout, or a dropped connection only cut the output stream — the process keeps running in the sandbox. Killing is always an explicit operation (`CommandHandle.Kill` / `Commands.Kill`).
- `Wait` releases the output stream when it returns — on completion and on error alike; `Disconnect` is only needed to stop reading before the command ends.
- A non-zero exit code makes `Wait` return `*CommandExitError` alongside the result.
- Streaming stdout/stderr is delivered only to the connection that started the command; a reconnect receives no historical output. Redirect the command's output to a file and read it back with `sb.Files.Read` after reconnecting.
- To reconnect from a new client process, the sandboxID and pid must be persisted outside the process (file/DB); without them the command cannot be attached to again.

Command timeout vs sandbox lifetime — two different clocks:

| Clock | Bounds | On expiry |
|---|---|---|
| `RunOpts.Timeout` (0 = no limit) | the command's output stream | the stream fails; the process keeps running in the sandbox |
| sandbox lifetime (control plane, `e2b.WithTimeout` at creation) | the whole sandbox | the sandbox is destroyed and the background process dies with it |

A complete runnable two-phase example (background start → disconnect → reconnect from a new process → wait → read the result file → kill) is in [examples/background-command](../examples/background-command); run its reconnect phase with `-kill` to kill the reconnected process early via `CommandHandle.Kill` (surfacing envd's -1 exit for the killed process as `*CommandExitError`) instead of waiting for natural completion.

### Examples

```go
// Foreground execution + streaming output
res, err := sb.Commands.Run(ctx, "ls -la /tmp", runtime.RunOpts{
Cwd:      "/tmp",
Envs:     map[string]string{"LANG": "C"},
OnStdout: func (line string) { fmt.Print(line) },
})

// Background start + manual Kill
h, _ := sb.Commands.Start(ctx, "sleep 60")
fmt.Println("pid =", h.Pid())
h.Kill()
```

---

## Filesystem

Operate in-container files via `sb.Files`. Metadata operations use envd Filesystem gRPC; file content read/write uses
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
sb.Files.MakeDir(ctx, "/tmp/work")

entries, _ := sb.Files.List(ctx, "/tmp")
for _, e := range entries {
fmt.Printf("%s %s (%d bytes)\n", e.Type, e.Name, e.Size)
}

sb.Files.Rename(ctx, "/tmp/work", "/tmp/done")
sb.Files.Remove(ctx, "/tmp/done")

// File content read/write
sb.Files.WriteText(ctx, "/tmp/hello.txt", "Hello, World!")
content, _ := sb.Files.ReadText(ctx, "/tmp/hello.txt")
fmt.Println(content) // Hello, World!

// Stream large files (caller must Close)
rc, _ := sb.Files.ReadStream(ctx, "/tmp/large.log")
defer rc.Close()
io.Copy(os.Stdout, rc)
```
