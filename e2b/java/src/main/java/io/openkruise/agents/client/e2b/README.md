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

`SandboxApi` provides full lifecycle management for Sandboxes: create, connect, query, pause, resume, and kill.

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
| `getSandboxURL()`    | Sandbox envd URL                               |
| `getConfig()`        | Connection config                              |
| `getRuntimeClient()` | Underlying `RuntimeClient`                     |
| `close()`            | Close connection (supports try-with-resources) |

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
| `sendInput(int pid, String data)`               | Write data to stdin of the given process                             |
| `sendSignal(int pid, Signal signal)`            | Send a signal to the given process                                   |
| `closeStdin(int pid)`                           | Close stdin of the given process                                     |
| `connect(int pid)`                              | Reconnect to a running process, subscribe to its subsequent output   |
| `connect(int pid, ConnectOptions options)`      | Reconnect with per-call options (the same two limits as Start)        |

### RunOptions

```java
RunOptions opts=new RunOptions()
    .envs(Map.of("LANG","C"))               // Environment variables
    .cwd("/tmp")                              // Working directory
    .user("nobody")                           // Run as this user (must exist in the image, must not contain ':'); applies to run/runBackground only; unset = default (root)
    .requestTimeoutMs(3000)                   // Time limit (ms) for waiting the command to start; disarmed once the command starts. 0 disables the wait (Go: no disable value). Unset = client default (60s)
    .timeoutMs(60000)                         // Whole-stream time limit (ms): connect handshake to end event. Zero or unset = no limit (the official E2B SDK defaults to 60s; set it explicitly if you want that limit). On timeout the stream fails; the process keeps running
    .onStdout(line->System.out.print(line)) // Streaming stdout callback
    .onStderr(line->System.err.print(line));// Streaming stderr callback
```

### ConnectOptions

`connect` supports the same two per-call limits as `start`, configured via
`ConnectOptions` in `connect(int pid, ConnectOptions)`:

```java
ConnectOptions opts = new ConnectOptions()
    .requestTimeoutMs(3000)                   // Time limit (ms) for waiting for the connect start event; disarmed once it arrives. 0 disables the wait (Go: no disable value). Unset = client default (60s)
    .timeoutMs(60000)                         // Whole connect-stream time limit (ms). Zero or unset = no limit. On timeout the stream fails; the process keeps running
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
| `kill()`              | Kill the process; throws `IllegalStateException` when envd reports it is already gone (no signal sent, the completion claim is rolled back) |
| `disconnect()`        | Stop reading output without killing the process; a blocked `waitForCompletion()` fails with an exception |
| `close()`             | Close stream and underlying resources           |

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
- After a successful `kill()`, a subsequent `waitForCompletion()` returns the synthetic exit code -1 (envd itself also reports -1 for a SIGKILL).
- Streaming stdout/stderr is delivered only to the connection that started the command; a reconnect receives no historical output. Redirect the command's output to a file and read it back with `sandbox.files.readText` after reconnecting.
- To reconnect from a new client process, the sandboxID and pid must be persisted outside the process (file/DB); without them the command cannot be attached to again.

Command timeout vs sandbox lifetime — two different clocks:

| Clock | Bounds | On expiry |
|---|---|---|
| `RunOptions.timeoutMs` (0 = no limit) | the command's output stream | the stream fails; the process keeps running in the sandbox |
| sandbox lifetime (control plane, `NewSandbox.timeout` at creation) | the whole sandbox | the sandbox is destroyed and the background process dies with it |

A complete runnable two-phase example (background start → immediate return → disconnect → reconnect from a new process → wait → read the result file → kill) is `SandboxBackgroundCommandExample` in this module's examples (`io.openkruise.agents.client.examples`); run its reconnect phase with `-kill` to kill the reconnected process early via `CommandHandle.kill()` (reporting the -1 exit for the killed process) instead of waiting for natural completion.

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
| `move(String oldPath, String newPath)` | Rename/move a file or directory                 |

**File Information**

| Method                 | Description                                  |
|------------------------|----------------------------------------------|
| `exists(String path)`  | Check if path exists                         |
| `getInfo(String path)` | Get file/directory info, returns `EntryInfo` |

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
| `watchDir(String path, Consumer<FilesystemEvent> onEvent)`                    | Watch directory change events       |
| `watchDir(String path, boolean recursive, Consumer<FilesystemEvent> onEvent)` | Watch directory changes (recursive) |

### WatchHandle

| Method        | Description                                       |
|---------------|---------------------------------------------------|
| `stop()`      | Stop watching and close underlying HTTP resources |
| `isStopped()` | Whether the watch has been stopped                |

### Examples

```java
// Directory operations
sandbox.files.makeDir("/tmp/work");
    List<EntryInfo> entries=sandbox.files.listDir("/tmp");
    sandbox.files.move("/tmp/old.txt","/tmp/new.txt");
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
| `.requestTimeoutMs(long)`       | Timeout for single requests (list/kill/sendInput); also limits how long Start/ConnectToProcess wait for a command to start. 0 disables; default 60000. `VolumeApi.create` adds the server-side PVC wait to a positive timeout, see [VolumeApi](#8-volume-management-volumeapi) |
| `.port(int)`                    | envd port, default 49983                                               |
| `.codeInterpreterPort(int)`     | Code interpreter port, default 49999                                   |
| `.debug(boolean)`               | Debug mode; kill/setTimeout skip actual calls                          |
| `.headers(Map<String, String>)` | Custom request headers, sent with every request (sandbox and volume control plane, envd runtime). Per-call headers: see [VolumeApi](#8-volume-management-volumeapi) |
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

## 8. Volume Management (VolumeApi)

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
