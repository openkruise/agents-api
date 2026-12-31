# Changelog

All notable changes to the Go and Java e2b/runtime SDKs are documented in
this file. The format is based on [Keep a Changelog](https://keepachangelog.com/).

## [Unreleased]

### Breaking changes

- **Go — `CommandHandle.Wait()` no longer takes output callbacks**
  (`runtime/command_handle.go`). It went from `Wait(onStdout, onStderr)` to
  `Wait()`. Like the official E2B SDK, the handle now reads the output stream
  on a background goroutine from the moment `Commands.Start` /
  `Commands.ConnectToProcess` return: the callbacks are given once, at start
  or connect time, and are invoked as output arrives, without `Wait` being
  called. `Wait` only waits for the end and returns the accumulated result.
  Callers passing callbacks to `Wait` must pass them as `RunOpts.OnStdout` /
  `RunOpts.OnStderr` (or `ConnectOpts.OnStdout` / `ConnectOpts.OnStderr`)
  instead.
  - As a consequence `RunOpts.OnStdout` / `OnStderr` now also apply to
    `Commands.Start` (previously they were documented for `Run` only).
  - `Wait` may be called more than once and returns the same result or error
    each time.
  - `Wait` returns no result when the stream was cut before the end event —
    after `Disconnect`, when the per-call `Timeout` fired, or on a stream
    error. Once the end event has been received the command is finished:
    a `Disconnect` or `Timeout` landing between the end event and the
    stream's close does not discard the result. `CommandHandle.IsCompleted()`
    tells a finished command from a cut stream.
- **Go — `runtime.RunOpts.Background` field removed** (`runtime/commands.go`).
  The field was declared but never read by `Start`/`Run`/`Wait` — a no-op
  documented as "reserved". Foreground/background behavior is expressed by
  the method choice: `Commands.Run` waits for completion, `Commands.Start`
  returns a `CommandHandle`. Code compiled against `v0.4.0-alpha3` through
  `v0.6.0-alpha2` that references the field must drop it to compile against
  this version. The field had no runtime effect, so no behavioral migration
  is needed.
- **Java — `CommandHandle.waitForCompletion()` now throws on truncated
  streams** (`runtime/java .../commands/CommandHandle.java`). When the
  command stream ends without an end event, it previously returned the
  partial output silently; it now throws a `SandboxException` describing
  the truncation (canceled, failed, or ended without an end event). This
  matches the official E2B `wait()` contract. The foreground
  `Commands.run(String)` and `Commands.run(String, RunOptions)` overloads
  delegate to `waitForCompletion()`, so they propagate the same
  `SandboxException`. Consumers relying on partial
  results from broken streams must handle the exception.
- **Java — `CommandHandle.waitForCompletion()` now throws
  `CommandExitException` on non-zero exit codes** (`runtime/java
  .../commands/CommandHandle.java`, new class `CommandExitException`).
  The official E2B SDKs throw on non-zero exits (Python
  `CommandExitException`, JS `CommandExitError`); the Go SDK of this
  repository returns `CommandExitError`. The Java side previously
  returned the result for any completed command. The exception carries
  the full result (stdout, stderr, exit code) via getters, matching the
  Go shape. The foreground `Commands.run(String)` and
  `Commands.run(String, RunOptions)` overloads delegate to
  `waitForCompletion()`, so they throw `CommandExitException` on a
  non-zero exit as well. Consumers reading the exit code from the
  returned result — including from `run()` — must catch the exception
  instead.
- **Go — `runtime.NewCommandHandle` and `runtime.NewCommandHandleFromConnect`
  gain a `cancelStream func()` parameter** (`runtime/command_handle.go`). The
  exported constructors went from three to four parameters so the handle can
  release the child context the output stream runs on when `Wait` completes or
  `Disconnect` is called; without it `Disconnect` could not stop an idle
  stream. Source-level break for external callers constructing handles
  directly; the supported path — `Commands.Start` / `Commands.ConnectToProcess`
  — is unaffected.
- **Go — volume error messages changed** (`e2b/volume.go`). Relative to
  `v0.7.0-alpha2`, the 401, 429 and 503 messages of the volume control plane
  start with the status code and end with a period
  (`"401: Unauthorized, please check your credentials."`,
  `"429: Rate limit exceeded, please try again later."` and
  `"503: Service temporarily unavailable, please retry."`), followed by
  `" - <message>"` only when the body carries a truthy `message` instead
  of always. The message of any other error is `"<status>: <message|body>"`
  — the body's `message` member, or the raw body when it is absent or
  null — so an empty body gives `"<status>: "` where it used to give the
  status text (`"500: Internal Server Error"`). This follows the official
  Python SDK (`e2b` 2.68.0); callers that match on these strings must match
  the new formats.

### Added

- Go: E2B Volume support in the `e2b` package (`e2b/volume.go`,
  `e2b/errors.go`). The public shape follows the official E2B Python SDK
  (`e2b` 2.68.0);
  where the OpenKruise Agents control plane differs, the SDK follows
  Agents.
  - `VolumeApi` — control plane: `Create`, `Connect`, `GetInfo`, `List`,
    `Destroy`. Every method accepts per-call `ConnectionConfigOption`s.
    `Connect` returns a `*Volume` and `GetInfo` the raw `*VolumeAndToken`;
    both resolve the volume through `GET /volumes/{volumeID}`, like
    `Destroy`, by its `volumeID` (not by name).
  - `Volume`: the handle to a volume (`VolumeID`, `Name`, `Token`,
    `Domain`), obtained from `VolumeApi.Create`/`Connect` or built locally
    with `NewVolume`. The volume content operations of the official SDK
    (reading, writing and listing files) are not part of this release: the
    Agents server does not serve the volume content API (`/volumecontent`)
    yet, so they will be added together with those routes.
    `VolumeApi.List` returns `[]VolumeInfo` and yields an empty slice when
    the response body is `null` or empty (any 2xx status).
  - Errors: `VolumeError` (with `StatusCode` and `Message`) and
    `VolumeNotFoundError`; 401 and 429 map to the new `AuthenticationError`
    and `RateLimitError`, which this change introduces for the volume surface
    (the sandbox paths keep their existing `fmt.Errorf` errors). The error
    mapping and the message formats follow the official Python SDK
    (`e2b` 2.68.0): 503 maps to `ServiceBusyError`, and a message is
    `"<status>: <message|body>"`.
  - Storage options for `Create` are passed as the raw Agents
    `x-e2b-kruise-volume-*` headers through the new `WithHeaders`
    connection option (the Go counterpart of the official `headers`
    connection option: `x-e2b-kruise-volume-size`, `-storage-class`,
    `-access-mode`, `-wait-success-seconds`); a header left out is omitted, and header names are compared case-insensitively, so a per-call header replaces a configured one with the same name in another spelling. The headers are sent on the volume control plane and on envd runtime requests, not on the sandbox control plane; on runtime requests the custom names are lower-cased and replace the default headers that differ from them in case only (such as `E2b-Sandbox-Port`, or `authorization` over `Authorization`), so none of them is sent twice. The server fills an omitted size or access
    mode only from the StorageClass annotations
    `e2b.agents.kruise.io/default-volume-size` and
    `e2b.agents.kruise.io/default-volume-access-mode`; a positive request
    timeout of `Create` is extended by the PVC wait the server applies (its
    default of 60s when `x-e2b-kruise-volume-wait-success-seconds` is omitted,
    empty or not positive, the header value otherwise), so the call outlives
    the server-side wait and the caller still learns the volume ID to clean
    it up. That timeout is a share of the whole call rather than a limit on
    it, and a zero one keeps `Create` without a timeout as before. The access mode is
    required: a `Create` without either the header or the annotation fails
    with 400. Only `Immediate`-binding StorageClasses are supported.
  - Two runnable examples: `examples/volume-example` (create → mount into
    a sandbox → reconnect by ID → destroy) and
    `examples/volume-subpath-example` (the same volume mounted three times
    through different subPaths). Both pick a CSI-enabled template from
    `GET /templates` when `E2B_TEMPLATE` is unset, since volume mounts
    need one and the official default template name may not exist on a
    given Agents cluster. Both take the storage options as optional flags
    (`-storage-class`, `-access-mode`, `-size`, `-wait-success-seconds`);
    without them the volume is created from the StorageClass Agents marks
    as default (not the Kubernetes default StorageClass). `volume-example`
    checks the 401 mapping only with `-check-auth`, since a cluster with API
    key authentication disabled handles an invalid key as an anonymous user.
- Go: PTY support, following `sandbox.pty` of the official E2B Python SDK
  2.68.0 (`runtime/pty.go`).
  `Client.Pty` (`*Pty`, also reachable as `sb.Pty` on an e2b `Sandbox`) exposes
  `Create(ctx, PtyCreateOpts)` — an interactive login shell (`/bin/bash -i -l`)
  in a new pseudo-terminal —, `Connect(ctx, pid, PtyConnectOpts)`, `SendInput`,
  `StreamInput`, `Resize` and `Kill`. The PTY output is delivered to
  `PtyCreateOpts.OnData` / `PtyConnectOpts.OnData` as it arrives; `Create` and
  `Connect` return the `CommandHandle` of the shell process.
- Go: streaming stdin, following `stream_input` of the official E2B Python
  SDK 2.68.0 (`runtime/input_handle.go`). `Commands.StreamInput(ctx, pid, opts...)` and
  `Pty.StreamInput(ctx, pid, opts...)` open an ordered input stream and return
  a `*CommandInputHandle`: `Send([]byte)` queues input in call order, `Close()`
  ends the stream. Ending the stream does not signal EOF to the process —
  `Commands.CloseStdin(ctx, pid)` does (see Known limitations for Kruise
  Agents). `Commands.SendSignal(ctx, pid, signal)` sends a signal to a process.
  The official E2B Python SDK 2.68.0 offers `send_stdin` and `close_stdin` on
  both `commands` and the command handle; this SDK keeps them on `Commands`
  only, next to `SendStdin`, since they address the process by PID.
- Go: `RunOpts.Tag` labels a command; `Commands.List` reports it back as
  `ProcessInfo.Tag`. (The official E2B Python SDK 2.68.0 has no `tag`
  parameter on `run()`; its `list()` reports the tag.)
- Go: `Filesystem.WatchDir(ctx, path, onEvent, opts...)` (`runtime/watch.go`)
  — watch a directory for changes, as the official E2B Python SDK 2.68.0
  `watch_dir` does. Events (`FilesystemEvent{Name, Type}`: chmod, create,
  remove, rename, write) are delivered to the callback from a background
  goroutine until the watch ends; `WatchOpts` takes `Recursive`, `Timeout`,
  `RequestTimeout` and `OnExit`; `WatchHandle.Stop()` ends the watch.
- Go: the new streams send the `Keepalive-Ping-Interval` header of the
  official E2B Python SDK 2.68.0 (50 seconds) and stay alive with periodic
  pings while idle: PTY create/connect, the input streams and the directory
  watch. See Changed for their time limits.
- Go: `CommandHandle.IsCompleted()`.
- Go: snapshot and template management in the e2b package, following the
  official E2B Python SDK 2.68.0:
  - `SandboxApi.CreateSnapshot`, `SandboxApi.ListSnapshots` (paged) and
    `SandboxApi.DeleteSnapshot`; `Sandbox.CreateSnapshot` and
    `Sandbox.ListSnapshots` (always scoped to that sandbox). A snapshot ID is
    passed to `e2b.Create` in place of a template ID.
  - `TemplateApi` (`e2b.NewTemplateApi`): `List`, `GetInfo` and `Delete` for
    templates; `SandboxApi.DeleteSnapshot` deletes through the same endpoint.
    The `Template` class of the Python SDK 2.68.0 only builds templates — it
    has no list, get or delete — so the shape of `TemplateApi` follows this
    SDK's conventions.
  - `Sandbox.EnvdVersion()`.
- `SandboxApi.UpdateNetwork(ctx, sandboxID, SandboxNetworkUpdate)` and
  `Sandbox.UpdateNetwork(ctx, network)`, the counterpart of `update_network`
  in the official E2B Python SDK 2.68.0. The configuration replaces the whole
  egress configuration: every field that is left out is cleared, `Rules`
  included — a nil and an empty map are the same request (`omitempty` drops
  both), so the existing rules can only be kept by sending them again. The
  generated client has no method for this endpoint, so the request is sent
  directly, like the template reads. A missing sandbox is reported as
  `sandbox <id> not found`; other failures carry the status and the message
  of the response.
- Go: documentation and examples for the additions above. The four Go READMEs
  (runtime and e2b, English and Chinese) document the PTY, the input streams,
  signals and `CloseStdin`, directory watching, snapshots and templates, and
  a "Differences with the official E2B SDK" section: what differs from the
  official SDK, and how fields and endpoints that Kruise Agents does not
  support behave there. `examples/e2b-example` gained the matching steps,
  including the time limits and the keepalive of the streams, the connect
  callbacks and the sandbox-level snapshot API, and the network update
  (step 13);
  `examples/runtime-example` no longer repeats the command steps of the e2b
  example. `examples/e2b-example` takes its connection settings from the same
  environment variables as the other Go examples: `E2B_PROTOCOL` (now
  defaulting to `private`; set `native` for subdomain-based routing, the
  previous fixed setting), `E2B_SCHEME` and `SSL_CERT_FILE` (trusted as the CA
  bundle for https).
- Java: the first behavior test suite for the command paths
  (`CommandsTest`, runtime/java and its embedded copy in e2b/java). An
  in-process mock envd speaking the same Connect Protocol wire format as
  the Go-side httptest suites locks in: truncated streams fail loudly,
  failed waits are sticky, kill() stays usable after a failed wait,
  non-zero exit codes throw with the result attached, the wait for a
  command to start is bounded for both Start and Connect, and
  `disconnect()` never issues a kill.
- Java: PTY support, following `sandbox.pty` of the official E2B Python SDK
  2.68.0 (`commands/Pty.java`; `RuntimeClient.pty`, also reachable as `sandbox.pty`
  on an e2b `Sandbox`). `create(PtyCreateOptions)` starts an interactive
  login shell (`/bin/bash -i -l`) in a new pseudo-terminal, `connect(pid,
  PtyConnectOptions)` attaches to a running one; both return the
  `CommandHandle` of the shell process. `sendInput(pid, byte[])` sends one
  piece of input per request, `resize(pid, cols, rows)` resizes the
  terminal, `kill(pid)` kills the shell. The options carry `cols`, `rows`,
  `onData` (the PTY's output, as bytes, as it arrives), `timeoutMs`,
  `requestTimeoutMs`, `user`, `envs` and `cwd`.
- Java: streaming stdin, following `stream_input` of the official E2B Python
  SDK 2.68.0 (`commands/CommandInputHandle.java`). `Commands.streamInput(pid)` /
  `streamInput(pid, StreamInputOpts)` and `Pty.streamInput(...)` open an
  ordered input stream and return a `CommandInputHandle`: `send(byte[])` /
  `send(String)` queue input in call order, `close()` ends the stream and
  waits for the runtime to acknowledge it. Ending the stream does not
  signal EOF to the process — `Commands.closeStdin(pid)` does (see Known
  limitations for Kruise Agents). `Commands.sendSignal(pid, Signal)` sends
  a signal to a process. The official E2B Python SDK 2.68.0 offers `send_stdin`
  and `close_stdin` on both `commands` and the command handle; this SDK keeps
  them on `Commands` only, next to `sendInput`, since they address the process
  by PID.
- Java: `RunOptions.tag(String)` labels a command; `Commands.list()`
  reports it back as `ProcessInfo.getTag()`. (The official E2B Python SDK
  2.68.0 has no `tag` parameter on `run()`; its `list()` reports the tag.)
- Java: `ConnectOptions.onStdout` / `onStderr` — the reconnect callbacks of
  `connect(pid, ConnectOptions)`, the counterparts of `RunOptions.onStdout`
  / `onStderr`.
- Java: `Filesystem.WatchOptions` and `watchDir(path, WatchOptions)`:
  `recursive`, `timeoutMs`, `requestTimeoutMs`, `onEvent` and `onExit`
  (called exactly once with the error that ended the watch, or `null`
  after `stop()`). The two existing `watchDir` overloads are unchanged.
- Java: `Filesystem.rename(oldPath, newPath)` returns the `EntryInfo` of
  the renamed entry, like the Go `Filesystem.Rename`. `move` is kept as a
  deprecated alias (see Deprecated).
- Java: snapshot and template management in the e2b package, following the
  official E2B Python SDK 2.68.0:
  - `SandboxApi.createSnapshot(sandboxID[, name])` (Kruise Agents accepts the
    name but does not use it: a snapshot is identified by its ID only, and
    `SnapshotInfo.getNames()` is empty),
    `SandboxApi.listSnapshots(sandboxID[, nextToken, limit])` (paged, returns
    `SnapshotListResult` with `getSnapshots()` and `getNextToken()`) and
    `SandboxApi.deleteSnapshot`;
    `Sandbox.createSnapshot(name)`, `Sandbox.listSnapshots()` and
    `Sandbox.listSnapshots(nextToken, limit)`
    (always scoped to that sandbox; the management API returns at most 100
    snapshots per page, `nextToken` is the cursor of the next page, and a
    blank `nextToken` or a `limit` of zero or less is left out of the request
    like `null`, like the Go SDK; the
    official `name` filter is not supported, as Kruise Agents does not filter
    snapshots by name. A sandbox without snapshots, or one that does not
    exist, gives an empty list: Kruise Agents answers 200 there, as for the Go
    `ListSnapshots`). A snapshot ID is passed to `SandboxApi.create` in place
    of a template ID. `createSnapshot` reports a missing sandbox (404) as
    `SandboxNotFoundException`.
  - `TemplateApi(ConnectionConfig)`: `list()`, `getInfo(templateID)` and
    `delete(templateID)` for templates; `SandboxApi.deleteSnapshot` deletes
    through the same endpoint. The `Template` class of the official E2B
    Python SDK 2.68.0 only builds templates, so the shape of `TemplateApi`
    follows this SDK's conventions.
- Java: `SandboxApi.updateNetwork(sandboxID, SandboxNetworkUpdateConfig)`,
  the counterpart of `update_network` on `Sandbox` in the official E2B
  Python SDK 2.68.0. The configuration replaces the whole egress
  configuration: every call carries
  `rules`, so the layer-7 rules that are not repeated are removed. A
  missing sandbox is reported as `SandboxNotFoundException`; a 409 (sandbox
  still being created) is thrown as the generated `ApiException`.
- Java: the new streams send the `Keepalive-Ping-Interval` header of the
  official E2B Python SDK 2.68.0 (50 seconds) and stay alive with periodic
  pings while idle: PTY create/connect, the input streams and the directory
  watch. See Changed for their time limits.
- Java: behavior tests for the additions above. `CommandsTest` (runtime/java
  and its embedded copy in e2b/java) grew to 42 cases — the callbacks of
  `runBackground` / `connect` fire without a wait, the tag is sent, and the
  PTY and the input streams speak the right service and method, keep the
  send order, reject a send after close and report a failure or a timeout
  through `close()`; the new `FilesystemTest` (15 cases) covers `rename`,
  `getInfo` and the directory watch, including the end of a watch on
  `stop()`, on a timeout and on a server error; the new e2b management-plane
  suite (`ManagementMockServer`, `SandboxApiTest`, `TemplateApiTest`) pins
  the requests and the error mapping of snapshots, templates and the network
  update against an in-process stand-in for the management API.
- Java: documentation and examples for the additions above. The four Java
  READMEs (runtime package and e2b, English and Chinese) document the PTY,
  the input streams, signals and `closeStdin`, directory watching, and — in
  the e2b READMEs — snapshots, templates, the network update and a
  "Differences with the official E2B SDK" section. The existing examples
  gained the matching steps: `SandboxCommandsExample` the PTY session and
  the command streaming (the same steps 8 and 9 as the Go `e2b-example`),
  `SandboxFilesExample` `rename` and the directory watch (step 10), and
  `SandboxApiManagerExample` snapshots and templates (the same steps 11 and
  12 as the Go `e2b-example`) and the network update (step 13, the same step
  as in the Go `e2b-example`).
- Java: the volume control plane (`e2b/java`, `VolumeApi` with `Volume`,
  `VolumeInfo`, `VolumeAndToken` and the `VolumeException` hierarchy), the
  counterpart of the Go `VolumeApi`: `create`, `connect`, `getInfo`, `list`
  and `destroy` on `/volumes`, looked up by volume ID. The Agents storage
  options are passed to `create(String, Map<String, String>)` as the raw
  `x-e2b-kruise-volume-*` headers; they replace configured headers of the
  same name, compared case-insensitively, and are sent with that call only.
  A positive `requestTimeoutMs` of `create` is extended by the PVC wait the
  server applies (its default of 60s when
  `x-e2b-kruise-volume-wait-success-seconds` is omitted, empty or not
  positive); a zero one keeps `create` without a timeout. A 404 on
  `connect`/`getInfo` throws `VolumeNotFoundException` and `destroy` returns
  `false` instead; 401, 429 and 503 map to `VolumeAuthenticationException`,
  `VolumeRateLimitException` and `VolumeServiceBusyException`, every other
  status to `VolumeException`, with the message formats of the official
  Python SDK (`e2b` 2.68.0). Two examples
  in `io.openkruise.agents.client.examples`, `SandboxVolumeExample` (list →
  error mapping → create → mount two volumes into one sandbox and check
  their isolation → reconnect by ID → destroy) and
  `SandboxVolumeSubPathExample` (the same volume mounted three times through
  different subPaths), the counterparts of the Go `examples/volume-example`
  and `examples/volume-subpath-example`; the storage headers come from the
  `E2B_VOLUME_*` environment variables. The volume
  content operations of the official SDK are not included, as on the Go side.
- Go: `Commands.StreamRPC` field and `NewCommandsWithStreaming` constructor
  — the entry points for the streaming-client split behind the
  Start/ConnectToProcess migration (see Fixed). `Commands` now carries a
  second client dedicated to server-streaming RPCs (no overall HTTP
  timeout); `NewCommands` keeps its signature and wires the same client
  into both roles, so existing callers are unaffected, and a struct
  literal without `StreamRPC` falls back to `Rpc` instead of panicking.
- Per-command options aligning with the official E2B `CommandStartOpts`:
  - `RunOpts.Shell` (Go) — override the default `/bin/bash` shell. New in
    Go; aligns with the existing Java `RunOptions.shell()`, which shipped
    with #62 (run-as-user) and is unchanged in this release.
  - `RunOpts.Timeout` (Go) / `RunOptions.timeoutMs` (Java) — limit the whole
    command stream; on expiry the stream is cut with a clear error while the
    process keeps running in the sandbox. Zero or unset means no limit (the
    official SDK defaults to 60s; set it explicitly if you want that);
    Java accepts `timeoutMs(0)` as the explicit no-limit form, matching the
    official `timeout_to_ms`.
  - `RunOpts.RequestTimeout` (Go) / `RunOptions.requestTimeoutMs` (Java) —
    limit the wait for the command to start; falls back to the client-level
    request timeout. Java: `0` disables the wait, matching the official
    explicit-disable semantics. Go: zero falls back to the client level
    and there is no explicit-disable value; to relax the wait, set
    `RequestTimeout` itself to a larger value (a context deadline does
    not affect this wait). Note: a client-level request timeout of
    zero disables the timeout for single requests (Go), while the wait
    for a command to start still falls back to its default — see
    `WithRequestTimeout`.
  - `CommandHandle.disconnect()` (Java) — stop reading command output
    without killing the process, the same operation the official E2B
    handle exposes as `disconnect()` (the Go SDK names it
    `CommandHandle.Disconnect()`). Dropped-stream waits fail with a
    distinct disconnected-stream error.
  - Per-connect options: `ConnectOpts` (Go) / `Commands.ConnectOptions`
    (Java) — the official E2B `connect` offers the same two per-call
    limits as `start`, and previously only the client-level request
    timeout applied to the connect path. `ConnectOpts.RequestTimeout` /
    `ConnectOptions.requestTimeoutMs` bound the wait for the connect
    start event (Go zero falls back to the client level; Java `0`
    disables the wait, matching the Start path), and
    `ConnectOpts.Timeout` / `ConnectOptions.timeoutMs` bound the whole
    connect stream — previously the connect stream had no overall limit
    at all (zero or unset keeps it unlimited on both sides). On expiry
    the stream is cut with a clear error naming the
    option while the process keeps running in the sandbox.
- Go: background command documentation and a complete two-phase example.
  A "Background Commands" section in the four Go READMEs (runtime and e2b,
  English and Chinese) documents `Commands.Start` as the equivalent of the
  official E2B `commands.run(cmd, background=True)` (with `Run` as the
  blocking convenience, and `Disconnect`/`ConnectToProcess` as the
  lifecycle counterparts of the official `disconnect()`/`connect(pid)`),
  the no-historical-output-on-reconnect
  rule (redirect the command's output to a file and read it back via
  `Files.Read`), sandboxID + pid persistence for cross-process reconnection,
  and the command-timeout (`RunOpts.Timeout`, 0 = no limit) vs
  sandbox-lifetime distinction. The new runnable example
  `examples/background-command` covers background start → immediate return
  → disconnect → reconnect from a new client process → wait → read the
  result file → kill (with `-kill`, the reconnected process is killed early
  via `CommandHandle.Kill`, surfacing envd's -1 exit for the killed process
  as `*CommandExitError`). It runs against any environment via the E2B_*
  variables (default template `code-interpreter`, private path-gateway
  routing; SSL_CERT_FILE enables https against self-signed CAs):
  `./background-command -phase start`, then `-phase reconnect` (or
  `-phase reconnect -kill`) from a new process within the 600s sandbox
  lifetime.
  Documentation and example only — no SDK API or behavior change.
- Java: background command documentation and a complete two-phase example.
  A "Background Commands" section in the four Java READMEs (runtime package
  and e2b, English and Chinese) documents `runBackground` as the
  equivalent of the official E2B `commands.run(cmd, background=True)`
  (with `run` as the blocking convenience, and `disconnect()`/`connect(pid)`
  as the lifecycle counterparts of the official
  `disconnect()`/`connect(pid)`), the no-historical-output-on-reconnect
  rule (redirect the command's output to a file and read it back via
  `Filesystem.readText`), sandboxID + pid persistence for cross-process
  reconnection, and the command-timeout (`RunOptions.timeoutMs`, 0 = no
  limit) vs sandbox-lifetime distinction. The new runnable example
  `SandboxBackgroundCommandExample` (in the e2b module's examples) covers
  the same lifecycle — background start → immediate return → disconnect →
  reconnect from a new JVM process → wait → read the result file → kill
  (with `-kill`, the reconnected process is killed early via
  `CommandHandle.kill()`; a killed process reports exit code -1 — the SDK
  synthesizes -1 on the kill path and envd itself reports -1 for a
  SIGKILL). The result-file read also demonstrates the new files user
  semantics: without `BG_READ_USER` no username is sent and envd's default
  user runs the read. It runs against any environment via the same E2B_*
  variables (default template `code-interpreter`, private path-gateway
  routing; SSL_CERT_FILE enables https against self-signed CAs) with the
  prebuilt jar: `java -cp "agents-client-e2b-0.6.0.jar:lib/*"
  io.openkruise.agents.client.examples.SandboxBackgroundCommandExample
  start`, then `reconnect` (or `reconnect -kill`) from a new JVM within
  the 600s sandbox lifetime. Documentation and example only — no SDK API
  or behavior change.

### Changed

- Go: the time limits of the new streams default to 60 seconds, as in the
  official E2B Python SDK 2.68.0: `PtyCreateOpts.Timeout`, `PtyConnectOpts.Timeout`,
  `StreamInputOpts.Timeout` and `WatchOpts.Timeout` apply 60s when left at
  zero, and a negative value disables the limit (the official SDKs take 0 for
  "no limit"; a zero `time.Duration` cannot be told apart from an unset option
  in Go). `RunOpts.Timeout` and `ConnectOpts.Timeout` keep their rule: zero
  means no limit.
- Go: `e2b.WithSecure` is deprecated and is a no-op: the create request no
  longer carries the `secure` field it used to set. Kruise Agents ignores
  the field; the option is kept so that existing callers keep compiling, and
  `CreateSandboxOpts.Secure` remains for putting the field on the wire.
- Go: `Filesystem` `Read`/`ReadText`/`ReadStream`/`Write`/`WriteText` no
  longer send a hardcoded `username=node` when no user is passed. Aligned
  with the official E2B SDKs: the `username` query parameter is sent only
  when a user is explicitly provided, and envd runs the operation as its
  configured default user otherwise. Fixes 401 `unknown user node` errors
  on sandbox images without a `node` user. (The official fallback to
  `user` for envd < 0.4.0 is not implemented — every envd version
  supported here has a default user.)
- Java: `Filesystem` `read`/`readText`/`readStream`/`readTextStream`/
  `write`/`writeText` no longer default to a hardcoded `username=root`.
  Aligned with the official E2B SDKs (and with the Go change above): the
  `username` query parameter is sent only when a user is explicitly
  provided, and envd runs the operation as its configured default user
  otherwise. The now-unused `EnvdMethods.DEFAULT_USERNAME` constant is
  removed. (The official fallback to `user` for envd < 0.4.0 is not
  implemented — every envd version supported here has a default user.)
- Java: the output callbacks are dispatched on a background thread. Like the
  Go SDK and the official E2B SDK, the handle now reads the output stream
  from the moment `runBackground()` / `connect()` return: `RunOptions.onStdout`
  / `onStderr` and `ConnectOptions.onStdout` / `onStderr` are invoked as
  output arrives, without `waitForCompletion()` being called (previously the
  callbacks of a background command ran only inside `waitForCompletion()`,
  so output buffered before the wait was delivered late, and never when the
  caller did not wait). `waitForCompletion()` only waits for the end and
  returns the accumulated result; it may be called more than once and
  returns the same result or throws the same exception each time. The
  callbacks run on the handle's read thread: do not block them for long.
- Java: the time limits of the new streams default to 60 seconds, as in the
  official E2B Python SDK 2.68.0: `PtyCreateOptions.timeoutMs`, `PtyConnectOptions.timeoutMs`,
  `StreamInputOpts.timeoutMs` and `WatchOptions.timeoutMs` apply 60s when
  left unset, `0` means no limit, and a negative value throws
  `IllegalArgumentException`. For `watchDir` this replaces the previous
  unlimited default watch. `RunOptions.timeoutMs` and
  `ConnectOptions.timeoutMs` keep their rule: unset or zero means no limit.

### Deprecated

- Java: `Filesystem.move(oldPath, newPath)` — use
  `Filesystem.rename(oldPath, newPath)`, which also returns the `EntryInfo` of
  the renamed entry; the alias only reports whether the request succeeded.
  `move` keeps working and is not scheduled for removal.

### Fixed

- Go: `WithSandboxBaseURL` / `ConnectionConfig.SandboxBaseURL` is now used as the envd base URL
  as-is (trailing slashes trimmed) instead of having the sandbox ID appended to its path
  (`e2b/config.go`, `GetSandboxURL` and `GetCodeInterpreterURL`). sandbox-gateway routes
  header-based requests on `e2b-sandbox-id` / `e2b-sandbox-port` and forwards the path
  unchanged, so the former `<base>/<sandboxID>/process.Process/List` path reached envd with
  the sandbox ID still in it and failed with a 404 on every Commands/Files/CodeInterpreter
  call. The Go SDK now matches the Java SDK (`E2BURLBuilder`), which already returned the
  custom base URL directly.
- Go: `e2b.Create` no longer double-prefixes a failed sandbox creation.
  `CreateSandbox` already wraps the error with `"failed to create sandbox: "`, so the former additional prefix produced the doubled
  `"failed to create sandbox: failed to create sandbox: ..."` seen by
  callers. Callers matching on the error string see a single prefix now.
- Go: `Filesystem.Rename` and `Filesystem.GetInfo` return an empty `EntryInfo`
  (`Type` is empty) when the server returns no information about the file or
  directory, as the official E2B Python SDK 2.68.0 does, instead of failing on
  the missing entry.
- Java: `Filesystem.rename` and `Filesystem.getInfo` return an empty `EntryInfo`
  (`getType()` is `null`) when the server returns no information about the
  file or directory, as the official E2B Python SDK 2.68.0 does, instead of
  throwing a `SandboxException`.
- Go: `CommandHandle.Disconnect()` now has a dedicated error attribution. A
  `Wait` on a disconnected handle fails with `command stream disconnected; the
  process may still be running in the sandbox` instead of the generic
  `stream error: context canceled`, which was indistinguishable from the
  caller canceling its own context. The Java side already behaved this way.
- Go: a caller's own context deadline or cancellation during `Wait` is no
  longer misattributed to the per-call timeout, whatever way the stream ended
  — with the context error or with a clean close. It is reported as
  `stream error: context deadline exceeded` / `stream error: context canceled`;
  `timed out after ...` is reserved for the limit that actually fired.
- Go: `Commands.Start` and `Commands.ConnectToProcess` now run on the
  streaming client (see `Commands.StreamRPC` in Added). Previously both
  used the single-request client, whose overall HTTP timeout cut any long-running
  command stream or connect subscription at the client-level request
  timeout (60s by default) — a command producing output for longer than
  that failed with a stream error even though the process kept running
  in the sandbox.
- Java: `connect()` now bounds the wait for the connect confirmation
  (the same wait the Start path applies). Previously a
  server that accepted the connection but never answered blocked
  `connect()` forever — with no handle returned yet for the caller to
  cancel. The client-level `RuntimeConfig.requestTimeoutMs` applies (0
  disables the wait, matching the Start path); on expiry the process keeps
  running in the sandbox. Aligns Java with the Go `ConnectToProcess` and
  the official E2B `connect` `request_timeout` semantics.
- Go: `CommandHandle.Kill()` keeps working after the output stream was cut
  by a timeout or cancellation — the kill closure now uses a context
  detached from the stream. Java needed no change on this axis: `kill()`
  has always been an independent single request, unaffected by stream
  cancellation (`disconnect()` only stops reading output). The Java
  `kill()` semantics did change elsewhere in this release — its
  interaction with `waitForCompletion()` is now concurrency-safe and its
  unblocking semantics are pinned; see the next entry.
- Java: `kill()` racing a blocked `waitForCompletion()` is now
  concurrency-safe, and its semantics are pinned. Previously the kill
  claim could overwrite the real exit code with the synthetic -1, two
  concurrent kills could both return true, and a wait unblocked by the
  claim on a data frame threw the misleading sticky `Command ended
  without an end event`, discarding the real end event. Now the claim and
  the synthetic code are written under a lock shared with the end-event
  branch: a kill racing the final end event resolves deterministically.
  If the end event is processed first, kill() returns false and the real
  exit code is kept; if the kill claims first, a real end event still
  processed before the stream is released overwrites the synthetic code.
  The claim does not cancel the stream: a blocked wait is released
  the next time its read loop checks the claim, and it returns the
  synthetic -1 whenever it exits on the claim without having processed an
  end event — whether it broke on a non-end (e.g. data) frame while the
  claim was active, in which case a later end event is never read because
  the stream is closed on exit, or the stream ended with no end event (the
  one case where a stream that ended without an end event does not fail
  loudly). A real end event (e.g. exit code 137) wins, and throws
  `CommandExitException` like any non-zero end event, only when it is
  actually processed before the stream is released. A wait blocked while
  the kill RPC is in flight stays blocked until it settles (see below).
  Only one of N concurrent kill() calls returns true, and a failed kill RPC rolls the
  claim back (an `Error` thrown in the same window rolls back too). The
  rollback restores the completion state so the kill RPC can be retried,
  but it does not reopen the output stream: a concurrent waiter may have
  consumed a data frame while the RPC was in flight, observed the claim,
  and closed the stream before the failure, so a fresh
  `waitForCompletion()` after such a rollback is not guaranteed to be
  usable. A kill that finds no process to
  signal (envd's 404) now surfaces as an `IllegalStateException`
  ("Process <pid> not found; no signal was sent") and rolls the claim
  back instead of silently claiming completion. This reports the same
  real outcome the Go `handleKill` does, but not with the same calling
  contract: Go's `CommandHandle.Kill()` returns `false` and leaves the
  handle untouched, while Java throws so the caller cannot miss it, and
  rolls the claim back so the kill can be retried. Once the
  kill RPC settles successfully the claim is permanent, and a
  `waitForCompletion()` returning from
  the kill-then-wait fast path now releases the output stream instead
  of pinning the OkHttp connection until GC. Intentional divergence
  from Go: `CommandHandle.Kill()` in the Go SDK does not claim
  completion, so any subsequent `Wait` reads the
  real end event and fails with `CommandExitError` (e.g. code 137).
  The Java claim mainly changes what `waitForCompletion()` sees once
  the kill RPC has settled: every wait returns the synthetic -1 at once —
  one made after the kill (from the entry fast path) as well as one that
  was already blocked on the stream — without waiting for envd's end
  event; a real end event still wins when it is processed before the
  stream is released. A wait blocked before the kill RPC settles stays
  blocked, and when that RPC fails after the reader already released the
  stream, the wait fails with "released during a failed kill" instead of
  returning the synthetic -1. A handle built through the public
  constructors without a kill action throws `IllegalStateException` from
  `kill()` before claiming anything: no signal could be sent, so the
  command is not reported as killed (the Go SDK's `Kill` panics on such a
  handle).
- Go/Java: timeout messages now name the source of the timeout
  (per-call option vs client-level fallback), and a caller's own
  context deadline expiring is no longer misattributed to
  `RunOpts.Timeout` (Go `Start` path). In Go the same attribution applies
  before the start event of `Start` and `ConnectToProcess`: a stream envd
  closes on the caller's deadline
  (`Connect-Timeout-Ms`) is reported as the caller's deadline there too,
  not as a failed start event. The Go `ConnectToProcess`
  path now also names `ConnectOpts.Timeout` when the deadline fires
  before the connect start event (the opening RPC or the first
  stream read), closing the last unnamed timeout window.
- Java: the non-2xx failure of a unary runtime call (`list`, `sendInput`,
  `sendSignal`, `closeStdin` and the generic `post`) now carries the Connect
  error body's message when the server sends one (envd names the cause there,
  e.g. "sandbox is paused"), as `StreamInput` already did and as the Go SDK
  does through connect-go for its unary calls. The same applies to the
  opening of a command stream (`runBackground` / `connect`), where the Go
  SDK differs: connect-go's streaming client reports such an answer as
  `HTTP status <status>` only, without reading the body.
- Java: a `RunOptions.timeoutMs` expiry during `waitForCompletion()` now
  fails with `Timed out after Xms (RunOptions.timeoutMs; the process may
  still be running in the sandbox)` instead of a generic
  `Command stream failed` IO error — matching Go's `RunOpts.Timeout`
  attribution for consistent cross-language debugging. Detection is
  structural (the call's canceled state), not error-text matching, so a
  network error whose message happens to contain "timeout" is not
  misattributed. The same attribution now also covers an expiry before
  the start event in `runBackground()` (previously a generic
  `Failed to start process`), matching Go's `overallTimedOut`.
- Java: `runBackground()` and `connect()` now close the response stream
  exactly once on every failure path (previously each error branch closed
  manually and an unexpected exception could have left the connection
  open).
- Java: canceled request-timeout tasks are now removed from the shared
  scheduler's delay queue immediately (remove-on-cancel) instead of
  lingering until their original delay expires, each one pinning the
  captured OkHttp call — and through it the request/response — against
  GC. With large `RunOptions.requestTimeoutMs` /
  `ConnectOptions.requestTimeoutMs` values and a high call rate the old
  behavior retained calls linearly.
- Go: a `Commands` value built via struct literal (`&Commands{Rpc: ...}`)
  instead of the constructors no longer fails every Start/ConnectToProcess
  with `timed out after 0s` — the zero request timeout now falls back to
  the package default, matching `NewCommands`.
- Go: a `Commands` value built via struct literal (`&Commands{Rpc: ...}`
  without `StreamRPC`) no longer panics on a nil interface in
  Start/ConnectToProcess — before the streaming-client split this
  construction worked (both paths ran on `Rpc`), so the missing field
  now falls back to `Rpc`.
- Java: a mid-stream server error delivered in the Connect Protocol
  end-of-stream trailer now surfaces in `waitForCompletion()` as
  `Command stream failed: <server error>` instead of the misleading
  `Command ended without an end event` — with the message extracted
  from the trailer's `error.message` JSON field rather than reported
  as the raw JSON payload (a trailer without the expected shape falls
  back to the raw text). The same trailer check now also
  covers a server error delivered during connect stream setup:
  `connect()` reports `Failed to connect to process: <server error>`
  instead of the generic `no response from server` (the start path
  already consumed it; the Go side reads no trailer on either path, so
  this is Java-only fidelity, not a cross-language divergence).
  (`MessageStream` gained
  `getTrailerError()` and `getLastError()` as default methods — existing
  external implementors need no change; an implementation that does not
  track errors degrades gracefully to the "no end event" message.)
- Java: the startup-wait and overall-timeout errors thrown while opening a
  Start/Connect stream now carry the underlying OkHttp `IOException` as
  their cause, preserving the original exception for diagnostics; the
  message text is unchanged.
- Java: a failed `waitForCompletion()` is now sticky. Previously the
  `finally` block marked the handle completed even when the stream failed,
  so a second call silently returned a partial result (exit code -1) and
  `kill()` became a no-op — contradicting the fail-loudly contract. Now
  every subsequent call replays the same `SandboxException`, and `kill()`
  stays usable because the process may still be running in the sandbox.
  (`completed` is only set by a real end event or an explicit `kill()`.)
- Java: a recorded stream failure now wins over `kill()` in
  `waitForCompletion()`. Previously `kill()` after a failed wait marked
  the handle completed, and a subsequent `waitForCompletion()` silently
  returned a synthetic exit-code -1 result, swallowing the real stream
  failure. The official SDKs likewise let the stream error take
  priority over any result.
- Java: both SDK modules (runtime/java and its embedded copy in
  e2b/java) compile out of the box on modern JDKs again. The generated
  gRPC stubs reference `javax.annotation.Generated`, removed from the
  JDK since 11; the poms now carry `javax.annotation-api` (provided
  scope), so the 1.8 bytecode target builds on JDK 9+ without the
  end-user adding the dependency.
- Java: the end event's server-side error message is no longer dropped.
  The generated proto carries `EndEvent.error` (envd reports e.g. spawn
  failures there) and the official SDKs preserve it (Python
  `CommandResult.error`, JS `CommandExitError.error`, Go
  `CommandExitError.ErrorMessage`), but the Java side read only the
  exit code. `CommandResult` gained an `error` field (new 4-arg
  constructor; the existing 3-arg constructor keeps it empty), and
  `CommandExitException` exposes it via `getError()` with the message
  extended to the Go shape "command exited with code X: <error>".

### Known limitations

- Java: command output chunks are decoded to strings per data event
  (`ByteString.toStringUtf8`), not with an incremental UTF-8 decoder
  like the official SDKs. A multi-byte character split across two data
  frames surfaces as U+FFFD replacement characters — in both the
  streaming callbacks and the accumulated result. The Go side is
  unaffected (strings preserve the raw bytes and the buffer is only
  interpreted as a whole). A future fix would carry an incremental
  `java.nio.charset.CharsetDecoder` across frames.
- The existing `run`, `start` and `connect` requests do not yet send the
  `Keepalive-Ping-Interval` header that the official E2B Python SDK 2.68.0
  also sends on them; only the new streams do
  (PTY create/connect, input streams, directory watch). Without periodic
  keepalive frames, an idle output stream (a long-running command producing no
  output) may be cut by an intermediate ingress/LB idle timeout (commonly
  60–75s), surfacing as a stream error rather than a timeout. Whether the Kruise
  envd honors the header still needs verification; until then, keep
  long-idle consumers in mind when relying on unbounded streams.
- Kruise Agents: `Commands.CloseStdin` (`Commands.closeStdin` in Java)
  requires the `CloseStdin` RPC in the envd running in the target sandbox.
  The community runtime build using `e2b-dev/infra` ref `2025.33` lacks this
  RPC (envd gained it on 2026-02-09, commit `01da054ac`). The Go
  `e2b-example` verified that `cat` exits on EOF in one Kruise Agents test
  deployment; this does not establish support for other deployments. If envd
  lacks the RPC, the call fails without signalling EOF.
  Ending an input stream with `CommandInputHandle.Close` (`close()` in Java)
  does not signal EOF, regardless of RPC support. The official E2B Python SDK
  2.68.0 also refuses the call when the envd version reported by the management
  API is below 0.5.2; this SDK does not check that version, because Kruise
  Agents reports a fixed value there (`0.2.10` for a sandbox, `0.1.1` for a
  template) that does not follow the envd actually running in the sandbox.
- Go/Java: `WatchDir` / `watchDir` support neither the `include_entry` nor
  the `allow_network_mounts` option of the official E2B Python SDK 2.68.0.
- Go/Java: the input streams have no request-timeout watchdog of their own:
  a `StreamInput` / `streamInput` call whose opening request is never
  answered is bounded only by the context passed to it (Go) or by the
  client-level HTTP timeouts (Java).
- Go: `egressProxy` cannot be set through this SDK — neither
  `api.SandboxNetworkConfig` nor `SandboxNetworkUpdate` has such a field (Kruise
  Agents rejects it with 400 anyway).
- Kruise Agents: `allow_internet_access` of the network update
  (`SandboxApi.UpdateNetwork` in Go, `SandboxApi.updateNetwork` in Java) is
  applied only to sandboxes created with the network-policy annotation: Kruise
  Agents master writes it into that annotation, which the data plane enforces.
  On sandboxes managed through the legacy TrafficPolicy backend the field is
  ignored. `allowOut`, `denyOut` and `rules` are applied in both cases.
- Kruise Agents: `SandboxApi.DeleteSnapshot` and `TemplateApi.Delete` always
  return `true`, also when the snapshot or template does not exist (Kruise
  Agents answers 204 there; the E2B cloud answers 404, which gives `false`).
  `TemplateApi.List` is not paginated and reads through `/templates`; the
  official E2B API reads `/v2/templates`, which Kruise Agents master serves as
  well. The template build routes of Kruise Agents master (template reserve and
  build, build status, file upload, template aliases) are not wrapped by this
  SDK. The same holds for the Java `deleteSnapshot`, `TemplateApi.delete` and
  `TemplateApi.list`.
