# E2B Java SDK (Management Client)

> **Dependency**: This package is not published to a public Maven repository. Download the project and build the JAR
> manually.

---

## Quick Start

```java
import io.openkruise.agents.client.e2b.*;

// Reads E2B_API_KEY and E2B_DOMAIN from environment variables
ConnectionConfig config=new ConnectionConfig.Builder().build();

    SandboxApi api=new SandboxApi(config);

    // Create → Use → Close connection + Explicitly kill sandbox
    Sandbox sandbox=api.create("code-interpreter");
    try(sandbox){
    sandbox.commands.run("echo hello");
    sandbox.files.writeText("/tmp/demo.txt","Hello!");
    }finally{
    api.kill(sandbox.getSandboxID());  // Explicitly kill sandbox
    }
```

**Environment Variables Setup**:

```bash
export E2B_API_KEY="your-api-key"
export E2B_DOMAIN="your.domain.com"
```

Full
examples: [Lifecycle Management](../examples/SandboxApiManagerExample.java) | [Commands](../examples/SandboxCommandsExample.java) | [Files](../examples/SandboxFilesExample.java)

---

## 1. Sandbox Lifecycle Management (SandboxApi)

`SandboxApi` provides full lifecycle management for Sandboxes: create, connect, query, pause, resume, and kill, plus
snapshots and the network update. `TemplateApi` lists, reads and deletes templates.

### Initialization

```java
// Reads E2B_API_KEY and E2B_DOMAIN from environment variables
ConnectionConfig config=new ConnectionConfig.Builder().build();

    SandboxApi api=new SandboxApi(config);
```

### API Methods

| Method                                                                             | Description                                           |
|------------------------------------------------------------------------------------|-------------------------------------------------------|
| `create(String template)`                                                          | Create sandbox from template                          |
| `create(NewSandbox body)`                                                          | Create sandbox (full parameters)                      |
| `connect(String sandboxID)`                                                        | Connect to an existing sandbox                        |
| `connect(String sandboxID, int timeout)`                                           | Connect to an existing sandbox (with timeout)         |
| `list()`                                                                           | List all running sandboxes                            |
| `list(String metadata)`                                                            | List sandboxes filtered by metadata                   |
| `list(String metadata, List<SandboxState> state, String nextToken, Integer limit)` | Paginated list with state filter                      |
| `getInfo(String sandboxID)`                                                        | Get details; 404 → `SandboxNotFoundException`         |
| `kill(String sandboxID)`                                                           | Kill sandbox; `true` on success, `false` if not found |
| `pause(String sandboxID)`                                                          | Pause sandbox; 409 treated as already paused          |
| `setTimeout(String sandboxID, int timeout)`                                        | Update timeout (seconds)                              |
| `createSnapshot(String sandboxID)`                                                  | Create a snapshot of a sandbox; 404 → `SandboxNotFoundException` |
| `createSnapshot(String sandboxID, String name)`                                     | Create a snapshot with a name                         |
| `listSnapshots(String sandboxID)`                                                    | List the snapshots of a sandbox                        |
| `listSnapshots(String sandboxID, String nextToken, Integer limit)`                   | Paged list of the snapshots; `nextToken` is the cursor of the next page |
| `deleteSnapshot(String snapshotID)`                                                   | Delete a snapshot; `false` if it is not found         |
| `updateNetwork(String sandboxID, SandboxNetworkUpdateConfig network)`                 | Replace the egress configuration; 404 → `SandboxNotFoundException` |

### Lifecycle Example

```java
// ---- Create ----
Sandbox sandbox=api.create("code-interpreter");
    String id=sandbox.getSandboxID();

    // Full-parameter creation
    Sandbox sandbox2=api.create(new NewSandbox()
    .templateID("code-interpreter")
    .timeout(600)
    .envVars(Map.of("FOO","1")));

    // ---- Query ----
    SandboxInfo info=api.getInfo(id);
    List<SandboxInfo> all=api.list();

    // ---- Connect to existing sandbox ----
    Sandbox reconnected=api.connect(id);

    // ---- Pause / Set timeout ----
    api.pause(id);
    api.setTimeout(id,600);

    // ---- Snapshot: the snapshot ID is passed to create() in place of a template ID ----
    SnapshotInfo snapshot=api.createSnapshot(id,"my-snapshot");
    SnapshotListResult page=api.listSnapshots(id);
    Sandbox restored=api.create(snapshot.getSnapshotID());
    api.deleteSnapshot(snapshot.getSnapshotID());

    // ---- Network update ----
    api.updateNetwork(id,new SandboxNetworkUpdateConfig().allowOut(Arrays.asList("10.0.0.0/8")));

    // ---- Templates ----
    TemplateApi templates=new TemplateApi(config);
    List<TemplateInfo> templateList=templates.list();
    TemplateDetail detail=templates.getInfo("code-interpreter");

    // ---- Kill ----
    api.kill(id);
```

### Sandbox Instance

`SandboxApi.create()` / `connect()` returns a `Sandbox` instance, which is the entry point for data-plane operations:

| Method / Field       | Description                                    |
|----------------------|------------------------------------------------|
| `sandboxID`          | Sandbox ID                                     |
| `commands`           | Command execution module (`Commands`)          |
| `files`              | Filesystem module (`Filesystem`)               |
| `codeInterpreter`    | Code interpreter module (`CodeInterpreter`)    |
| `pty`                | Pseudo-terminal module (`Pty`)                 |
| `getSandboxURL()`    | Sandbox envd URL                               |
| `getConfig()`        | Connection config                              |
| `getRuntimeClient()` | Underlying `RuntimeClient`                     |
| `createSnapshot(String name)` | Create a snapshot of this sandbox (`SnapshotInfo`); the no-name overload exists on `SandboxApi` only |
| `listSnapshots()`    | List the snapshots of this sandbox (`SnapshotListResult`) |
| `listSnapshots(String nextToken, Integer limit)` | One page of the snapshots of this sandbox; `nextToken` is the cursor of the next page, `limit` the page size (at most 100) |
| `close()`            | Close connection (supports try-with-resources) |

### Snapshots

A snapshot is created from a running sandbox. Its ID is then passed to `SandboxApi.create` in place of a template ID
to start a new sandbox from it — the counterpart of the official `sandbox.createSnapshot` / `SandboxApi.createSnapshot`.

```java
SnapshotInfo snapshot=api.createSnapshot(sandboxID,"my-snapshot");
    String snapshotID=snapshot.getSnapshotID();

    // List the snapshots of a sandbox page by page. getNextToken() is the cursor of the next page, empty when there is none.
    String nextToken=null;
    while (true) {
        SnapshotListResult page=api.listSnapshots(sandboxID,nextToken,10);
        nextToken=page.getNextToken();
        if (nextToken.isEmpty()) {
            break;
        }
    }

    // Start a new sandbox from the snapshot
    Sandbox restored=api.create(snapshotID);

    // Delete it. Like in the official SDK (SandboxApi.deleteSnapshot), deletion is a SandboxApi operation.
    boolean deleted=api.deleteSnapshot(snapshotID);
```

`SnapshotInfo` carries `getSnapshotID()` and `getNames()`; `SnapshotListResult` carries `getSnapshots()`
(`List<SnapshotInfo>`) and `getNextToken()`. On a `Sandbox`, `sandbox.createSnapshot(name)`,
`sandbox.listSnapshots()` and `sandbox.listSnapshots(nextToken, limit)` are always scoped to that sandbox. The
management API returns at most 100 snapshots per page; pass `getNextToken()` as `nextToken` to read the next page. A blank
`nextToken` and a `limit` of zero or less are left out of the request like `null` ones (the first page and the server default).

- Only the name of the snapshot is accepted; the official `mode` option is not supported. Kruise Agents does not use
  the name, though: a snapshot is identified by its ID only, and `getNames()` returns an empty list.
- The `name` filter of the official `list_snapshots` is not supported: Kruise Agents does not filter snapshots by name.
- On Kruise Agents, deleting a snapshot that does not exist also succeeds, so `deleteSnapshot` always returns
  `true` there (the E2B cloud answers 404, which gives `false`).

### Template API (TemplateApi)

`TemplateApi` lists, reads and deletes templates. A snapshot is deleted through the same operation, which is what
`SandboxApi.deleteSnapshot` uses.

```java
TemplateApi templates=new TemplateApi(config); // the same ConnectionConfig as the SandboxApi

    List<TemplateInfo> list=templates.list();                   // every template of the team, in one call
    TemplateDetail info=templates.getInfo("code-interpreter");  // one template with its builds
    boolean deleted=templates.delete("my-template");            // false when it is not found
```

| Method                                              | Description                                                     |
|-----------------------------------------------------|-----------------------------------------------------------------|
| `list()`                                            | List the templates of the team. Not paginated                   |
| `getInfo(String templateID)`                        | Get a template with its builds; 404 throws `ApiException`       |
| `delete(String templateID)`                         | Delete a template or a snapshot; returns `false` if not found   |

`TemplateInfo` carries the template's resources, build status and usage counters (`getTemplateID()`, `getBuildID()`,
`getNames()`, `isPublic()`, `getBuildStatus()`, `getCpuCount()`, `getMemoryMB()`, `getDiskSizeMB()`,
`getEnvdVersion()`, `getBuildCount()`, `getSpawnCount()`, `getCreatedAt()`, `getUpdatedAt()`,
`getLastSpawnedAt()`); `TemplateDetail` carries `getTemplateID()`, `getNames()`, `isPublic()`, `getSpawnCount()`,
the three timestamps and `getBuilds()` (`List<TemplateBuild>`).

On Kruise Agents, deleting a template that does not exist also succeeds, so `delete` always returns `true` there.

### Network Update

`SandboxApi.updateNetwork` replaces the egress configuration of a running sandbox — the counterpart of the official
`sandbox.updateNetwork` / `SandboxApi.updateNetwork`:

```java
api.updateNetwork(sandboxID,new SandboxNetworkUpdateConfig()
    .allowOut(Arrays.asList("10.0.0.0/8"))); // the whole egress configuration is replaced
```

`SandboxNetworkUpdateConfig` (generated model, `io.openkruise.agents.client.e2b.api.models`) has `allowOut`,
`denyOut`, `rules` and `allowInternetAccess`. Each call sends `rules`, so the layer-7 rules that are not repeated
are removed. Kruise Agents answers 409 while the sandbox is still being created, 404 when it does not exist or is not
in a state that allows the update, and 400 for an invalid configuration, each thrown as `ApiException`. On Kruise Agents,
`allowInternetAccess` applies only to sandboxes created with the network-policy annotation (see section 8).

---

## 2. Command Execution (Commands)

Operate on processes inside the container via `sandbox.commands`. Built on OkHttp + Connect Protocol; commands are
executed through `<shell> -l -c <cmd>` (default shell `/bin/bash`, configurable via `RunOptions.shell()`).

### Methods

| Method                                          | Description                                                          |
|-------------------------------------------------|----------------------------------------------------------------------|
| `run(String cmd)`                               | **Foreground**: start command and wait, returns `CommandResult`; throws `CommandExitException` on a non-zero exit, `SandboxException` on a truncated stream      |
| `run(String cmd, RunOptions options)`           | Foreground with options (same return value and exceptions)                                              |
| `runBackground(String cmd, RunOptions options)` | **Background**: returns `CommandHandle`, caller decides when to wait |
| `list()`                                        | List all running processes, returns `List<ProcessInfo>`              |
| `kill(int pid)`                                 | Send SIGKILL to the given PID                                        |
| `sendInput(int pid, String data)`               | Write data to stdin of the given process (one request per call)        |
| `sendSignal(int pid, Signal signal)`            | Send a signal to the given process (`Signal.SIGNAL_SIGTERM`, ...); `false` if not found |
| `closeStdin(int pid)`                           | Close stdin of the given process, signalling EOF. Requires envd support (see section 8) |
| `streamInput(int pid)`                         | Open an ordered input stream to the process's stdin, returns `CommandInputHandle` |
| `streamInput(int pid, StreamInputOpts options)` | Same, with a time limit on the stream                                 |
| `connect(int pid)`                              | Reconnect to a running process, subscribe to its subsequent output   |
| `connect(int pid, ConnectOptions options)`      | Reconnect with per-call options (the same two limits as Start) and output callbacks |

### RunOptions

```java
RunOptions opts=new RunOptions()
    .envs(Map.of("LANG","C"))               // Environment variables
    .cwd("/tmp")                              // Working directory
    .user("nobody")                           // Run as this user (must exist in the image, must not contain ':'); applies to run/runBackground only; unset = default (root)
    .stdin(true)                              // Allow writing to the process's stdin (sendInput, streamInput, closeStdin)
    .tag("my-task")                           // Label of the command; reported back by list() as ProcessInfo.getTag(). Unset leaves it untagged
    .requestTimeoutMs(3000)                   // Time limit (ms) for waiting the command to start; disarmed once the command starts. 0 disables the wait (Go: no disable value). Unset = client default (60s)
    .timeoutMs(60000)                         // Whole-stream time limit (ms): connect handshake to end event. Zero or unset = no limit (the official E2B SDK defaults to 60s; set it explicitly if you want that limit). On timeout the stream fails; the process keeps running
    .onStdout(line->System.out.print(line)) // Streaming stdout callback, invoked as each chunk arrives
    .onStderr(line->System.err.print(line));// Streaming stderr callback, invoked as each chunk arrives
```

### ConnectOptions

`connect` supports the same two per-call limits as `start`, configured via
`ConnectOptions` in `connect(int pid, ConnectOptions)`:

```java
ConnectOptions opts = new ConnectOptions()
    .requestTimeoutMs(3000)                   // Time limit (ms) for waiting for the connect start event; disarmed once it arrives. 0 disables the wait (Go: no disable value). Unset = client default (60s)
    .timeoutMs(60000)                         // Whole connect-stream time limit (ms). Zero or unset = no limit. On timeout the stream fails; the process keeps running
    .onStdout(chunk->System.out.print(chunk)) // stdout callback, invoked as each chunk arrives (output produced before the connect is not replayed)
    .onStderr(chunk->System.err.print(chunk));// stderr callback, invoked as each chunk arrives
```

### CommandResult

| Field      | Type     | Description                                                             |
|------------|----------|-------------------------------------------------------------------------|
| `stdout`   | `String` | Standard output                                                         |
| `stderr`   | `String` | Standard error                                                          |
| `exitCode` | `int`    | Exit code                                                               |
| `error`    | `String` | Server-side error message from the end event (e.g. a spawn failure); empty when the process exited normally |

### CommandHandle

Returned by `runBackground()` / `connect()`, implements `AutoCloseable`:

| Method                | Description                                     |
|-----------------------|-------------------------------------------------|
| `getPid()`            | Returns process PID                             |
| `isCompleted()`       | Whether the process has completed               |
| `waitForCompletion()` | Block until completion, returns `CommandResult`; throws `CommandExitException` (carrying the result) when the exit code is non-zero, `SandboxException` on a truncated stream |
| `kill()`              | Kill the process; throws `IllegalStateException` when envd reports it is already gone (no signal sent, the completion claim is rolled back), or when the handle was created without a kill action (nothing is claimed) |
| `disconnect()`        | Stop reading output without killing the process; a blocked `waitForCompletion()` fails with an exception |
| `close()`             | Close stream and underlying resources           |

The handle reads the output stream on a background thread from the moment `runBackground()` / `connect()` return, like
the official E2B SDK: the `RunOptions.onStdout` / `onStderr` and `ConnectOptions.onStdout` / `onStderr` callbacks
are invoked as output arrives, without `waitForCompletion()` being called. `waitForCompletion()` only waits for the
end and returns the accumulated result; it may be called more than once and returns the same result or throws the
same exception each time. It fails — without a result — when the stream was cut before the end event: after
`disconnect()`, on `timeoutMs`, or on a stream error; `isCompleted()` stays `false` in all of these cases. The
callbacks run on the handle's read thread: do not block them for long.

### Examples

```java
// Foreground execution
CommandResult res=sandbox.commands.run("pwd");
    System.out.println(res.getStdout());

    // With options + streaming output
    CommandResult res2=sandbox.commands.run("ls -la /tmp",
    new RunOptions().cwd("/tmp").onStdout(System.out::print));

    // Background + manual kill — try-with-resources releases the stream even
    // when kill() throws because the process is already gone
    try (CommandHandle handle=sandbox.commands.runBackground("sleep 60",new RunOptions())) {
        System.out.println("pid = "+handle.getPid());
        handle.kill();
    }

    // List processes
    List<ProcessInfo> procs=sandbox.commands.list();
    for(ProcessInfo p:procs){
    System.out.printf("PID: %d, Cmd: %s%n",p.getPid(),p.getCmd());
    }
```

### Background Commands

`runBackground` alone is the equivalent of the official E2B SDK's `commands.run(cmd, background=True)`: it starts the command and returns a `CommandHandle` (carrying the pid) without waiting for it. `run` is the blocking convenience that also waits. `disconnect()` and `connect(pid)` are not needed to start a background command: they are the counterparts of the official `CommandHandle.disconnect()` / `commands.connect(pid)` for the later lifecycle (detach without killing, re-attach by pid).

```java
// Background start: runBackground returns as soon as envd confirms the start
// event (carrying the pid); the command keeps running in the sandbox afterwards.
// timeoutMs(0) disables the command timeout (the official timeout=0; unset and
// zero are both unbounded here, while the official SDK defaults to 60s).
CommandHandle handle=sandbox.commands.runBackground(
    "sleep 60; echo done > /tmp/result.txt",new RunOptions().timeoutMs(0));
System.out.println("pid = "+handle.getPid());

// Disconnect drops the output subscription without killing the process;
// this client process may exit now.
handle.disconnect();

// Later, from a NEW client process bound to the same sandbox
// (SandboxApi.connect(sandboxID) first): re-attach by pid (persist the pid
// outside the process yourself) and wait for the end.
CommandHandle h2=sandbox.commands.connect(pid);
CommandResult res=h2.waitForCompletion();
```

Lifecycle notes:

- `disconnect()`, a timeout, or a dropped connection only cut the output stream — the process keeps running in the sandbox. Killing is always an explicit operation (`CommandHandle.kill()` / `Commands.kill(pid)`).
- `waitForCompletion()` releases the output stream when it returns — on completion and on error alike; `disconnect()` is only needed to stop reading before the command ends.
- A non-zero exit code makes `run()` / `waitForCompletion()` throw `CommandExitException` carrying the exit code, stdout/stderr and the end-event error.
- After a successful `kill()`, a subsequent `waitForCompletion()` returns the synthetic exit code -1 (envd itself also reports -1 for a SIGKILL). The kill does not close the output stream: when envd stays silent after it, the handle's read thread keeps the stream (and its connection) until the handle is closed — close the handle (for example with try-with-resources) to release it.
- Streaming stdout/stderr is delivered only to the connection that started the command; a reconnect receives no historical output. Redirect the command's output to a file and read it back with `sandbox.files.readText` after reconnecting.
- To reconnect from a new client process, the sandboxID and pid must be persisted outside the process (file/DB); without them the command cannot be attached to again.

Command timeout vs sandbox lifetime — two different clocks:

| Clock | Bounds | On expiry |
|---|---|---|
| `RunOptions.timeoutMs` (0 = no limit) | the command's output stream | the stream fails; the process keeps running in the sandbox |
| sandbox lifetime (control plane, `NewSandbox.timeout` at creation) | the whole sandbox | the sandbox is destroyed and the background process dies with it |

A complete runnable two-phase example (background start → immediate return → disconnect → reconnect from a new process → wait → read the result file → kill) is `SandboxBackgroundCommandExample` in this module's examples (`io.openkruise.agents.client.examples`); run its reconnect phase with `-kill` to kill the reconnected process early via `CommandHandle.kill()` (reporting the -1 exit for the killed process) instead of waiting for natural completion.

### Input Streams, Signals and Closing stdin

`sendInput` sends one piece of input per request. For an interactive command, open one ordered input stream with
`streamInput` and write to it through the returned `CommandInputHandle`, like the official
`sandbox.commands.streamInput(pid)`:

```java
CommandHandle handle=sandbox.commands.runBackground("cat",new Commands.RunOptions().stdin(true));
    int pid=(int)handle.getPid();

    // Optional: new Commands.StreamInputOpts().timeoutMs(120000)
    try (CommandInputHandle in=sandbox.commands.streamInput(pid)) {
    in.send("hello ".getBytes(StandardCharsets.UTF_8)); // only queues the input, in call order
    in.send("world\n");                                  // String overload (UTF-8)
    } // close(): ends the stream and waits for the runtime to acknowledge it

    // Send a signal to a running process (the same "not found" result as kill: false)
    boolean sent=sandbox.commands.sendSignal(pid,Signal.SIGNAL_SIGTERM);

    // Signal EOF to a process started with stdin(true). Requires envd support (see section 8).
    // The official SDK has this call on the command handle; here it sits next to sendInput,
    // which also addresses the process by PID.
    sandbox.commands.closeStdin(pid);
```

| Method                              | Description                                                                                     |
|-------------------------------------|-------------------------------------------------------------------------------------------------|
| `send(byte[] data)` / `send(String data)` | Queue input, in call order. Throws `SandboxException` once the stream has failed, `IllegalStateException` once the handle is closed or its stream has ended |
| `close()`                           | End the stream and wait for the runtime to acknowledge it; may be called more than once. Does **not** signal EOF |

- **Ending the stream does not signal EOF to the process**: `cat` keeps running until `closeStdin` closes its
  stdin, or until it is killed.
- `StreamInputOpts.timeoutMs` bounds the whole input stream. Unset applies the default of 60s like the official
  SDK, `0` means no limit, a negative value throws `IllegalArgumentException`. While the stream is idle the client
  sends keepalives.
- Compared with the official Python SDK 2.68.0: its synchronous `send_input` takes a list of chunks in one call and has no
  input stream object. This SDK follows the JS SDK here.
- `RunOptions.stdin(true)` must be set for the process to read the input.
- `RunOptions.tag("...")` labels the command; `list()` reports it back as `ProcessInfo.getTag()`.

### PTY (Pseudo-Terminal)

`sandbox.pty` (a `Pty`, also available as `RuntimeClient.pty`) runs an interactive shell in a pseudo-terminal, like
the official `sandbox.pty.create` / `sandbox.pty.connect`. A PTY has its own input methods and its own output
callback: its output is one stream of bytes delivered to `onData` — it goes neither to the stdout callbacks nor to
the `waitForCompletion()` result.

```java
CommandHandle handle=sandbox.pty.create(new Pty.PtyCreateOptions()
    .cols(80)
    .rows(24)
    .onData(data->System.out.print(new String(data,StandardCharsets.UTF_8)))
    .timeoutMs(2*60*1000L)); // unset = default 60s, 0 = no limit
    int pid=(int)handle.getPid();

    sandbox.pty.sendInput(pid,"echo hello\n".getBytes(StandardCharsets.UTF_8));
    sandbox.pty.resize(pid,120,40);

    // Input through one ordered stream, instead of one request per piece of input
    try (CommandInputHandle in=sandbox.pty.streamInput(pid)) {
    in.send("echo more\n");
    }

    handle.disconnect(); // the shell keeps running
    CommandHandle h2=sandbox.pty.connect(pid,
    new Pty.PtyConnectOptions().onData(data->System.out.print(new String(data,StandardCharsets.UTF_8))));
    h2.kill();
```

| Method                                                                  | Description                                                              |
|-------------------------------------------------------------------------|--------------------------------------------------------------------------|
| `create(PtyCreateOptions options)`                                      | Start an interactive login shell (`/bin/bash -i -l`) in a new PTY; returns the shell's `CommandHandle` |
| `connect(int pid)` / `connect(int pid, PtyConnectOptions options)`      | Connect to a running PTY by PID (listed by `commands.list()`)           |
| `sendInput(int pid, byte[] data)`                                       | Send input to the PTY (one request per call)                            |
| `streamInput(int pid)` / `streamInput(int pid, StreamInputOpts options)` | Open an ordered input stream to the PTY (same `CommandInputHandle` as for stdin) |
| `resize(int pid, int cols, int rows)`                                   | Resize the terminal                                                      |
| `kill(int pid)`                                                         | Kill the PTY with SIGKILL; returns `false` if not found                 |

```java
Pty.PtyCreateOptions opts=new Pty.PtyCreateOptions()
    .cols(80).rows(24)            // Size of the terminal
    .onData(data->{/* ... */})    // Receives the PTY's output as it arrives; without it the output is dropped
    .timeoutMs(120000)            // Limit on the output stream. Unset = default 60s (as the official SDK); 0 = no limit; negative throws IllegalArgumentException
    .requestTimeoutMs(3000)      // Limit on the wait for the PTY to start; 0 disables the wait, unset = client default (60s)
    .user("nobody")               // Run the shell as this user (same rules as RunOptions.user)
    .envs(Map.of("LANG","C"))     // Environment; TERM, LANG and LC_ALL default to xterm-256color and C.UTF-8
    .cwd("/tmp");                 // Working directory; unset = the user's home directory

    Pty.PtyConnectOptions connectOpts=new Pty.PtyConnectOptions()
    .onData(data->{/* ... */})    // Same callback as above
    .timeoutMs(120000)            // Same semantics as PtyCreateOptions.timeoutMs
    .requestTimeoutMs(3000);      // Same semantics as PtyCreateOptions.requestTimeoutMs
```

The returned `CommandHandle` is the handle of the shell process: `getPid()`, `waitForCompletion()` (until the shell
exits), `isCompleted()`, `disconnect()` (stop receiving output, the shell keeps running) and `kill()`.

---

## 3. Filesystem (Filesystem)

Operate on files inside the container via `sandbox.files`. Metadata operations use the envd Filesystem service; file
read/write uses the HTTP `/files` endpoint.

### Methods

**Directory Operations**

| Method                                 | Description                                     |
|----------------------------------------|-------------------------------------------------|
| `listDir(String path)`                 | List directory entries (depth=1)                |
| `listDir(String path, int depth)`      | List directory entries (specified depth)        |
| `makeDir(String path)`                 | Create directory recursively; `false` if exists |
| `rename(String oldPath, String newPath)` | Rename/move a file or directory, returns `EntryInfo`; an empty `EntryInfo` when the server returns no information (`getType()` is then `null`), as in the official E2B Python SDK 2.68.0 |
| `move(String oldPath, String newPath)` | **Deprecated** alias of `rename`; only reports whether the request succeeded (`boolean`) |

**File Information**

| Method                 | Description                                  |
|------------------------|----------------------------------------------|
| `exists(String path)`  | Check if path exists                         |
| `getInfo(String path)` | Get file/directory info, returns `EntryInfo`; an empty `EntryInfo` when the server returns no information (`getType()` is then `null`), as in the official E2B Python SDK 2.68.0 |

**File Read / Write**

| Method                                                | Description                                         |
|-------------------------------------------------------|-----------------------------------------------------|
| `read(String path)`                                   | Read file content (`byte[]`)                        |
| `read(String path, String user)`                      | Read file content (as specified user; omitted → envd's default user) |
| `readText(String path)`                               | Read file content (`String`, UTF-8)                 |
| `readText(String path, String user)`                  | Read file content (as specified user, UTF-8)        |
| `readStream(String path)`                             | Stream file content (`InputStream`, must close)     |
| `readStream(String path, String user)`                | Stream file content (as specified user, must close) |
| `readTextStream(String path)`                         | Stream file text (`BufferedReader`, UTF-8, must close) |
| `readTextStream(String path, String user)`            | Stream file text (as specified user, must close)    |
| `write(String path, byte[] data)`                     | Write file (binary), returns `WriteInfo`            |
| `write(String path, byte[] data, String user)`        | Write file (as specified user), returns `WriteInfo` |
| `writeText(String path, String content)`              | Write file (text, UTF-8), returns `WriteInfo`       |
| `writeText(String path, String content, String user)` | Write file (as specified user), returns `WriteInfo` |

**Delete**

| Method                | Description                |
|-----------------------|----------------------------|
| `remove(String path)` | Delete a file or directory |

**Directory Watch**

| Method                                                                        | Description                         |
|-------------------------------------------------------------------------------|-------------------------------------|
| `watchDir(String path, Consumer<FilesystemEvent> onEvent)`                    | Watch directory change events (not recursive)  |
| `watchDir(String path, boolean recursive, Consumer<FilesystemEvent> onEvent)` | Watch directory changes (recursive) |
| `watchDir(String path, WatchOptions options)`                                 | Watch with options: time limits and an `onExit` callback |

### WatchHandle

| Method        | Description                                       |
|---------------|---------------------------------------------------|
| `stop()`      | Stop watching and close underlying HTTP resources |
| `isStopped()` | Whether the watch has been stopped                |

### Directory Watching

`watchDir` reports the changes of a directory to a callback, from a background thread, until the watch ends:

```java
CountDownLatch exited=new CountDownLatch(1);
    AtomicReference<SandboxException> exitError=new AtomicReference<>();
    WatchHandle watch=sandbox.files.watchDir("/tmp/work",new Filesystem.WatchOptions()
    .recursive(true)
    .timeoutMs(30*1000L)      // unset = default 60s, 0 = no limit
    .onEvent(event->System.out.printf("%s %s%n",event.getType(),event.getName())) // e.g. "CREATE sub/b.txt"
    .onExit(error->{exitError.set(error);exited.countDown();}));
    // ...
    watch.stop();              // onExit is called once, with null
    exited.await(15,TimeUnit.SECONDS); // exitError: the error that ended the watch (the timeout, a stream failure), or null after stop
```

| `WatchOptions`                           | Description                                                                                                      |
|------------------------------------------|------------------------------------------------------------------------------------------------------------------|
| `recursive(boolean)`                     | Also watch the subdirectories                                                                                   |
| `timeoutMs(long)`                        | Limit on the whole watch. Unset = default 60s; `0` = no limit; a negative value throws `IllegalArgumentException` |
| `requestTimeoutMs(long)`                 | Limit on the wait for the watch to start. `0` disables the wait; unset = client default (60s)                   |
| `onEvent(Consumer<FilesystemEvent>)`     | Called for each event, as it arrives, on the watch's read thread                                                |
| `onExit(Consumer<SandboxException>)`     | Called exactly once when the watch has ended: with the error that ended it, or `null` after `stop()`          |

`WatchHandle.FilesystemEvent` carries `getName()` (the path of the changed entry, relative to the watched directory)
and `getType()` (`WatchHandle.FilesystemEventType`: `CHMOD`, `CREATE`, `REMOVE`, `RENAME`, `WRITE`).

- `watchDir` returns once the runtime has confirmed the watch; events are delivered afterwards. Event kinds this
  SDK does not know are skipped.
- The watch ends when `WatchHandle.stop()` is called (`onExit(null)`), when `timeoutMs` expires, or when the stream
  fails. `stop()` may be called more than once.
- `watchDir` takes neither `include_entry` nor `allow_network_mounts`.
- Compared with the official Python SDK: its synchronous `watch_dir` returns a handle to pull events from with
  `get_new_events` instead of taking a callback. This SDK follows the JS SDK here.

### Examples

```java
// Directory operations
sandbox.files.makeDir("/tmp/work");
    List<EntryInfo> entries=sandbox.files.listDir("/tmp");
    EntryInfo renamed=sandbox.files.rename("/tmp/old.txt","/tmp/new.txt");
    System.out.println(renamed.getPath());
    sandbox.files.remove("/tmp/work");

    // File read/write
    sandbox.files.writeText("/tmp/hello.txt","Hello, World!");
    String content=sandbox.files.readText("/tmp/hello.txt");

    // Binary read/write
    WriteInfo info=sandbox.files.write("/tmp/data.bin",new byte[]{0x01,0x02});
    byte[]data=sandbox.files.read("/tmp/data.bin");

    // Stream large files (remember to close)
    try (InputStream in = sandbox.files.readStream("/tmp/large.log")) {
        byte[] buffer = new byte[4096];
        while (in.read(buffer) != -1) { /* process */ }
    }
    try (BufferedReader reader = sandbox.files.readTextStream("/tmp/large.log")) {
        String line;
        while ((line = reader.readLine()) != null) { /* process */ }
    }

    // Directory watch
    WatchHandle wh=sandbox.files.watchDir("/tmp",true,event->
    System.out.printf("Event: %s %s%n",event.getType(),event.getName()));
    wh.stop();

    // Directory watch with a time limit
    WatchHandle wh2=sandbox.files.watchDir("/tmp",new Filesystem.WatchOptions()
    .timeoutMs(30000)
    .onEvent(event->System.out.printf("Event: %s %s%n",event.getType(),event.getName())));
    wh2.stop();
```

---

## 4. Code Interpreter (CodeInterpreter)

Execute code in the sandbox via `sandbox.codeInterpreter`. Supports Python, JavaScript, TypeScript, R, Java, Bash, and
more.

### Methods

| Method                                                  | Description                                      |
|---------------------------------------------------------|--------------------------------------------------|
| `runCode(String code)`                                  | Execute Python code (default language)           |
| `runCode(String code, String language)`                 | Execute code in specified language               |
| `runCode(String code, String language, RunCodeOptions)` | Execute code with options (cwd, env vars, etc.)  |
| `runCode(RunCodeRequest request)`                       | Execute code (full request object)               |
| `createCodeContext(String cwd, String language)`        | Create code execution context (set cwd/language) |
| `removeCodeContext(String contextId)`                   | Remove specified code execution context          |
| `listCodeContexts()`                                    | List all code execution contexts                 |

### RunCodeOptions

```java
RunCodeOptions opts=new RunCodeOptions()
    .setCwd("/tmp")                              // Working directory
    .setEnvVars(Map.of("DEBUG","true"))         // Environment variables
    .setTimeoutMs(30000L)                        // Timeout (milliseconds)
    .setContextId("context-id");                 // Use specified context (mutually exclusive with language)
```

### Context (Code Execution Context)

Context maintains an independent code execution environment. Each Context has its own working directory and language
environment.

| Field      | Type     | Description |
|------------|----------|-------------|
| `id`       | `String` | Context ID  |
| `language` | `String` | Language    |
| `cwd`      | `String` | Working dir |

**Note**: When using Context, the `language` parameter in `runCode()` is ignored (server requires `context_id` and
`language` to be mutually exclusive).

### Execution (Execution Result)

| Field            | Type             | Description                                 |
|------------------|------------------|---------------------------------------------|
| `results`        | `List<Result>`   | Execution results (text/html/image formats) |
| `logs`           | `Logs`           | Log output (stdout/stderr)                  |
| `error`          | `ExecutionError` | Execution error (if any)                    |
| `executionCount` | `Integer`        | Execution count                             |

### Result (Result Format)

Supports multiple output formats, similar to Jupyter notebook:

| Field        | Type                  | Description    |
|--------------|-----------------------|----------------|
| `text`       | `String`              | Plain text     |
| `html`       | `String`              | HTML output    |
| `markdown`   | `String`              | Markdown       |
| `png`        | `String` (base64)     | PNG image      |
| `jpeg`       | `String` (base64)     | JPEG image     |
| `svg`        | `String`              | SVG graphic    |
| `json`       | `Map<String, Object>` | JSON data      |
| `mainResult` | `boolean`             | Is main result |

### Examples

```java
// Execute Python code
Execution result=sandbox.codeInterpreter.runCode("print('Hello from Python!')");
    for(String line:result.getLogs().getStdout()){
    System.out.println(line);
    }

    // Execute JavaScript code
    Execution jsResult=sandbox.codeInterpreter.runCode(
    "console.log('Hello from JS!');",
    RunCodeLanguage.JAVASCRIPT.getValue()
    );

    // Execute with options (environment variables)
    RunCodeOptions opts=new RunCodeOptions()
    .setEnvVars(Map.of("API_KEY","secret"));
    Execution result2=sandbox.codeInterpreter.runCode(
    "import os; print(os.environ.get('API_KEY'))",
    RunCodeLanguage.PYTHON.getValue(),
    opts
    );

    // Use Context to set working directory
    Context ctx=sandbox.codeInterpreter.createCodeContext("/tmp","python");
    System.out.println("Context created: "+ctx);

    RunCodeOptions ctxOpts=new RunCodeOptions()
    .setContextId(ctx.getId());
    Execution ctxResult=sandbox.codeInterpreter.runCode(
    "import os; print('CWD:', os.getcwd())",
    RunCodeLanguage.PYTHON.getValue(),
    ctxOpts
    );

    // Clean up Context
    sandbox.codeInterpreter.removeCodeContext(ctx.getId());

    // List all Contexts
    List<Context> contexts=sandbox.codeInterpreter.listCodeContexts();
    for(Context c:contexts){
    System.out.println(c);
    }

    // Get main result text
    String mainText=result2.getText();
    System.out.println("Main result: "+mainText);

    // Streaming execution (event-by-event processing)
    RunCodeRequest request=new RunCodeRequest("for i in range(5): print(i)","python");
    sandbox.codeInterpreter.runCodeStreaming(request,event->{
    if(event instanceof StdoutEvent){
    System.out.print(((StdoutEvent)event).getText());
    }else if(event instanceof ErrorEvent){
    System.err.println("Error: "+((ErrorEvent)event).getError());
    }
    });
```

Full example: [SandboxCodeInterpreterExample.java](../examples/SandboxCodeInterpreterExample.java)

---

## 5. SandboxInfo (Immutable)

`SandboxInfo` is the return type of `list()` / `getInfo()`, an **immutable object** (all fields `final`, no setters,
`metadata` and `volumeMounts` are unmodifiable collections).

| Field                 | Type                       | Description                           |
|-----------------------|----------------------------|---------------------------------------|
| `sandboxID`           | `String`                   | Sandbox ID                            |
| `templateID`          | `String`                   | Template ID                           |
| `alias`               | `String`                   | Alias                                 |
| `clientID`            | `String`                   | Client ID                             |
| `startedAt`           | `OffsetDateTime`           | Start time                            |
| `endAt`               | `OffsetDateTime`           | End time                              |
| `cpuCount`            | `Integer`                  | CPU count                             |
| `memoryMB`            | `Integer`                  | Memory (MB)                           |
| `diskSizeMB`          | `Integer`                  | Disk (MB)                             |
| `envdVersion`         | `String`                   | envd version                          |
| `metadata`            | `Map<String, String>`      | Metadata (unmodifiable)               |
| `state`               | `String`                   | State                                 |
| `volumeMounts`        | `List<SandboxVolumeMount>` | Volume mounts (unmodifiable)          |
| `envdAccessToken`     | `String`                   | envd access token (detail only)       |
| `domain`              | `String`                   | Domain (detail only)                  |
| `allowInternetAccess` | `Boolean`                  | Internet access allowed (detail only) |
| `network`             | `SandboxNetworkConfig`     | Network config (detail only)          |
| `lifecycle`           | `SandboxLifecycle`         | Lifecycle (detail only)               |

> `list()` returns `SandboxInfo` with only basic fields; detail-exclusive fields are `null`.

---

## 6. Connection Configuration (ConnectionConfig)

### Scheme & Protocol

Connection behavior is determined by two orthogonal dimensions: **Scheme** and **Protocol**, which shape the URL format.

#### Protocol (Routing Protocol)

| Value                | API URL                          | Sandbox URL                                     |
|----------------------|----------------------------------|-------------------------------------------------|
| **Native (default)** | `https://api.<domain>`           | `https://<port>-<sandboxID>.<domain>`           |
| **Private**          | `<scheme>://<domain>/kruise/api` | `<scheme>://<domain>/kruise/<sandboxID>/<port>` |

- **Native**: Subdomain-based routing, for native public deployments
- **Private**: Path-prefix-based routing through a unified gateway, for private deployments or port-forwarding scenarios

### Builder Methods

| Method                          | Description                                                            |
|---------------------------------|------------------------------------------------------------------------|
| `.apiKey(String)`               | API Key, written to `X-API-Key` header                                 |
| `.accessToken(String)`          | Access Token, written to `X-Access-Token` header                       |
| `.domain(String)`               | Domain, default `your.domain.com`                                      |
| `.scheme(String)`               | URL scheme, default `https`                                            |
| `.protocol(Protocol)`           | Routing protocol, default `Protocol.NATIVE`                            |
| `.apiURL(String)`               | **Highest priority**: directly overrides API base URL                  |
| `.sandboxBaseURL(String)`       | **Highest priority**: directly overrides sandbox envd base URL         |
| `.requestTimeoutMs(long)`       | Timeout for single requests (list/kill/sendInput); also limits how long Start/ConnectToProcess wait for a command to start. 0 disables; default 60000. `VolumeApi.create` adds the server-side PVC wait to a positive timeout, see [VolumeApi](#9-volume-management-volumeapi) |
| `.port(int)`                    | envd port, default 49983                                               |
| `.codeInterpreterPort(int)`     | Code interpreter port, default 49999                                   |
| `.debug(boolean)`               | Debug mode; kill/setTimeout skip actual calls                          |
| `.headers(Map<String, String>)` | Custom request headers, sent with every request (sandbox and volume control plane, envd runtime). Per-call headers: see [VolumeApi](#9-volume-management-volumeapi) |
| `.addHeader(String, String)`    | Add a single custom header, sent with every request like `.headers(...)`                    |
| `.httpClient(OkHttpClient)`     | Custom OkHttpClient for all HTTP requests (proxy, SSL, timeouts, etc.) |

### Priority

`apiURL` / `sandboxBaseURL` (explicit override) > `protocol` + `domain` assembly > Environment variables (`E2B_API_KEY`,
`E2B_DOMAIN`) > Defaults

### Environment Variables

The Builder constructor automatically reads these environment variables as defaults, which can then be overridden by
Builder methods:

| Variable      | Description     |
|---------------|-----------------|
| `E2B_API_KEY` | Default API Key |
| `E2B_DOMAIN`  | Default domain  |

### Custom HTTP Client

You can provide a custom `OkHttpClient` to configure proxy, SSL certificates, timeouts, interceptors, etc.:

```java
import okhttp3.OkHttpClient;

import java.net.InetSocketAddress;
import java.net.Proxy;
import java.util.concurrent.TimeUnit;

// Build custom client with proxy, SSL, timeouts, etc.
OkHttpClient customClient=new OkHttpClient.Builder()
    .proxy(new Proxy(Proxy.Type.HTTP,new InetSocketAddress("proxy.host",8080)))
    .connectTimeout(30,TimeUnit.SECONDS)
    .readTimeout(120,TimeUnit.SECONDS)
    .build();

    ConnectionConfig config=new ConnectionConfig.Builder()
    .httpClient(customClient)  // Use custom client
    .build();

    SandboxApi api=new SandboxApi(config);
    Sandbox sandbox=api.create("code-interpreter");
```

**Note**: When `httpClient` is provided, it is used directly for all HTTP requests (both control plane API calls and
data plane Runtime connections).

---

## 7. K8s Direct Connect Mode

Connect directly to a sandbox in a K8s cluster, bypassing the E2B control plane:

```java
import io.openkruise.agents.client.runtime.*;

RuntimeConfig config=new RuntimeConfig.Builder()
    .runtimeUrl("http://localhost:49983")
    .runtimeToken("your-token")
    .build();

    RuntimeClient client=RuntimeClient.create("sandbox-id",config);

    // Commands and file operations
    CommandResult res=client.commands.run("echo hello");
    client.files.writeText("/tmp/test.txt","Hello!");

    client.close(); // Close connection + release thread pool
```

See Runtime layer docs: [README](../runtime/README.md) | [Chinese Docs](../runtime/README_zh-CH.md)

---

## 8. Differences with the official E2B SDK on Kruise Agents

The API follows the official E2B SDK; the reference taken for this version is the official E2B Python SDK 2.68.0.
What Kruise Agents does not support behaves as follows there (against the E2B cloud the official behaviour applies):

| Official SDK                                                    | On Kruise Agents                                                                                                    |
|-----------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------|
| `secure` (`NewSandbox.secure`)                                   | Ignored: Kruise Agents ignores the field                                               |
| `mcp` (`NewSandbox.mcp`)                                        | No effect                                                                                                            |
| `network.allowPublicTraffic` (`SandboxNetworkConfig`)            | No effect                                                                                                            |
| `network.maskRequestHost` (`SandboxNetworkConfig`)              | Rejected with 400 as soon as it is set                                                                               |
| `egressProxy`                                                   | Rejected with 400 as soon as it is set. It cannot be set through this SDK: `SandboxNetworkConfig` has no such field |
| `commands.closeStdin` (`Commands.closeStdin`)                    | Depends on the sandbox's envd — see below |
| `sandbox.updateNetwork` (`allowInternetAccess`)                 | Applied only to sandboxes created with the network-policy annotation; ignored on sandboxes managed through the legacy TrafficPolicy backend. `allowOut`, `denyOut` and `rules` are applied in both cases |
| Endpoints without a route on Kruise Agents (volume content operations) | 404                                                                                          |

- **`Commands.closeStdin` requires envd support.** On Kruise Agents, availability depends on whether the envd running
  in the target sandbox implements the `CloseStdin` RPC. If it does not, the call fails without signalling EOF.
  Ending an input stream with `CommandInputHandle.close` does not signal EOF, regardless of RPC support.
  The official E2B Python SDK 2.68.0 also refuses the call when the envd version reported by the management API
  is below 0.5.2. This SDK does not check that version: Kruise Agents reports a fixed value there (`0.2.10` for
  a sandbox, `0.1.1` for a template) that does not follow the envd actually running in the sandbox, so the check
  would reject every sandbox.
- **`sendInput`, `closeStdin` and `streamInput` are methods of `Commands`** (and of `Pty` for a PTY) that take the
  PID; the official SDK keeps them on the command handle. The same goes for `sendSignal`.
- **`connect` and `Pty.connect` check the PID the runtime returns.** They fail when it differs from the requested PID;
  the Go SDK takes the PID returned by the runtime instead. The two differ only when the runtime attaches the stream
  to another process than the requested one.
- **The time limits of the new streams default to 60 seconds.** `PtyCreateOptions.timeoutMs`,
  `PtyConnectOptions.timeoutMs`, `StreamInputOpts.timeoutMs` and `WatchOptions.timeoutMs` follow the official
  default: unset applies 60s, `0` means no limit, a negative value throws `IllegalArgumentException` (the official
  SDKs take 0 for "no limit"). `RunOptions.timeoutMs` and `ConnectOptions.timeoutMs` keep their own rule: unset or
  zero means no limit.
- **`requestTimeoutMs(0)` of the new streams disables the wait.** `PtyCreateOptions.requestTimeoutMs`,
  `PtyConnectOptions.requestTimeoutMs` and `WatchOptions.requestTimeoutMs` follow the `RunOptions` rule: unset falls
  back to the client-level request timeout, `0` disables the wait and a negative value throws
  `IllegalArgumentException`. The Go SDK differs: there `RequestTimeout` has no value that disables the wait; zero and
  a negative value fall back to the client-level request timeout.
- **`Keepalive-Ping-Interval` is sent on the new streams only**: PTY create/connect, the input streams and the
  directory watch. The existing `run`, `runBackground` and `connect` requests do not send it yet.
- **`watchDir` takes neither `include_entry` nor `allow_network_mounts`.**
- **Snapshots and templates.** `deleteSnapshot` and `TemplateApi.delete` always return `true` on Kruise Agents,
  also when the snapshot or template does not exist. `TemplateApi.list` returns every template in one call, as
  Kruise Agents does not paginate templates. `list` and `getInfo` read through `/templates`, where the official SDK
  uses `/v2/templates`. Snapshot creation takes a name only, not the official `mode`. `listSnapshots` of a sandbox
  that has no snapshots, or does not exist, returns an empty list: Kruise Agents answers 200 there, like the Go SDK.
- **Template builds and `/v2/templates` are not wrapped by this SDK.** Kruise Agents master serves these routes
  (template reserve and build, build status, file upload, the paginated `GET /v2/templates` and template aliases);
  Kruise Agents versions without them answer 404. `TemplateApi` keeps reading `/templates`.

---

## 9. Volume Management (VolumeApi)

`VolumeApi` manages volumes on the control plane: create, connect, get info, list and destroy. The volume content
operations of the official E2B SDK (reading, writing and listing files) are not part of this client: the Agents server
does not serve the volume content API. Read and write a mounted volume from inside a sandbox instead.

### Methods

| Method                                      | Description                                                                                |
|---------------------------------------------|--------------------------------------------------------------------------------------------|
| `create(String name)`                       | Creates a volume without storage headers; the server fills the storage options from its defaults |
| `create(String name, Map<String, String> headers)` | Creates a volume with per-call headers, such as the storage headers below              |
| `connect(String volumeID)`                  | Returns a handle to an existing volume; throws `VolumeNotFoundException` when it does not exist |
| `getInfo(String volumeID)`                  | Returns the description and auth token of a volume (`VolumeAndToken`)                       |
| `list()`                                    | Lists all volumes; an empty response yields an empty list                                  |
| `destroy(String volumeID)`                  | Deletes a volume; returns `false` when it does not exist                                   |

Volumes are looked up by ID only (`Volume.getVolumeID()`), not by name.

### Example

```java
ConnectionConfig config = new ConnectionConfig.Builder()
    .apiKey(System.getenv("E2B_API_KEY"))
    .domain(System.getenv("E2B_DOMAIN"))
    .build();

VolumeApi volumeApi = new VolumeApi(config);
SandboxApi sandboxApi = new SandboxApi(config);

// Storage options of the Agents server, passed as raw headers (all optional)
Map<String, String> headers = new HashMap<>();
headers.put("x-e2b-kruise-volume-storage-class", "nas");
headers.put("x-e2b-kruise-volume-access-mode", "ReadWriteMany");
headers.put("x-e2b-kruise-volume-size", "10Gi");
headers.put("x-e2b-kruise-volume-wait-success-seconds", "30");
// A name unique to this run: the server returns an existing volume of the
// same name, which the destroy at the end would then delete
Volume volume = volumeApi.create("my-volume-" + UUID.randomUUID(), headers);

try {
    for (VolumeInfo item : volumeApi.list()) {
        System.out.println(item.getVolumeID() + " " + item.getName());
    }
    Volume reconnected = volumeApi.connect(volume.getVolumeID());

    // Mount it into a sandbox
    NewSandbox body = new NewSandbox().templateID("my-template");
    body.addVolumeMountsItem(new SandboxVolumeMount().name(volume.getName()).path("/mnt/my-data"));
    Sandbox sandbox = sandboxApi.create(body);
    try {
        // Read and write the volume through the sandbox
        sandbox.commands.run("ls -la /mnt/my-data");
    } finally {
        // The sandbox is killed and its local handle closed before the volume is destroyed
        sandboxApi.kill(sandbox.getSandboxID());
        sandbox.close();
    }
} finally {
    volumeApi.destroy(volume.getVolumeID());
}
```

Mounting needs a CSI-enabled template; the official default template name (`code-interpreter`) may not exist on a
given Agents cluster, so pick one from `GET /templates`.

Full examples, the counterparts of the Go `examples/volume-example` and `examples/volume-subpath-example`:
[SandboxVolumeExample.java](../examples/SandboxVolumeExample.java) (list → error mapping → create → mount two volumes into one
sandbox and check their isolation → reconnect by ID → destroy) and
[SandboxVolumeSubPathExample.java](../examples/SandboxVolumeSubPathExample.java) (the same volume mounted three times through
different subPaths). When `E2B_TEMPLATE` is unset both pick a template whose ID contains `-csi-`, else the first one: a naming
convention, not a check of CSI support, so set `E2B_TEMPLATE` to a template known to support CSI. Both read the storage headers from
`E2B_VOLUME_STORAGE_CLASS`, `E2B_VOLUME_ACCESS_MODE`, `E2B_VOLUME_SIZE` and `E2B_VOLUME_WAIT_SUCCESS_SECONDS`; set
`E2B_VOLUME_KEEP` to keep the created resources and `E2B_VOLUME_CHECK_AUTH` (volume example only) to also verify the 401
mapping on a cluster with API key authentication enabled.

### Storage Headers

| Header                                           | Value                                                                                      |
|--------------------------------------------------|--------------------------------------------------------------------------------------------|
| `x-e2b-kruise-volume-storage-class`              | StorageClass to use; empty resolves the class Agents marks as default (not the Kubernetes default class) |
| `x-e2b-kruise-volume-access-mode`                | `ReadWriteOnce`, `ReadOnlyMany`, `ReadWriteMany`, `ReadWriteOncePod`                        |
| `x-e2b-kruise-volume-size`                       | PVC size as a Kubernetes quantity, e.g. `"10Gi"`                                          |
| `x-e2b-kruise-volume-wait-success-seconds`       | How long to wait for the PVC to bind; 0, a negative or an empty value uses the server default of 60s. A positive `requestTimeoutMs` is extended by the wait the server applies (60s by default), so `create` does not give up before the server answers; that value is a share of the whole call's budget, not a limit on it. With `requestTimeoutMs(0)` `create` has no client timeout |

The server fills an omitted size or access mode only from the StorageClass annotations
`e2b.agents.kruise.io/default-volume-size` and `e2b.agents.kruise.io/default-volume-access-mode`; the access mode is
required, so omitting it without the annotation fails with 400. Volumes need the Agents server started with
`--e2b-enable-volume-api`, and only StorageClasses with the `Immediate` binding mode are supported (`WaitForFirstConsumer`
is rejected).

### Headers

The per-call headers of `create` replace configured headers of the same name, compared case-insensitively, and are sent
with that call only. A custom `httpClient` is used as it is, so its own timeouts and redirect policy apply to volume requests. The
client the SDK builds does not follow redirects, since OkHttp would forward `X-API-Key` to the redirect target. A `requestTimeoutMs`
beyond about 24.8 days (plus the PVC wait for `create`) exceeds the largest timeout OkHttp accepts and is capped at that value,
so the budget stays finite.

### Errors

Every volume error extends `ApiException`, with the error mapping of the official Python SDK (`e2b` 2.68.0):

| Exception                        | When                              |
|----------------------------------|-----------------------------------|
| `VolumeException`                | Any other non-2xx response; message `"<status>: <message|body>"`, `getStatusCode()` returns the status |
| `VolumeNotFoundException`        | 404 on `connect` and `getInfo`, message `"Volume <id> not found"`; `destroy` returns `false` instead |
| `VolumeAuthenticationException`  | 401                               |
| `VolumeRateLimitException`       | 429                               |
| `VolumeServiceBusyException`     | 503                               |

The message of a `VolumeException` takes the body's `message` member when the JSON body carries one (whatever its value other than null) and the raw body otherwise, so an empty body gives `"<status>: "` (`e2b` 2.68.0 keeps that fallback body as bytes and renders a Python bytes literal such as `b'not json'`, which is not replicated). The 401, 429 and 503 messages are `"401: Unauthorized, please check your credentials."`, `"429: Rate limit exceeded, please try again later."` and `"503: Service temporarily unavailable, please retry."`, followed by `" - <message>"` only when the message is truthy.
