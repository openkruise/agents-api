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
├── sandbox.go                        #   Sandbox struct: Create / Connect / Pause / Kill / CreateSnapshot / ListSnapshots
├── sandbox_api.go                   #   Low-level REST client (SandboxApi): List / GetInfo / Kill / Snapshots / ...
├── template.go                      #   TemplateApi: List / GetInfo / Delete (templates and snapshots)
├── volume.go                        #   VolumeApi (Create / Connect / List / Destroy) + Volume handle
├── errors.go                        #   Typed errors: AuthenticationError / RateLimitError / VolumeError / ...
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
| `WithCodeInterpreterPort(port int)`   | Code interpreter port, defaults to `49999`                     |
| `WithRequestTimeout(d time.Duration)` | Timeout for single requests (list/kill/sendInput); also limits how long Start/ConnectToProcess wait for a command to start. Default 60s. 0 disables single-request timeouts — the wait for a command to start then still falls back to the 60s default. `Create` on `VolumeApi` adds the server-side PVC wait to a positive timeout, so that value is a share of the whole call's budget, not a limit on it; 0 keeps `Create` without a timeout too |
| `WithHTTPClient(client *http.Client)` | Custom HTTP client for API requests                            |
| `WithHeaders(headers map[string]string)` | Additional request headers, merged over the configured ones (names compared case-insensitively); sent on the volume control plane and on envd runtime requests, not on the sandbox control plane (create/kill/list sandboxes). The Agents storage options of `VolumeApi.Create` are passed this way |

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
| `WithConfig(opts...)`        | Embed a set of `ConnectionConfigOption`      |
| `WithTimeout(seconds int32)` | Sandbox TTL, defaults to 300s               |
| `WithMetadata(map)`          | Sandbox metadata                            |
| `WithEnvVars(map)`           | Environment variables injected into sandbox |
| `WithAutoPause(bool)`        | Enable auto-pause                           |
| `WithAutoResume(*api.SandboxAutoResumeConfig)` | Auto-resume configuration        |
| `WithAllowInternetAccess(bool)` | Whether the sandbox may access the internet |
| `WithNetwork(*api.SandboxNetworkConfig)` | Network configuration (`allowPublicTraffic`, `allowOut`, `denyOut`, `maskRequestHost`) |
| `WithMcp(map)`               | MCP configuration. Has no effect on Kruise Agents |
| `WithVolumeMounts([]api.SandboxVolumeMount)` | Mount volumes into the sandbox, see [Volumes](#volumes-volumeapi--volume) |
| `WithSecure(bool)`           | **Deprecated, no-op**: Kruise Agents ignores the field, and the option no longer sets it. Kept so that existing callers keep compiling; `CreateSandboxOpts.Secure` puts the field on the wire |

### Sandbox Instance Methods

| Method                                 | Description                              |
|----------------------------------------|------------------------------------------|
| `SandboxID() string`                   | Returns the sandbox ID                   |
| `TemplateID() string`                  | Returns the template ID                  |
| `EnvdVersion() string`                 | Returns the envd version reported by the management API |
| `GetInfo(ctx) (*SandboxInfo, error)`   | Get sandbox details                      |
| `SetTimeout(ctx, timeout int32) error` | Update timeout                           |
| `Pause(ctx) (string, error)`           | Pause the sandbox                        |
| `Kill(ctx) (bool, error)`              | Destroy the sandbox                      |
| `CreateSnapshot(ctx, opts...) (*SnapshotInfo, error)` | Create a snapshot of this sandbox (see Snapshots) |
| `ListSnapshots(ctx, opts...)(*SnapshotListResult, error)` | List the snapshots created from this sandbox |
| `UpdateNetwork(ctx, network SandboxNetworkUpdate) error` | Replace the egress configuration of this sandbox (see [Network update](#network-update)) |
| `Close(ctx) error`                     | Alias for `Kill`, convenient for `defer` |

`Sandbox` embeds `*runtime.Client` and exposes four sub-modules:

- `sb.Commands` — Command execution (`*runtime.Commands`)
- `sb.Pty` — PTY sessions (`*runtime.Pty`)
- `sb.Files` — Filesystem operations (`*runtime.Filesystem`)
- `sb.CodeInterpreter` — Code interpreter (`*runtime.CodeInterpreter`)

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
| `ConnectSandbox(ctx, sandboxID, timeout int32) (*api.Sandbox, error)`       | Low-level connect API                         |
| `Pause(ctx, sandboxID) (string, error)`                                      | Pause sandbox                                 |
| `CreateSnapshot(ctx, sandboxID, opts ...CreateSnapshotOpts) (*SnapshotInfo, error)` | Create a snapshot of a sandbox          |
| `ListSnapshots(ctx, opts ...ListSnapshotsOpts) (*SnapshotListResult, error)` | List snapshots, with pagination         |
| `DeleteSnapshot(ctx, snapshotID) (bool, error)`                               | Delete a snapshot; returns `false, nil` if not found |
| `UpdateNetwork(ctx, sandboxID, network SandboxNetworkUpdate) error`          | Replace the egress configuration; 404 returns `not found` |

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

### Snapshots

A snapshot is created from a running sandbox. Its ID is then passed to `e2b.Create` in place of a template ID to
start a new sandbox from it — the counterpart of the official `sandbox.createSnapshot` / `SandboxApi.createSnapshot`.

```go
snap, err := sb.CreateSnapshot(ctx, e2b.CreateSnapshotOpts{Name: "my-snapshot"})

// List the snapshots of a sandbox. On a Sandbox the list is always scoped to
// that sandbox; on a SandboxApi it can be filtered, and paged.
page, err := sb.ListSnapshots(ctx)
page, err = api.ListSnapshots(ctx, e2b.ListSnapshotsOpts{SandboxID: sandboxID, Limit: 10, NextToken: page.NextToken})

// Start a new sandbox from the snapshot
restored, err := e2b.Create(ctx, snap.SnapshotID, e2b.WithConfig(configOpts...))

// Delete it. Like in the official SDK (SandboxApi.deleteSnapshot), deletion is a SandboxApi operation.
deleted, err := api.DeleteSnapshot(ctx, snap.SnapshotID)
```

```go
type SnapshotInfo struct {
SnapshotID string // Pass it to Create to start a sandbox from the snapshot
Names      []string
}

type SnapshotListResult struct {
Snapshots []SnapshotInfo
NextToken string // Cursor of the next page, empty when there is none
}
```

- Only the `Name` of the snapshot is accepted; the official `mode` option is not supported. Kruise Agents does not
  use the name, though: a snapshot is identified by `SnapshotID` only, and `Names` is empty in the responses.
- On Kruise Agents, deleting a snapshot that does not exist also succeeds, so `DeleteSnapshot` always returns
  `true` there (the E2B cloud answers 404, which gives `false`).

### Network update

`UpdateNetwork` replaces the egress configuration of a running sandbox — the counterpart of the official
`sandbox.update_network` / `SandboxApi.update_network`. It is available on a `Sandbox` and on a `SandboxApi`.

```go
err := sb.UpdateNetwork(ctx, e2b.SandboxNetworkUpdate{
    AllowOut: []string{"10.0.0.0/8"},
    DenyOut:  []string{"10.1.0.0/16"},
})
err = api.UpdateNetwork(ctx, sandboxID, e2b.SandboxNetworkUpdate{
    Rules: map[string][]e2b.SandboxNetworkRule{
        "example.com": {{Transform: &e2b.SandboxNetworkTransform{Headers: map[string]string{"X-Token": "secret"}}}},
    },
})
```

The configuration is replaced as a whole: every field that is left out is cleared on the server, `Rules` included — a nil and an empty map are
the same request, so the existing rules can only be kept by sending them again. Kruise Agents answers 409 while the sandbox is still being
created, 404 when it does not exist or is not in a state that allows the update, and 400 for an invalid configuration.

### Template API (TemplateApi)

`TemplateApi` lists, reads and deletes templates. A snapshot is deleted through the same operation, which is what
`SandboxApi.DeleteSnapshot` uses.

```go
templates := e2b.NewTemplateApi(e2b.NewConnectionConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")))

list, err := templates.List(ctx)                        // every template of the team, in one call
info, err := templates.GetInfo(ctx, "code-interpreter") // one template with its builds
deleted, err := templates.Delete(ctx, "my-template")    // false, nil when it is not found
```

| Method                                              | Description                                                       |
|-----------------------------------------------------|-------------------------------------------------------------------|
| `List(ctx) ([]TemplateInfo, error)`                 | List the templates of the team. Not paginated                      |
| `GetInfo(ctx, templateID) (*TemplateDetail, error)` | Get a template with its builds; 404 returns `not found`             |
| `Delete(ctx, templateID) (bool, error)`              | Delete a template or a snapshot; returns `false, nil` if not found |

`TemplateInfo` carries the template's resources, build status and usage counters (`TemplateID`, `Names`, `Public`,
`BuildStatus`, `CpuCount`, `MemoryMB`, `DiskSizeMB`, `EnvdVersion`, `BuildCount`, `SpawnCount`, `CreatedAt`,
`UpdatedAt`, `LastSpawnedAt`); `TemplateDetail` carries `TemplateID`, `Names`, `Public`, `SpawnCount`, the three
timestamps and `Builds []TemplateBuild`.

On Kruise Agents, deleting a template that does not exist also succeeds, so `Delete` always returns `true` there.

---

## Volumes (VolumeApi / Volume)

Volumes are persistent filesystems that can be mounted into sandboxes. The API follows the control plane of the official E2B SDK's `Volume`: `VolumeApi` manages the volume lifecycle on the control plane (`/volumes`), and a `Volume` instance is the handle to a volume (ID, name, token). The volume content operations of the official SDK are not part of this package: the Agents server does not serve the volume content API (`/volumecontent`), so read and write volume files through a sandbox the volume is mounted in.

Full example: [examples/volume-example](../examples/volume-example) (create → mount into a sandbox and verify → reconnect → destroy; `-keep` leaves the volume and sandbox running; `-storage-class`, `-access-mode`, `-size` and `-wait-success-seconds` set the storage headers of `Create`, otherwise the StorageClass Agents marks as its default is used; `-check-auth` also verifies the 401 mapping, for clusters with API key authentication enabled). Mounting one volume several times with different subPaths: [examples/volume-subpath-example](../examples/volume-subpath-example).

```go
volApi := e2b.NewVolumeApi(e2b.NewConnectionConfig(
	e2b.WithAPIKey("xxx"),
	e2b.WithDomain("example.com"),
))

// Create a volume. The Agents storage options go in as the raw
// x-e2b-kruise-volume-* headers through WithHeaders. Without the
// storage-class header, the StorageClass Agents marks as its default is
// used (not the Kubernetes default StorageClass).
vol, err := volApi.Create(ctx, "my-vol", e2b.WithHeaders(map[string]string{
	"x-e2b-kruise-volume-size":        "10Gi",
	"x-e2b-kruise-volume-access-mode": "ReadWriteMany",
}))
if err != nil {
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

### Mounting a volume through a credential provider (Agents)

`CSIMountConfig.Attributes` adds parameters to a single mount: the server applies them over the connection parameters of the PV for that mount (its CSI `volumeAttributes`), so only this mount is affected and the PV itself is left unchanged. Without it the mount uses the connection parameters and credentials the PV carries.

`credentialProviderName` among them names a credential provider (for example `oss-rw`, `oss-bs-rw` and `rrsa-provider` in the tests of the upstream Agents repository). The open source build of Agents does not handle this key; it is resolved by hooks that a deployment registers, and which providers and parameters are available is defined by that deployment.

### VolumeApi

Every method accepts per-call `ConnectionConfigOption` overrides (`opts ...ConnectionConfigOption`), the counterpart of the official per-call connection opts.

| Method                                                      | Description                                                                                   |
|-------------------------------------------------------------|-----------------------------------------------------------------------------------------------|
| `Create(ctx, name, opts...) (*Volume, error)`                | Create a volume (official: `Volume.create`); the Agents storage options below go in through `WithHeaders` |
| `Connect(ctx, volumeID, opts...) (*Volume, error)`          | Connect to an existing volume by ID, resolved through `GET /volumes/{volumeID}` (official: `Volume.connect`); 404 returns `*VolumeNotFoundError` |
| `GetInfo(ctx, volumeID, opts...) (*VolumeAndToken, error)`  | Volume info + token; 404 returns `*VolumeNotFoundError` (official: `Volume.getInfo`)            |
| `List(ctx, opts...) ([]VolumeInfo, error)`                  | List all volumes; a null or empty body yields an empty list (official: `Volume.list`) |
| `Destroy(ctx, volumeID, opts...) (bool, error)`             | Delete a volume; returns `false, nil` when it does not exist (official: `Volume.destroy`)       |

Agents storage options for `Create` are passed as the raw `x-e2b-kruise-volume-*` extension headers through `WithHeaders`, the Go counterpart of the official `headers` connection option — there is no dedicated option per header. A header left out is filled from the StorageClass annotations `e2b.agents.kruise.io/default-volume-size` and `e2b.agents.kruise.io/default-volume-access-mode` when they exist; the access mode is required, so a `Create` without either the header or the annotation fails with 400, as does an omitted size without its annotation. Leaving out `x-e2b-kruise-volume-storage-class` selects the StorageClass Agents marks as its default, not the Kubernetes default StorageClass: a cluster whose only default is the Kubernetes one still needs the header, otherwise `Create` fails with 400. An explicit zero or negative size is rejected, and only StorageClasses with the `Immediate` binding mode are supported (`WaitForFirstConsumer` is rejected):

| Header                                             | Meaning                                                                 |
|----------------------------------------------------|-------------------------------------------------------------------------|
| `x-e2b-kruise-volume-storage-class`                | StorageClass to use; empty resolves the class Agents marks as default (not the Kubernetes default class) |
| `x-e2b-kruise-volume-access-mode`                  | `ReadWriteOnce`, `ReadOnlyMany`, `ReadWriteMany`, `ReadWriteOncePod`   |
| `x-e2b-kruise-volume-size`                         | PVC size as a Kubernetes quantity, e.g. `"10Gi"`                       |
| `x-e2b-kruise-volume-wait-success-seconds`         | How long to wait for the PVC to bind; 0, a negative or an empty value uses the server default of 60s. A positive `WithRequestTimeout` is extended by the wait the server applies (60s by default), so `Create` does not give up before the server answers; that value is a share of the whole call's budget, not a limit on it. With `WithRequestTimeout(0)` `Create` has no client timeout and is bounded by its context only |

```go
vol, err := volApi.Create(ctx, "my-volume", e2b.WithHeaders(map[string]string{
	"x-e2b-kruise-volume-storage-class":        "standard",
	"x-e2b-kruise-volume-access-mode":          "ReadWriteMany",
	"x-e2b-kruise-volume-size":                 "10Gi",
	"x-e2b-kruise-volume-wait-success-seconds": "30",
}))
```

`WithHeaders` merges the headers over the ones configured on the connection, for that call only, and composes with the other per-call options; header names are compared case-insensitively, so a per-call header replaces a configured one with the same name in another spelling. On volume control-plane requests the authentication headers are applied last, so a header cannot override `X-API-Key`.

`Volume` holds `VolumeID`, `Name`, `Token` and `Domain` (`Token` and `Domain` are reserved by the official API and empty on Agents) and is also constructible locally with `NewVolume(volumeID, name, token, domain string, config *ConnectionConfig)` — the official `new Volume(...)` constructor, without an API call.

### Errors

Volume failures are returned as typed errors, following the error mapping of the official Python SDK (`e2b` 2.68.0):

| HTTP                 | Error type                                       |
|----------------------|--------------------------------------------------|
| 401                  | `*AuthenticationError`                           |
| 429                  | `*RateLimitError`                                |
| 503                  | `*ServiceBusyError`                              |
| 404 on a volume      | `*VolumeNotFoundError` (embeds `VolumeError`)     |
| other                | `*VolumeError{StatusCode, Message}`              |

The message of a `VolumeError` is `"<status>: <message|body>"`: the body's `message` member when the JSON body carries one (whatever its value other than null), the raw body otherwise, so an empty body gives `"<status>: "` (`e2b` 2.68.0 keeps that fallback body as bytes and renders a Python bytes literal such as `b'not json'`, which is not replicated). `VolumeNotFoundError` reads `"Volume <id> not found"`. The 401, 429 and 503 messages are `"401: Unauthorized, please check your credentials."`, `"429: Rate limit exceeded, please try again later."` and `"503: Service temporarily unavailable, please retry."`, followed by `" - <message>"` only when the message is truthy. Use `e2b.AsVolumeError(err)` to unwrap the embedded `VolumeError`:

```go
if _, err := volApi.GetInfo(ctx, "missing"); err != nil {
    var notFound *e2b.VolumeNotFoundError
    if errors.As(err, &notFound) {
        // volume does not exist
    }
}
if volErr, ok := e2b.AsVolumeError(err); ok {
    // any volume error (VolumeError / VolumeNotFoundError)
    fmt.Println(volErr.StatusCode, volErr.Message)
}
```

### Timeouts

- Control plane requests (`Create`, `Connect`, `GetInfo`, `List`, `Destroy`) are bounded by the request timeout (default 60s), per-call overridable with `WithRequestTimeout`. A custom `WithHTTPClient` client is used as is, so its own timeouts apply.

> Platform note (OpenKruise Agents): the volume API is served only when the controller runs with `--e2b-enable-volume-api`; the current upstream does not serve the `/volumecontent` routes, returns an empty volume token, and does not return `volumeMounts` in sandbox detail/list responses. The SDK therefore offers the volume control plane only; read and write volume files through a sandbox the volume is mounted in. On Agents, `Connect` and `GetInfo` only resolve a volume by its ID (a name yields `VolumeNotFoundError`), whereas the official control plane accepts either. Mounting volumes into sandboxes works on the current upstream but needs a CSI-enabled template; the official default template name (`code-interpreter`) may not exist on a given cluster, so pick one from `GET /templates`.

---

## Command Execution (Commands)

Operate in-container processes via `sb.Commands`. Uses the envd `Process` gRPC service under the hood.

### Methods

| Method                                                      | Description                                                                 |
|-------------------------------------------------------------|-----------------------------------------------------------------------------|
| `Run(ctx, cmd, opts...) (*CommandResult, error)`            | **Foreground**: run and wait for completion, returns stdout/stderr/exitCode |
| `Start(ctx, cmd, opts...) (*CommandHandle, error)`          | **Background**: returns a handle; the output callbacks run without `Wait`  |
| `List(ctx) ([]ProcessInfo, error)`                          | List all running processes                                                  |
| `Kill(ctx, pid uint32) (bool, error)`                       | Send SIGKILL to PID; returns `false, nil` if not found                      |
| `SendSignal(ctx, pid uint32, signal process.Signal) (bool, error)` | Send a signal to PID (`process.Signal_SIGNAL_SIGTERM`, ...); returns `false, nil` if not found |
| `SendStdin(ctx, pid uint32, data string) error`             | Write data to a process's stdin (one request per call)                     |
| `CloseStdin(ctx, pid uint32) error`                         | Close the process's stdin, signalling EOF. Requires envd support (see Differences below) |
| `StreamInput(ctx, pid uint32, opts ...StreamInputOpts) *CommandInputHandle` | Open an ordered input stream to a process's stdin and start feeding it |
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

// Pass as optional trailing arguments: sb.Commands.ConnectToProcess(ctx, pid, runtime.ConnectOpts{Timeout: 30 * time.Second})
```

### `CommandHandle`

Returned by `Start` / `ConnectToProcess` for interaction or waiting:

| Method                                             | Description                                                  |
|----------------------------------------------------|--------------------------------------------------------------|
| `Pid() uint32`                                     | Returns the process PID                                      |
| `Wait() (*CommandResult, error)`                   | Block until the stream ends; non-zero exit includes `*CommandExitError`. May be called more than once |
| `IsCompleted() bool`                                | Whether the end event has been received and the stream has closed since; never blocks |
| `Disconnect()`                                     | Disconnect subscription but **do not kill** process          |
| `Kill() bool`                                      | Kill the process (SIGKILL)                                   |

The handle reads the output stream on a background goroutine from the moment it is created, like the official E2B SDK:
the `RunOpts` / `ConnectOpts` callbacks are invoked as output arrives, and `Wait` only waits for the end and returns
the accumulated result. `Wait` fails — with no result — when the stream was cut before the end event: after
`Disconnect`, on `Timeout`, or on a stream error; `IsCompleted` stays `false` in all of these cases.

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
res, _ := h2.Wait()
```

Lifecycle notes:

- `Disconnect`, a timeout, or a dropped connection only cut the output stream — the process keeps running in the sandbox. Killing is always an explicit operation (`CommandHandle.Kill` / `Commands.Kill`).
- `Wait` returns when the stream ends and only waits: the output callbacks are invoked from the handle's background reader, without `Wait`. A blocked `Wait` fails once `Disconnect`, a timeout or a stream failure cuts the stream; `Disconnect` is only needed to stop reading before the command ends.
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

### Input Streams, Signals and Closing stdin

`SendStdin` sends one piece of input per request. For an interactive command, open one ordered input stream with
`StreamInput` and write to it through the returned `*CommandInputHandle`, like the official
`sandbox.commands.streamInput(pid)`:

```go
h, _ := sb.Commands.Start(ctx, "cat", runtime.RunOpts{Stdin: true})

in := sb.Commands.StreamInput(ctx, h.Pid()) // optional: StreamInputOpts{Timeout: ...}
in.Send([]byte("hello ")) // only queues the input, in call order
in.Send([]byte("world\n"))
err := in.Close()         // ends the stream and waits for the runtime to acknowledge it

// Send a signal to a running process (the same "not found" result as Kill: false, nil)
sent, _ := sb.Commands.SendSignal(ctx, h.Pid(), process.Signal_SIGNAL_SIGTERM)

// Signal EOF to a process started with Stdin: true. Requires envd support (see Differences below).
// The official SDK has this call on the command handle; here it sits next to SendStdin, which
// also addresses the process by PID.
err = sb.Commands.CloseStdin(ctx, h.Pid())
```

- `Send` returns the stream's failure once the stream failed, and an error once the handle is closed or its stream
  has ended. The bytes are copied, so the slice may be reused right after `Send`.
- `Close` may be called more than once and returns the same result. **Ending the stream does not signal EOF to the
  process**: `cat` keeps running until `CloseStdin` closes its stdin, or until it is killed. The context passed to
  `StreamInput` also bounds the stream: canceling it fails the stream.
- `StreamInputOpts.Timeout` bounds the whole input stream. Zero applies the default of 60s like the official SDK,
  a negative value disables the limit. While the stream is idle the client sends keepalives.
- `RunOpts.Tag` labels the command; `Commands.List` reports it back as `ProcessInfo.Tag`.
- `RunOpts.Stdin` must be true for the process to read the input.

---

## PTY (Pseudo-Terminal)

`sb.Pty` runs an interactive shell in a pseudo-terminal, like the official `sandbox.pty.create` /
`sandbox.pty.connect`:

```go
h, _ := sb.Pty.Create(ctx, runtime.PtyCreateOpts{
Cols:   80,
Rows:   24,
OnData: func(data []byte) { fmt.Print(string(data)) }, // the PTY's output, as it arrives
})

sb.Pty.SendInput(ctx, h.Pid(), []byte("echo hello\n"))
sb.Pty.Resize(ctx, h.Pid(), 120, 40)
h.Kill()
```

| Method                                                                 | Description                                                            |
|------------------------------------------------------------------------|------------------------------------------------------------------------|
| `Create(ctx, opts PtyCreateOpts) (*CommandHandle, error)`               | Start an interactive login shell (`/bin/bash -i -l`) in a new PTY       |
| `Connect(ctx, pid uint32, opts ...PtyConnectOpts) (*CommandHandle, error)` | Connect to a running PTY by PID (listed by `Commands.List`)         |
| `SendInput(ctx, pid uint32, data []byte) error`                         | Send input to the PTY (one request per call)                           |
| `StreamInput(ctx, pid uint32, opts ...StreamInputOpts) *CommandInputHandle` | Open an ordered input stream to the PTY (same handle as for stdin) |
| `Resize(ctx, pid uint32, cols, rows uint16) error`                      | Resize the terminal                                                      |
| `Kill(ctx, pid uint32) (bool, error)`                                   | Kill the PTY with SIGKILL; returns `false, nil` if not found            |

The PTY's output is one stream of bytes delivered to `PtyCreateOpts.OnData` / `PtyConnectOpts.OnData`; it goes neither
to the stdout callbacks nor to the `Wait` result. The returned `CommandHandle` is the handle of the shell process
(`Pid`, `Wait`, `IsCompleted`, `Disconnect`, `Kill`). The options and a complete example are documented in the
[Runtime SDK PTY section](https://github.com/openkruise/agents-api/blob/master/runtime/README.md#pty-pseudo-terminal).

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
| `WatchDir(ctx, path, onEvent, opts ...WatchOpts) (*WatchHandle, error)` | Watch a directory for changes and call `onEvent` for each one |

As in the official E2B Python SDK 2.68.0, `Rename` and `GetInfo` return an empty `EntryInfo`, rather than an error,
when the server does not return the information of the file or directory. The `Type` of that entry is empty.

`WatchDir` reports the changes of a directory to a callback from a background goroutine, until the watch ends:

```go
exited := make(chan error, 1)
watch, err := sb.Files.WatchDir(ctx, "/tmp/work", func(e runtime.FilesystemEvent) {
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

The options (`WatchOpts`), the event types and the way a watch ends are documented in the
[Runtime SDK Directory Watching section](https://github.com/openkruise/agents-api/blob/master/runtime/README.md#directory-watching).
`WatchDir` takes neither `include_entry` nor `allow_network_mounts`.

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

---

## Differences with the official E2B SDK on Kruise Agents

The API follows the official E2B SDK; the reference taken for this version is the official E2B Python SDK 2.68.0.
What Kruise Agents does not support behaves as follows there (against the E2B cloud the official behaviour applies):

| Official SDK                                                    | On Kruise Agents                                                                                                    |
|-----------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------|
| `secure` (`WithSecure`, deprecated)                              | Ignored: Kruise Agents ignores the field; `WithSecure` no longer sends it                        |
| `mcp` (`WithMcp`)                                               | No effect                                                                                                            |
| `network.allowPublicTraffic` (`WithNetwork`)                    | No effect                                                                                                            |
| `network.maskRequestHost` (`WithNetwork`)                       | Rejected with 400 as soon as it is set                                                                               |
| `egressProxy`                                                   | Rejected with 400 as soon as it is set. It cannot be set through this SDK: `api.SandboxNetworkConfig` has no such field |
| `commands.closeStdin` (`Commands.CloseStdin`)                   | Depends on the sandbox's envd — see below |
| `sandbox.updateNetwork` (`UpdateNetwork`, `allow_internet_access`) | Applied only to sandboxes created with the network-policy annotation; ignored on sandboxes managed through the legacy TrafficPolicy backend. `allowOut`, `denyOut` and `rules` are applied in both cases |
| Endpoints without a route on Kruise Agents (volume content operations) | 404                                                                                          |

- **`Commands.CloseStdin` requires envd support.** On Kruise Agents, availability depends on whether the envd running
  in the target sandbox implements the `CloseStdin` RPC. If it does not, the call fails without signalling EOF.
  Ending an input stream with `CommandInputHandle.Close` does not signal EOF, regardless of RPC support.
  The official E2B Python SDK 2.68.0 also refuses the call when the envd version reported by the management API
  is below 0.5.2. This SDK does not check that version: Kruise Agents reports a fixed value there (`0.2.10` for
  a sandbox, `0.1.1` for a template) that does not follow the envd actually running in the sandbox, so the check
  would reject every sandbox.
- **The time limits of the new streams default to 60 seconds.** `PtyCreateOpts.Timeout`,
  `PtyConnectOpts.Timeout`, `StreamInputOpts.Timeout` and `WatchOpts.Timeout` follow the official default: zero
  applies 60s, a negative value disables the limit (the official SDKs take 0 for "no limit"). `RunOpts.Timeout`
  and `ConnectOpts.Timeout` keep their own rule: zero means no limit.
- **`RequestTimeout` of the new streams has no value that disables the wait.** `PtyCreateOpts.RequestTimeout`,
  `PtyConnectOpts.RequestTimeout` and `WatchOpts.RequestTimeout` fall back to the client-level request timeout (60s by
  default) when zero or negative, like `RunOpts.RequestTimeout`. The Java SDK differs: there `requestTimeoutMs(0)`
  disables the wait and a negative value throws `IllegalArgumentException`.
- **`Keepalive-Ping-Interval` is sent on the new streams only**: PTY create/connect, the input streams and the
  directory watch. The existing `run`, `start` and `connect` requests do not send it yet.
- **`WatchDir` takes neither `include_entry` nor `allow_network_mounts`.**
- **Snapshots and templates.** `DeleteSnapshot` and `TemplateApi.Delete` always return `true` on Kruise Agents,
  also when the snapshot or template does not exist. `TemplateApi.List` returns every template in one call, as
  Kruise Agents does not paginate templates. `List` and `GetInfo` read through `/templates`, where the official SDK
  uses `/v2/templates`. Snapshot creation takes a `Name` only, not the official `mode`.
- **Template builds and `/v2/templates` are not wrapped by this SDK.** Kruise Agents master serves these routes
  (template reserve and build, build status, file upload, the paginated `GET /v2/templates` and template aliases);
  Kruise Agents versions without them answer 404. `TemplateApi` keeps reading `/templates`.
