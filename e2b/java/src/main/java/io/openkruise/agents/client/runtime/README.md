# Runtime Java SDK (Runtime Client)

> **Dependency**: This package is not published to a public Maven repository. Download the project and build the JAR
> manually.

---

## Package Structure

```
runtime/
├── RuntimeClient.java            # Unified entry: create / newFromK8s
├── RuntimeConfig.java            # Builder-pattern config: domain / scheme / runtimeToken / ...
├── K8sHelper.java                # Extract runtimeToken from Sandbox CR annotation
├── EnvdMethods.java              # envd service and method name constants
├── commands/                     # Command execution
│   ├── Commands.java             # run / runBackground / kill / sendInput / streamInput / list / connect
│   ├── CommandHandle.java        # Background process handle: waitForCompletion / kill / disconnect
│   ├── CommandResult.java        # Command result: stdout / stderr / exitCode
│   ├── CommandExitException.java # Thrown on non-zero exit codes (carries the result)
│   ├── CommandInputHandle.java   # Input stream handle: send / close (streamInput)
│   └── Pty.java                  # Pseudo-terminal: create / connect / sendInput / resize / kill
├── filesystem/                   # Filesystem
│   ├── Filesystem.java           # listDir / read / write / makeDir / remove / rename / watchDir
│   └── WatchHandle.java          # Directory watch handle: stop / events
├── codeinterpreter/              # Code interpreter
├── utils/                        # Utilities
│   ├── ConnectStreamReader.java  # Connect Protocol streaming response parser
│   └── MessageStream.java        # Streaming message interface (hasNext / next / close)
├── exceptions/                   # Exceptions
│   ├── SandboxException.java     # Sandbox runtime exception
│   └── K8sOperationException.java # K8s operation exception
└── envd/                         # Protobuf generated code
    ├── process/                  # envd Process service
    └── filesystem/               # envd Filesystem service
```

---

## Quick Start

### Option 1: Direct Connection

Use when you know the sandbox URL and token:

```java
import io.openkruise.agents.client.runtime.*;
import io.openkruise.agents.client.runtime.commands.CommandResult;

RuntimeConfig config = new RuntimeConfig.Builder()
    .runtimeUrl("http://localhost:49983")
    .runtimeToken("your-token")
    .build();

try (RuntimeClient client = RuntimeClient.create("sandbox-id", config)) {
    CommandResult res = client.commands.run("uname -a");
    System.out.println(res.getStdout());
}
```

### Option 2: K8s Auto-Discovery

When running in-cluster or with kubeconfig access, use `newFromK8s` to automatically resolve `sandboxID` and
`runtimeToken` from the Sandbox CR:

```java
RuntimeConfig config = new RuntimeConfig.Builder()
    .domain("sandbox-gateway.sandbox-system.svc:7788")
    .scheme("http")
    .build();

try (RuntimeClient client = RuntimeClient.newFromK8s("default", "your-sandbox-name", config)) {
    System.out.println("Runtime URL: " + client.getRuntimeURL());
    CommandResult res = client.commands.run("uname -a");
    System.out.println(res.getStdout());
}
```

**K8s Mode Notes:**

- `newFromK8s` queries the Sandbox CR and extracts `runtimeToken` from annotation
  `agents.kruise.io/runtime-access-token`
- `sandboxID` format is `namespace--name` (double-hyphen joined)
- Kubeconfig resolution order: `KUBECONFIG` env → `~/.kube/config` → in-cluster config

Full example: [K8sDirectConnectExample.java](../examples/K8sDirectConnectExample.java)

---

## 1. RuntimeClient

`RuntimeClient` is the unified entry point for the Runtime layer, providing command execution and filesystem operations.

### Creation

| Method                                                                                 | Description               |
|----------------------------------------------------------------------------------------|---------------------------|
| `RuntimeClient.create(String sandboxID, RuntimeConfig config)`                         | Direct creation           |
| `RuntimeClient.newFromK8s(String namespace, String sandboxName, RuntimeConfig config)` | Auto-discover from K8s CR |

### Fields

| Field             | Type              | Description              |
|-------------------|-------------------|--------------------------|
| `commands`        | `Commands`        | Command execution module |
| `files`           | `Filesystem`      | Filesystem module        |
| `codeInterpreter` | `CodeInterpreter` | Code interpreter module  |
| `pty`             | `Pty`             | Pseudo-terminal module   |

### Methods

| Method            | Description                                                                    |
|-------------------|--------------------------------------------------------------------------------|
| `getSandboxID()`  | Returns sandbox ID                                                             |
| `getRuntimeURL()` | Returns runtime URL                                                            |
| `getConfig()`     | Returns RuntimeConfig                                                          |
| `close()`         | Close HTTP connection pool + release thread pool (supports try-with-resources) |

> `close()` only releases local HTTP resources; it does **not** terminate the remote sandbox.

---

## 2. Connection Configuration (RuntimeConfig)

The runtime client only needs `scheme` + `domain` to determine the envd address (`<scheme>://<domain>`); no Protocol
routing is involved.

### Builder Methods

| Method                          | Description                                                                        |
|---------------------------------|------------------------------------------------------------------------------------|
| `.domain(String)`               | envd domain, default `domain.app`                                                  |
| `.scheme(String)`               | URL scheme, default `http`                                                         |
| `.runtimeToken(String)`         | Runtime Token, written to `X-Access-Token` header                                  |
| `.runtimeUrl(String)`           | **Highest priority**: directly overrides URL; `getSandboxURL()` returns this value |
| `.apiKey(String)`               | API Key, written to `X-API-Key` header                                             |
| `.authHeader(String)`           | Override default Authorization header                                              |
| `.headers(Map<String, String>)` | Merge multiple custom headers                                                      |
| `.addHeader(String, String)`    | Add a single custom header                                                         |
| `.requestTimeoutMs(long)`       | Timeout for single requests (list/kill/sendInput); also limits how long Start/ConnectToProcess wait for a command to start. 0 disables; default 60000 |
| `.sandboxPort(int)`             | envd port, default 49983 (for `e2b-sandbox-port` header)                           |
| `.codeInterpreterPort(int)`     | Code interpreter port, default 49999                                               |
| `.urlBuilder(URLBuilder)`       | URL builder, supports E2B and Runtime modes                                        |
| `.httpClient(OkHttpClient)`     | Custom OkHttpClient for all HTTP requests (proxy, SSL, timeouts, etc.)             |

### Priority

`runtimeUrl` (explicit override) > `scheme` + `domain` assembly > Defaults

### Custom HTTP Client

You can provide a custom `OkHttpClient` to configure proxy, SSL certificates, timeouts, interceptors, etc.:

```java
import okhttp3.OkHttpClient;
import java.net.InetSocketAddress;
import java.net.Proxy;
import java.util.concurrent.TimeUnit;

// Build custom client with proxy, SSL, timeouts, etc.
OkHttpClient customClient = new OkHttpClient.Builder()
    .proxy(new Proxy(Proxy.Type.HTTP, new InetSocketAddress("proxy.host", 8080)))
    .connectTimeout(30, TimeUnit.SECONDS)
    .readTimeout(120, TimeUnit.SECONDS)
    .build();

RuntimeConfig config = new RuntimeConfig.Builder()
    .domain("sandbox-gateway.sandbox-system.svc:7788")
    .scheme("http")
    .httpClient(customClient)  // Use custom client
    .build();

try (RuntimeClient client = RuntimeClient.create("sandbox-id", config)) {
    CommandResult res = client.commands.run("uname -a");
    System.out.println(res.getStdout());
}
```

**Note**: When `httpClient` is provided, it is used directly for all HTTP requests. The streaming client is derived from it with `readTimeout=0` for long-running operations.

---

## 3. Command Execution (Commands)

Operate on processes inside the container via `client.commands`. Built on OkHttp + Connect Protocol; commands are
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
RunOptions opts = new RunOptions()
    .envs(Map.of("LANG", "C"))               // Environment variables
    .cwd("/tmp")                              // Working directory
    .user("nobody")                           // Run as this user (must exist in the image, must not contain ':'); applies to run/runBackground only; unset = default (root)
    .stdin(true)                              // Allow writing to the process's stdin (sendInput, streamInput, closeStdin)
    .tag("my-task")                           // Label of the command; reported back by list() as ProcessInfo.getTag(). Unset leaves it untagged
    .requestTimeoutMs(3000)                   // Time limit (ms) for waiting the command to start; disarmed once the command starts. 0 disables the wait (Go: no disable value). Unset = client default (60s)
    .timeoutMs(60000)                         // Whole-stream time limit (ms): connect handshake to end event. Zero or unset = no limit (the official E2B SDK defaults to 60s; set it explicitly if you want that limit). On timeout the stream fails; the process keeps running
    .onStdout(line -> System.out.print(line)) // Streaming stdout callback, invoked as each chunk arrives
    .onStderr(line -> System.err.print(line));// Streaming stderr callback, invoked as each chunk arrives
```

### ConnectOptions

`connect` supports the same two per-call limits as `start`, configured via
`ConnectOptions` in `connect(int pid, ConnectOptions)`:

```java
ConnectOptions opts = new ConnectOptions()
    .requestTimeoutMs(3000)                   // Time limit (ms) for waiting for the connect start event; disarmed once it arrives. 0 disables the wait (Go: no disable value). Unset = client default (60s)
    .timeoutMs(60000)                         // Whole connect-stream time limit (ms). Zero or unset = no limit. On timeout the stream fails; the process keeps running
    .onStdout(chunk -> System.out.print(chunk)) // stdout callback, invoked as each chunk arrives (output produced before the connect is not replayed)
    .onStderr(chunk -> System.err.print(chunk));// stderr callback, invoked as each chunk arrives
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
| `close()`             | Close stream and underlying HTTP resources      |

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
CommandResult res = client.commands.run("pwd");
System.out.println(res.getStdout());

// With options + streaming output
CommandResult res2 = client.commands.run("ls -la /tmp",
    new RunOptions().cwd("/tmp").onStdout(System.out::print));

// Background + manual kill — try-with-resources releases the stream even
// when kill() throws because the process is already gone
try (CommandHandle handle = client.commands.runBackground("sleep 60", new RunOptions())) {
    System.out.println("pid = " + handle.getPid());
    handle.kill();
}

// List processes
List<ProcessInfo> procs = client.commands.list();
for (ProcessInfo p : procs) {
    System.out.printf("PID: %d, Cmd: %s%n", p.getPid(), p.getCmd());
}
```

### Background Commands

`runBackground` alone is the equivalent of the official E2B SDK's `commands.run(cmd, background=True)`: it starts the command and returns a `CommandHandle` (carrying the pid) without waiting for it. `run` is the blocking convenience that also waits. `disconnect()` and `connect(pid)` are not needed to start a background command: they are the counterparts of the official `CommandHandle.disconnect()` / `commands.connect(pid)` for the later lifecycle (detach without killing, re-attach by pid).

```java
// Background start: runBackground returns as soon as envd confirms the start
// event (carrying the pid); the command keeps running in the sandbox afterwards.
// timeoutMs(0) disables the command timeout (the official timeout=0; unset and
// zero are both unbounded here, while the official SDK defaults to 60s).
CommandHandle handle = client.commands.runBackground(
    "sleep 60; echo done > /tmp/result.txt", new RunOptions().timeoutMs(0));
System.out.println("pid = " + handle.getPid());

// Disconnect drops the output subscription without killing the process;
// this client process may exit now.
handle.disconnect();

// Later, from a NEW client process bound to the same sandbox: re-attach by
// pid (persist the pid outside the process yourself) and wait for the end.
CommandHandle h2 = client.commands.connect(pid);
CommandResult res = h2.waitForCompletion();
```

Lifecycle notes:

- `disconnect()`, a timeout, or a dropped connection only cut the output stream — the process keeps running in the sandbox. Killing is always an explicit operation (`CommandHandle.kill()` / `Commands.kill(pid)`).
- `waitForCompletion()` releases the output stream when it returns — on completion and on error alike; `disconnect()` is only needed to stop reading before the command ends.
- A non-zero exit code makes `run()` / `waitForCompletion()` throw `CommandExitException` carrying the exit code, stdout/stderr and the end-event error.
- After a successful `kill()`, a subsequent `waitForCompletion()` returns the synthetic exit code -1 (envd itself also reports -1 for a SIGKILL). The kill does not close the output stream: when envd stays silent after it, the handle's read thread keeps the stream (and its connection) until the handle is closed — close the handle (for example with try-with-resources) to release it.
- Streaming stdout/stderr is delivered only to the connection that started the command; a reconnect receives no historical output. Redirect the command's output to a file and read it back with `Filesystem.readText` after reconnecting.
- To reconnect from a new client process, the sandboxID and pid must be persisted outside the process (file/DB); without them the command cannot be attached to again.

Command timeout vs sandbox lifetime — two different clocks:

| Clock | Bounds | On expiry |
|---|---|---|
| `RunOptions.timeoutMs` (0 = no limit) | the command's output stream | the stream fails; the process keeps running in the sandbox |
| sandbox lifetime (control plane, set at sandbox creation) | the whole sandbox | the sandbox is destroyed and the background process dies with it |

A complete runnable two-phase example (background start → immediate return → disconnect → reconnect from a new process → wait → read the result file → kill) is `SandboxBackgroundCommandExample` in the e2b module (`e2b/java/src/main/java/io/openkruise/agents/client/examples/`); run its reconnect phase with `-kill` to kill the reconnected process early via `CommandHandle.kill()` (reporting the -1 exit for the killed process) instead of waiting for natural completion.

### Input Streams, Signals and Closing stdin

`sendInput` sends one piece of input per request. For an interactive command, open one ordered input stream with
`streamInput` and write to it through the returned `CommandInputHandle`, like the official
`sandbox.commands.streamInput(pid)`:

```java
CommandHandle handle = client.commands.runBackground("cat", new Commands.RunOptions().stdin(true));
int pid = (int) handle.getPid();

// Optional: new Commands.StreamInputOpts().timeoutMs(120000)
try (CommandInputHandle in = client.commands.streamInput(pid)) {
    in.send("hello ".getBytes(StandardCharsets.UTF_8)); // only queues the input, in call order
    in.send("world\n");                                  // String overload (UTF-8)
} // close(): ends the stream and waits for the runtime to acknowledge it

// Send a signal to a running process (the same "not found" result as kill: false)
boolean sent = client.commands.sendSignal(pid, Signal.SIGNAL_SIGTERM);

// Signal EOF to a process started with stdin(true). Requires envd support (see section 8).
// The official SDK has this call on the command handle; here it sits next to sendInput,
// which also addresses the process by PID.
client.commands.closeStdin(pid);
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
- Compared with the official Python SDK: its synchronous `send_input` takes a list of chunks in one call and has no
  input stream object. This SDK follows the JS SDK here.
- `RunOptions.stdin(true)` must be set for the process to read the input.
- `RunOptions.tag("...")` labels the command; `list()` reports it back as `ProcessInfo.getTag()`.

### PTY (Pseudo-Terminal)

`client.pty` runs an interactive shell in a pseudo-terminal, like the official `sandbox.pty.create` /
`sandbox.pty.connect`. A PTY has its own input methods and its own output callback: its output is one stream of
bytes delivered to `onData` — it goes neither to the stdout callbacks nor to the `waitForCompletion()` result.

```java
CommandHandle handle = client.pty.create(new Pty.PtyCreateOptions()
    .cols(80)
    .rows(24)
    .onData(data -> System.out.print(new String(data, StandardCharsets.UTF_8)))
    .timeoutMs(2 * 60 * 1000L)); // unset = default 60s, 0 = no limit
int pid = (int) handle.getPid();

client.pty.sendInput(pid, "echo hello\n".getBytes(StandardCharsets.UTF_8));
client.pty.resize(pid, 120, 40);

// Input through one ordered stream, instead of one request per piece of input
try (CommandInputHandle in = client.pty.streamInput(pid)) {
    in.send("echo more\n");
}

handle.disconnect(); // the shell keeps running
CommandHandle h2 = client.pty.connect(pid,
    new Pty.PtyConnectOptions().onData(data -> System.out.print(new String(data, StandardCharsets.UTF_8))));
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
Pty.PtyCreateOptions opts = new Pty.PtyCreateOptions()
    .cols(80).rows(24)            // Size of the terminal
    .onData(data -> { /* ... */ }) // Receives the PTY's output as it arrives; without it the output is dropped
    .timeoutMs(120000)            // Limit on the output stream. Unset = default 60s (as the official SDK); 0 = no limit; negative throws IllegalArgumentException
    .requestTimeoutMs(3000)       // Limit on the wait for the PTY to start; 0 disables the wait, unset = client default (60s)
    .user("nobody")               // Run the shell as this user (same rules as RunOptions.user)
    .envs(Map.of("LANG", "C"))    // Environment; TERM, LANG and LC_ALL default to xterm-256color and C.UTF-8
    .cwd("/tmp");                 // Working directory; unset = the user's home directory

Pty.PtyConnectOptions connectOpts = new Pty.PtyConnectOptions()
    .onData(data -> { /* ... */ }) // Same callback as above
    .timeoutMs(120000)            // Same semantics as PtyCreateOptions.timeoutMs
    .requestTimeoutMs(3000);      // Same semantics as PtyCreateOptions.requestTimeoutMs
```

The returned `CommandHandle` is the handle of the shell process: `getPid()`, `waitForCompletion()` (until the shell
exits), `isCompleted()`, `disconnect()` (stop receiving output, the shell keeps running) and `kill()`.

---

## 4. Filesystem (Filesystem)

Operate on files inside the container via `client.files`. Metadata operations use the envd Filesystem service; file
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
CountDownLatch exited = new CountDownLatch(1);
AtomicReference<SandboxException> exitError = new AtomicReference<>();
WatchHandle watch = client.files.watchDir("/tmp/work", new Filesystem.WatchOptions()
    .recursive(true)
    .timeoutMs(30 * 1000L)      // unset = default 60s, 0 = no limit
    .onEvent(event -> System.out.printf("%s %s%n", event.getType(), event.getName())) // e.g. "CREATE sub/b.txt"
    .onExit(error -> { exitError.set(error); exited.countDown(); }));
// ...
watch.stop();              // onExit is called once, with null
exited.await(15, TimeUnit.SECONDS); // exitError: the error that ended the watch (the timeout, a stream failure), or null after stop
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
client.files.makeDir("/tmp/work");
List<EntryInfo> entries = client.files.listDir("/tmp");
EntryInfo renamed = client.files.rename("/tmp/old.txt", "/tmp/new.txt");
System.out.println(renamed.getPath());
client.files.remove("/tmp/work");

// File read/write
client.files.writeText("/tmp/hello.txt", "Hello, World!");
String content = client.files.readText("/tmp/hello.txt");

// Binary read/write
WriteInfo info = client.files.write("/tmp/data.bin", new byte[]{0x01, 0x02});
byte[] data = client.files.read("/tmp/data.bin");

// Stream large files (remember to close)
try (InputStream in = client.files.readStream("/tmp/large.log")) {
    byte[] buffer = new byte[4096];
    while (in.read(buffer) != -1) { /* process */ }
}
try (BufferedReader reader = client.files.readTextStream("/tmp/large.log")) {
    String line;
    while ((line = reader.readLine()) != null) { /* process */ }
}

// Directory watch
WatchHandle wh = client.files.watchDir("/tmp", true, event ->
    System.out.printf("Event: %s %s%n", event.getType(), event.getName()));
wh.stop();

// Directory watch with a time limit
WatchHandle wh2 = client.files.watchDir("/tmp", new Filesystem.WatchOptions()
    .timeoutMs(30000)
    .onEvent(event -> System.out.printf("Event: %s %s%n", event.getType(), event.getName())));
wh2.stop();
```

---

## 5. Code Interpreter (CodeInterpreter)

Execute code in the sandbox via `client.codeInterpreter`. Supports Python, JavaScript, TypeScript, R, Java, Bash, and
more.

### Methods

| Method                                                       | Description                                               |
|--------------------------------------------------------------|-----------------------------------------------------------|
| `runCode(String code)`                                       | Execute Python code (default language)                    |
| `runCode(String code, String language)`                      | Execute code in specified language                        |
| `runCode(String code, String language, RunCodeOptions)`      | Execute code with options (cwd, env vars, etc.)           |
| `runCode(RunCodeRequest request)`                            | Execute code (full request object)                        |
| `runCodeStreaming(RunCodeRequest, Consumer<ExecutionEvent>)` | Streaming execution, event-by-event callback (low memory) |
| `createCodeContext(String cwd, String language)`             | Create code execution context (set cwd/language)          |
| `removeCodeContext(String contextId)`                        | Remove specified code execution context                   |
| `listCodeContexts()`                                         | List all code execution contexts                          |

### RunCodeOptions

```java
RunCodeOptions opts = new RunCodeOptions()
    .setCwd("/tmp")                              // Working directory
    .setEnvVars(Map.of("DEBUG", "true"))         // Environment variables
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
Execution result = client.codeInterpreter.runCode("print('Hello from Python!')");
for (String line : result.getLogs().getStdout()) {
    System.out.println(line);
}

// Execute JavaScript code
Execution jsResult = client.codeInterpreter.runCode(
    "console.log('Hello from JS!');",
    RunCodeLanguage.JAVASCRIPT.getValue()
);

// Execute with options (environment variables)
RunCodeOptions opts = new RunCodeOptions()
    .setEnvVars(Map.of("API_KEY", "secret"));
Execution result2 = client.codeInterpreter.runCode(
    "import os; print(os.environ.get('API_KEY'))",
    RunCodeLanguage.PYTHON.getValue(),
    opts
);

// Use Context to set working directory
Context ctx = client.codeInterpreter.createCodeContext("/tmp", "python");
System.out.println("Context created: " + ctx);

RunCodeOptions ctxOpts = new RunCodeOptions()
    .setContextId(ctx.getId());
Execution ctxResult = client.codeInterpreter.runCode(
    "import os; print('CWD:', os.getcwd())",
    RunCodeLanguage.PYTHON.getValue(),
    ctxOpts
);

// Clean up Context
client.codeInterpreter.removeCodeContext(ctx.getId());

// List all Contexts
List<Context> contexts = client.codeInterpreter.listCodeContexts();
for (Context c : contexts) {
    System.out.println(c);
}

// Get main result text
String mainText = result2.getText();
System.out.println("Main result: " + mainText);

// Streaming execution (event-by-event processing)
RunCodeRequest request = new RunCodeRequest("for i in range(5): print(i)", "python");
client.codeInterpreter.runCodeStreaming(request, event -> {
    if (event instanceof StdoutEvent) {
        System.out.print(((StdoutEvent) event).getText());
    } else if (event instanceof ErrorEvent) {
        System.err.println("Error: " + ((ErrorEvent) event).getError());
    }
});
```

---

## 6. Exception Hierarchy

| Exception Class         | Description                                                                    |
|-------------------------|--------------------------------------------------------------------------------|
| `SandboxException`      | Sandbox runtime exception (command execution failure, stream read error, etc.) |
| `CommandExitException`  | Command finished with a non-zero exit code; carries stdout/stderr/exit code and the end-event `error` |
| `K8sOperationException` | K8s operation exception (CR query failure, token extraction failure, etc.)     |

---

## 7. Resource Management

`RuntimeClient` implements `AutoCloseable`; `close()` releases:

- OkHttpClient **Dispatcher** thread pool
- OkHttpClient **ConnectionPool** connection pool

Recommended: use try-with-resources:

```java
try (RuntimeClient client = RuntimeClient.create(sandboxID, config)) {
    // operations...
} // HTTP resources released automatically
```

> `close()` only releases local HTTP resources; it does **not** terminate the remote sandbox.

---

## 8. Differences with the official E2B SDK

The data-plane API follows the official E2B JS SDK; the official Python SDK it is compared with in this version is
2.68.0. Where the two differ, or where a call behaves differently on Kruise Agents than on the E2B cloud:

- **`closeStdin` requires envd support.** On Kruise Agents, availability depends on whether the envd running in
  the target sandbox implements the `CloseStdin` RPC. If it does not, the call fails without signalling EOF.
  Ending an input stream with `CommandInputHandle.close` does not signal EOF, regardless of RPC support.
  The official E2B Python SDK 2.68.0 also refuses the call when the envd version reported by the management API
  is below 0.5.2. This SDK does not check a version: the one the management API reports is fixed on Kruise Agents
  (`0.2.10` for a sandbox, `0.1.1` for a template) and does not follow the envd actually running in the sandbox.
- **`sendInput`, `closeStdin`, `streamInput` and `sendSignal` are methods of `Commands`** (of `Pty` for a PTY) that
  take the PID; the official SDK keeps `sendStdin` / `closeStdin` on the command handle.
- **Output callbacks are dispatched on a background thread.** `RunOptions.onStdout` / `onStderr` and
  `ConnectOptions.onStdout` / `onStderr` are invoked as output arrives, from the moment the handle is returned,
  without `waitForCompletion()` being called — as in the official SDK. They run on the handle's read thread: do not
  block them for long, and do not call `waitForCompletion()` from inside a callback.
- **Time limits of the new streams default to 60 seconds.** `PtyCreateOptions.timeoutMs`, `PtyConnectOptions.timeoutMs`,
  `StreamInputOpts.timeoutMs` and `WatchOptions.timeoutMs` follow the official default: unset applies 60s, `0` means
  no limit, a negative value throws `IllegalArgumentException` (the official SDKs take 0 for "no limit").
  `RunOptions.timeoutMs` and `ConnectOptions.timeoutMs` keep their own rule: unset or zero means no limit.
- **`Keepalive-Ping-Interval` is sent on the new streams only**: PTY create/connect, the input streams and the
  directory watch. The existing `run`, `runBackground` and `connect` requests do not send it yet.
- **`watchDir` takes neither `include_entry` nor `allow_network_mounts`**; the official SDK's two options are not
  supported.
- **Compared with the official Python SDK 2.68.0:** its synchronous `send_input` takes a list of chunks in one call
  and has no input stream object, and its synchronous `watch_dir` returns a handle to pull events from with
  `get_new_events` instead of taking a callback. This SDK follows the JS SDK in both cases. Its `rename` and
  `get_info` return an empty file info instead of an error when the server returns none; `rename` and `getInfo`
  do the same here.
