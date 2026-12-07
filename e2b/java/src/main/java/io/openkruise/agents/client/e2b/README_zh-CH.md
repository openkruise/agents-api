# E2B Java SDK（管理客户端）

> **依赖导入**：该包未发布到官方 Maven 仓库，需手动下载项目并打包成 JAR 文件使用。

---

## 快速开始

```java
import io.openkruise.agents.client.e2b.*;

// 从环境变量读取 E2B_API_KEY 和 E2B_DOMAIN
ConnectionConfig config=new ConnectionConfig.Builder().build();

    SandboxApi api=new SandboxApi(config);

    // 创建 → 使用 → 关闭连接 + 显式终止 sandbox
    Sandbox sandbox=api.create("code-interpreter");
    try(sandbox){
    sandbox.commands.run("echo hello");
    sandbox.files.writeText("/tmp/demo.txt","Hello!");
    }finally{
    api.kill(sandbox.getSandboxID());  // 显式终止 sandbox
    }
```

**环境变量设置**：

```bash
export E2B_API_KEY="your-api-key"
export E2B_DOMAIN="your.domain.com"
```

完整示例：[生命周期管理](../examples/SandboxApiManagerExample.java) | [命令操作](../examples/SandboxCommandsExample.java) | [文件操作](../examples/SandboxFilesExample.java)

---

## 一、Sandbox 生命周期管理（SandboxApi）

`SandboxApi` 提供 Sandbox 的完整生命周期管理：创建、连接、查询、暂停、恢复和终止。

### 初始化

```java
// 从环境变量读取 E2B_API_KEY 和 E2B_DOMAIN
ConnectionConfig config=new ConnectionConfig.Builder().build();

    SandboxApi api=new SandboxApi(config);
```

### API 方法一览

| 方法                                                                                 | 说明                                    |
|------------------------------------------------------------------------------------|---------------------------------------|
| `create(String template)`                                                          | 从模板创建 sandbox                         |
| `create(NewSandbox body)`                                                          | 创建 sandbox（全部参数）                      |
| `connect(String sandboxID)`                                                        | 连接已有 sandbox                          |
| `connect(String sandboxID, int timeout)`                                           | 连接已有 sandbox（指定超时）                    |
| `list()`                                                                           | 列出所有运行中的 sandbox                      |
| `list(String metadata)`                                                            | 按 metadata 过滤列出                       |
| `list(String metadata, List<SandboxState> state, String nextToken, Integer limit)` | 分页 + 状态过滤                             |
| `getInfo(String sandboxID)`                                                        | 获取详情，404 → `SandboxNotFoundException` |
| `kill(String sandboxID)`                                                           | 终止 sandbox；`true` 成功，`false` 未找到      |
| `pause(String sandboxID)`                                                          | 暂停 sandbox，409 视为已暂停                  |
| `setTimeout(String sandboxID, int timeout)`                                        | 修改超时时间（秒）                             |

### 生命周期示例

```java
// ---- 创建 ----
Sandbox sandbox=api.create("code-interpreter");
    String id=sandbox.getSandboxID();

    // 全参数创建
    Sandbox sandbox2=api.create(new NewSandbox()
    .templateID("code-interpreter")
    .timeout(600)
    .envVars(Map.of("FOO","1")));

    // ---- 查询 ----
    SandboxInfo info=api.getInfo(id);
    List<SandboxInfo> all=api.list();

    // ---- 连接已有 sandbox ----
    Sandbox reconnected=api.connect(id);

    // ---- 暂停 / 修改超时 ----
    api.pause(id);
    api.setTimeout(id,600);

    // ---- 终止 ----
    api.kill(id);
```

### Sandbox 实例

`SandboxApi.create()` / `connect()` 返回 `Sandbox` 实例，它是数据面操作的入口：

| 方法/字段                | 说明                          |
|----------------------|-----------------------------|
| `sandboxID`          | Sandbox ID                  |
| `commands`           | 命令执行模块（`Commands`）          |
| `files`              | 文件系统模块（`Filesystem`）        |
| `codeInterpreter`    | 代码解释器模块（`CodeInterpreter`   |
| `getSandboxURL()`    | Sandbox envd URL            |
| `getConfig()`        | 连接配置                        |
| `getRuntimeClient()` | 底层 `RuntimeClient`          |
| `close()`            | 关闭连接（支持 try-with-resources） |

---

## 二、命令执行（Commands）

通过 `sandbox.commands` 操作容器内进程。底层基于 OkHttp + Connect Protocol，命令统一通过 `<shell> -l -c <cmd>` 执行（默认 shell 为 `/bin/bash`，可经 `RunOptions.shell()` 覆盖）。

### 方法一览

| 方法                                              | 说明                                    |
|-------------------------------------------------|---------------------------------------|
| `run(String cmd)`                               | **前台执行**：启动命令并等待完成，返回 `CommandResult`；非零退出抛 `CommandExitException`，流被截断抛 `SandboxException` |
| `run(String cmd, RunOptions options)`           | 前台执行（带选项，返回值与异常同上）                             |
| `runBackground(String cmd, RunOptions options)` | **后台启动**：返回 `CommandHandle`，调用方决定何时等待 |
| `list()`                                        | 列出所有运行中的进程，返回 `List<ProcessInfo>`     |
| `kill(int pid)`                                 | 向指定 PID 发送 SIGKILL                    |
| `sendInput(int pid, String data)`               | 向指定进程的 stdin 写入数据                     |
| `sendSignal(int pid, Signal signal)`            | 向指定进程发送信号                             |
| `closeStdin(int pid)`                           | 关闭指定进程的 stdin                         |
| `connect(int pid)`                              | 重新连接到已运行的进程，订阅其后续输出                   |
| `connect(int pid, ConnectOptions options)`      | 重连（带 per-call 选项，与 Start 相同的两层超时）        |

### RunOptions

```java
RunOptions opts=new RunOptions()
    .envs(Map.of("LANG","C"))               // 环境变量
    .cwd("/tmp")                              // 工作目录
    .user("nobody")                           // 以该用户执行（镜像内须已存在，不含 ':'）；仅作用于 run/runBackground；不设置 = 默认（root）
    .requestTimeoutMs(3000)                   // 等待命令启动的时间上限（毫秒）；命令启动后即解除。0 = 禁用该等待（Go：无禁用值）。不设置 = 客户端默认（60 秒）
    .timeoutMs(60000)                         // 整条命令流的时间上限（毫秒）：连接握手到结束事件。0 或不设置 = 不限制（E2B 官方 SDK 默认 60 秒，需要限制请显式设置）。超时只断流报错，进程仍在沙箱中运行
    .onStdout(line->System.out.print(line)) // 流式 stdout 回调
    .onStderr(line->System.err.print(line));// 流式 stderr 回调
```

### ConnectOptions

`connect` 与 `start` 一样支持两层 per-call 超时，由
`connect(int pid, ConnectOptions)` 的 `ConnectOptions` 配置：

```java
ConnectOptions opts = new ConnectOptions()
    .requestTimeoutMs(3000)                   // 等待 connect start event 的时间上限（毫秒）；事件到达即解除。0 = 禁用该等待（Go：无禁用值）。不设置 = 客户端默认（60 秒）
    .timeoutMs(60000)                         // 整条 connect 流的时间上限（毫秒）。0 或不设置 = 不限制。超时只断流报错，进程仍在沙箱中运行
```

### CommandResult

| 字段         | 类型       | 说明                                    |
|------------|----------|---------------------------------------|
| `stdout`   | `String` | 标准输出                                |
| `stderr`   | `String` | 标准错误                                |
| `exitCode` | `int`    | 退出码                                 |
| `error`    | `String` | 结束事件携带的服务端错误消息（如 spawn 失败）；正常退出为空 |

### CommandHandle

由 `runBackground()` / `connect()` 返回，实现 `AutoCloseable`：

| 方法                    | 说明                        |
|-----------------------|---------------------------|
| `getPid()`            | 返回进程 PID                  |
| `isCompleted()`       | 是否已完成                     |
| `waitForCompletion()` | 阻塞等待结束，返回 `CommandResult`；退出码非零时抛出 `CommandExitException`（携带完整结果），流被截断时抛出 `SandboxException` |
| `kill()`              | 终止进程；当 envd 报告进程已不存在时抛出 `IllegalStateException`（未发出信号，完成 claim 会回滚） |
| `disconnect()`        | 停止读取输出、不终止进程；阻塞中的 `waitForCompletion()` 会以异常失败 |
| `close()`             | 关闭流和底层资源                  |

### 示例

```java
// 前台执行
CommandResult res=sandbox.commands.run("pwd");
    System.out.println(res.getStdout());

    // 带选项执行 + 流式输出
    CommandResult res2=sandbox.commands.run("ls -la /tmp",
    new RunOptions().cwd("/tmp").onStdout(System.out::print));

    // 后台启动 + 主动 Kill —— try-with-resources 保证流一定被释放，
    // 即使进程已不存在导致 kill() 抛异常
    try (CommandHandle handle=sandbox.commands.runBackground("sleep 60",new RunOptions())) {
        System.out.println("pid = "+handle.getPid());
        handle.kill();
    }

    // 列出进程
    List<ProcessInfo> procs=sandbox.commands.list();
    for(ProcessInfo p:procs){
    System.out.printf("PID: %d, Cmd: %s%n",p.getPid(),p.getCmd());
    }
```

### 后台命令（Background Commands）

`runBackground` 本身就等价于官方 E2B SDK 的 `commands.run(cmd, background=True)`：启动命令后立即返回携带 pid 的 `CommandHandle`，不等待结束。`run` 是同时等待的阻塞便捷版。`disconnect()` 与 `connect(pid)` 不是启动后台命令所必需：它们是官方 `CommandHandle.disconnect()` / `commands.connect(pid)` 在后续生命周期上的对应物（断开不杀进程、按 pid 重附着）。

```java
// 后台启动：envd 确认 start 事件（携带 pid）后 runBackground 立即返回；
// 命令随后在沙箱内继续运行。
// timeoutMs(0) 禁用命令超时（对应官方 timeout=0；本 SDK 未设置与 0 均为
// 无限制，官方默认 60s）。
CommandHandle handle=sandbox.commands.runBackground(
    "sleep 60; echo done > /tmp/result.txt",new RunOptions().timeoutMs(0));
System.out.println("pid = "+handle.getPid());

// Disconnect 丢弃输出订阅但不杀进程；本客户端进程随后即可退出。
handle.disconnect();

// 之后，绑定同一沙箱的【新】客户端进程（先 SandboxApi.connect(sandboxID)）：
// 按 pid 重附着（pid 需自行持久化在进程之外）并等待结束。
CommandHandle h2=sandbox.commands.connect(pid);
CommandResult res=h2.waitForCompletion();
```

生命周期说明：

- `disconnect()`、超时或连接中断都只切断输出流——进程继续在沙箱内运行；终止永远是显式操作（`CommandHandle.kill()` / `Commands.kill(pid)`）。
- `waitForCompletion()` 返回时即释放输出流——正常完成与出错都会收口；`disconnect()` 只用于在命令结束前停止读取。
- 非零退出码使 `run()` / `waitForCompletion()` 抛出 `CommandExitException`，携带退出码、stdout/stderr 与 end 事件的错误信息。
- `kill()` 成功后再调用 `waitForCompletion()` 走快速路径，返回合成退出码 -1（envd 本身对 SIGKILL 也上报 -1）。
- 流式 stdout/stderr 只投递给启动命令的那条连接；重连拿不到历史输出。应把命令输出重定向到文件，重连后用 `sandbox.files.readText` 读回。
- 要从新客户端进程重连，sandboxID 与 pid 必须持久化在进程之外（文件/DB）；否则命令无法再次附着。

命令超时 vs 沙箱存活时间——两个不同的时钟：

| 时钟 | 约束范围 | 到期后果 |
|---|---|---|
| `RunOptions.timeoutMs`（0 = 无限制） | 命令的输出流 | 流报错失败；进程继续在沙箱内运行 |
| 沙箱存活时间（控制面，创建时经 `NewSandbox.timeout` 设定） | 整个沙箱 | 沙箱被销毁，后台进程随之终止 |

完整可运行的两阶段示例（后台启动 → 立即返回 → 断开 → 新进程重连 → 等待 → 读取结果文件 → kill）见本模块示例包（`io.openkruise.agents.client.examples`）的 `SandboxBackgroundCommandExample`；reconnect 阶段加 `-kill` 可用 `CommandHandle.kill()` 提前终止重连的进程（被杀进程上报 -1 退出码），而非等待其自然结束。

---

## 三、文件系统（Filesystem）

通过 `sandbox.files` 操作容器内文件。元数据操作走 envd Filesystem 服务，文件读写走 HTTP `/files` 端点。

### 方法一览

**目录操作**

| 方法                                     | 说明                   |
|----------------------------------------|----------------------|
| `listDir(String path)`                 | 列出目录条目（depth=1）      |
| `listDir(String path, int depth)`      | 列出目录条目（指定深度）         |
| `makeDir(String path)`                 | 递归创建目录；已存在返回 `false` |
| `move(String oldPath, String newPath)` | 重命名/移动文件或目录          |

**文件信息**

| 方法                     | 说明                       |
|------------------------|--------------------------|
| `exists(String path)`  | 路径是否存在                   |
| `getInfo(String path)` | 获取文件/目录信息，返回 `EntryInfo` |

**文件读写**

| 方法                                                    | 说明                            |
|-------------------------------------------------------|-------------------------------|
| `read(String path)`                                   | 读取文件内容（`byte[]`）              |
| `read(String path, String user)`                      | 读取文件内容（指定用户；缺省 → envd 默认用户） |
| `readText(String path)`                               | 读取文件内容（`String`，UTF-8）        |
| `readText(String path, String user)`                  | 读取文件内容（指定用户，UTF-8）            |
| `readStream(String path)`                             | 流式读取文件（`InputStream`，需关闭）     |
| `readStream(String path, String user)`                | 流式读取文件（指定用户，需关闭）          |
| `readTextStream(String path)`                         | 流式读取文本（`BufferedReader`，UTF-8，需关闭） |
| `readTextStream(String path, String user)`            | 流式读取文本（指定用户，需关闭）          |
| `write(String path, byte[] data)`                     | 写入文件（二进制），返回 `WriteInfo`      |
| `write(String path, byte[] data, String user)`        | 写入文件（指定用户），返回 `WriteInfo`     |
| `writeText(String path, String content)`              | 写入文件（文本，UTF-8），返回 `WriteInfo` |
| `writeText(String path, String content, String user)` | 写入文件（指定用户），返回 `WriteInfo`     |

**删除**

| 方法                    | 说明      |
|-----------------------|---------|
| `remove(String path)` | 删除文件或目录 |

**目录监听**

| 方法                                                                            | 说明           |
|-------------------------------------------------------------------------------|--------------|
| `watchDir(String path, Consumer<FilesystemEvent> onEvent)`                    | 监听目录变更事件     |
| `watchDir(String path, boolean recursive, Consumer<FilesystemEvent> onEvent)` | 监听目录变更（支持递归） |

### WatchHandle

| 方法            | 说明                |
|---------------|-------------------|
| `stop()`      | 停止监听并关闭底层 HTTP 资源 |
| `isStopped()` | 是否已停止             |

### 示例

```java
// 目录操作
sandbox.files.makeDir("/tmp/work");
    List<EntryInfo> entries=sandbox.files.listDir("/tmp");
    sandbox.files.move("/tmp/old.txt","/tmp/new.txt");
    sandbox.files.remove("/tmp/work");

    // 文件读写
    sandbox.files.writeText("/tmp/hello.txt","Hello, World!");
    String content=sandbox.files.readText("/tmp/hello.txt");

    // 二进制读写
    WriteInfo info=sandbox.files.write("/tmp/data.bin",new byte[]{0x01,0x02});
    byte[]data=sandbox.files.read("/tmp/data.bin");

    // 流式读取大文件（记得关闭）
    try (InputStream in = sandbox.files.readStream("/tmp/large.log")) {
        byte[] buffer = new byte[4096];
        while (in.read(buffer) != -1) { /* 处理 */ }
    }
    try (BufferedReader reader = sandbox.files.readTextStream("/tmp/large.log")) {
        String line;
        while ((line = reader.readLine()) != null) { /* 处理 */ }
    }

    // 目录监听
    WatchHandle wh=sandbox.files.watchDir("/tmp",true,event->
    System.out.printf("Event: %s %s%n",event.getType(),event.getName()));
    wh.stop();
```

---

## 四、代码解释器（CodeInterpreter）

通过 `sandbox.codeInterpreter` 在沙箱内执行代码。支持 Python、JavaScript、TypeScript、R、Java、Bash 等多种语言。

### 方法一览

| 方法                                                      | 说明                    |
|---------------------------------------------------------|-----------------------|
| `runCode(String code)`                                  | 执行 Python 代码（默认语言）    |
| `runCode(String code, String language)`                 | 执行指定语言的代码             |
| `runCode(String code, String language, RunCodeOptions)` | 执行代码（带选项：工作目录、环境变量等）  |
| `runCode(RunCodeRequest request)`                       | 执行代码（完整请求对象）          |
| `createCodeContext(String cwd, String language)`        | 创建代码执行上下文（可设置工作目录和语言） |
| `removeCodeContext(String contextId)`                   | 删除指定的代码执行上下文          |
| `listCodeContexts()`                                    | 列出所有代码执行上下文           |

### RunCodeOptions

```java
RunCodeOptions opts=new RunCodeOptions()
    .setCwd("/tmp")                              // 工作目录
    .setEnvVars(Map.of("DEBUG","true"))         // 环境变量
    .setTimeoutMs(30000L)                        // 超时时间（毫秒）
    .setContextId("context-id");                 // 使用指定的上下文（与 language 互斥）
```

### Context（代码执行上下文）

Context 用于维护独立的代码执行环境，每个 Context 有自己的工作目录和语言环境。

| 字段         | 类型       | 说明     |
|------------|----------|--------|
| `id`       | `String` | 上下文 ID |
| `language` | `String` | 编程语言   |
| `cwd`      | `String` | 工作目录   |

**注意**：使用 Context 时，`runCode()` 的 `language` 参数会被忽略（服务端要求 `context_id` 和 `language` 互斥）。

### Execution（执行结果）

| 字段               | 类型               | 说明                          |
|------------------|------------------|-----------------------------|
| `results`        | `List<Result>`   | 执行结果列表（text/html/image 等格式） |
| `logs`           | `Logs`           | 日志输出（stdout/stderr）         |
| `error`          | `ExecutionError` | 执行错误（如有）                    |
| `executionCount` | `Integer`        | 执行次数                        |

### Result（结果格式）

支持多种输出格式，类似 Jupyter notebook：

| 字段           | 类型                    | 说明       |
|--------------|-----------------------|----------|
| `text`       | `String`              | 纯文本输出    |
| `html`       | `String`              | HTML 输出  |
| `markdown`   | `String`              | Markdown |
| `png`        | `String` (base64)     | PNG 图片   |
| `jpeg`       | `String` (base64)     | JPEG 图片  |
| `svg`        | `String`              | SVG 图形   |
| `json`       | `Map<String, Object>` | JSON 数据  |
| `mainResult` | `boolean`             | 是否为主结果   |

### 示例

```java
// 执行 Python 代码
Execution result=sandbox.codeInterpreter.runCode("print('Hello from Python!')");
    for(String line:result.getLogs().getStdout()){
    System.out.println(line);
    }

    // 执行 JavaScript 代码
    Execution jsResult=sandbox.codeInterpreter.runCode(
    "console.log('Hello from JS!');",
    RunCodeLanguage.JAVASCRIPT.getValue()
    );

    // 带选项执行（环境变量）
    RunCodeOptions opts=new RunCodeOptions()
    .setEnvVars(Map.of("API_KEY","secret"));
    Execution result2=sandbox.codeInterpreter.runCode(
    "import os; print(os.environ.get('API_KEY'))",
    RunCodeLanguage.PYTHON.getValue(),
    opts
    );

    // 使用 Context 设置工作目录
    Context ctx=sandbox.codeInterpreter.createCodeContext("/tmp","python");
    System.out.println("Context created: "+ctx);

    RunCodeOptions ctxOpts=new RunCodeOptions()
    .setContextId(ctx.getId());
    Execution ctxResult=sandbox.codeInterpreter.runCode(
    "import os; print('CWD:', os.getcwd())",
    RunCodeLanguage.PYTHON.getValue(),
    ctxOpts
    );

    // 清理 Context
    sandbox.codeInterpreter.removeCodeContext(ctx.getId());

    // 列出所有 Context
    List<Context> contexts=sandbox.codeInterpreter.listCodeContexts();
    for(Context c:contexts){
    System.out.println(c);
    }

    // 获取主结果文本
    String mainText=result2.getText();
    System.out.println("Main result: "+mainText);

    // 流式执行（逐事件处理）
    RunCodeRequest request=new RunCodeRequest("for i in range(5): print(i)","python");
    sandbox.codeInterpreter.runCodeStreaming(request,event->{
    if(event instanceof StdoutEvent){
    System.out.print(((StdoutEvent)event).getText());
    }else if(event instanceof ErrorEvent){
    System.err.println("Error: "+((ErrorEvent)event).getError());
    }
    });
```

完整示例：[SandboxCodeInterpreterExample.java](../examples/SandboxCodeInterpreterExample.java)

---

## 五、SandboxInfo（不可变）

`SandboxInfo` 是 `list()` / `getInfo()` 的返回类型，**不可变对象**（所有字段 `final`，无 setters，`metadata` 和
`volumeMounts` 为 unmodifiable 集合）。

| 字段                    | 类型                         | 说明                  |
|-----------------------|----------------------------|---------------------|
| `sandboxID`           | `String`                   | Sandbox ID          |
| `templateID`          | `String`                   | 模板 ID               |
| `alias`               | `String`                   | 别名                  |
| `clientID`            | `String`                   | 客户端 ID              |
| `startedAt`           | `OffsetDateTime`           | 启动时间                |
| `endAt`               | `OffsetDateTime`           | 结束时间                |
| `cpuCount`            | `Integer`                  | CPU 数量              |
| `memoryMB`            | `Integer`                  | 内存（MB）              |
| `diskSizeMB`          | `Integer`                  | 磁盘（MB）              |
| `envdVersion`         | `String`                   | envd 版本             |
| `metadata`            | `Map<String, String>`      | 元数据（unmodifiable）   |
| `state`               | `String`                   | 状态                  |
| `volumeMounts`        | `List<SandboxVolumeMount>` | 卷挂载（unmodifiable）   |
| `envdAccessToken`     | `String`                   | envd 访问令牌（仅 detail） |
| `domain`              | `String`                   | 域名（仅 detail）        |
| `allowInternetAccess` | `Boolean`                  | 是否允许互联网（仅 detail）   |
| `network`             | `SandboxNetworkConfig`     | 网络配置（仅 detail）      |
| `lifecycle`           | `SandboxLifecycle`         | 生命周期（仅 detail）      |

> `list()` 返回的 `SandboxInfo` 仅包含基础字段，detail 专属字段为 `null`。

---

## 六、连接配置（ConnectionConfig）

### Scheme 与 Protocol

连接行为由 **Scheme** 和 **Protocol** 两个正交维度决定 URL 形态。

#### Protocol（路由协议）

| 值              | API URL                          | Sandbox URL                                     |
|----------------|----------------------------------|-------------------------------------------------|
| **Native（默认）** | `https://api.<domain>`           | `https://<port>-<sandboxID>.<domain>`           |
| **Private**    | `<scheme>://<domain>/kruise/api` | `<scheme>://<domain>/kruise/<sandboxID>/<port>` |

- **Native**：基于子域名路由，对应原生公网部署
- **Private**：基于路径前缀通过统一网关路由，适用于私有化或端口转发场景

### Builder 方法

| 方法                              | 说明                                        |
|---------------------------------|-------------------------------------------|
| `.apiKey(String)`               | API Key，写入请求头 `X-API-Key`                 |
| `.accessToken(String)`          | Access Token，写入请求头 `X-Access-Token`       |
| `.domain(String)`               | 域名，默认 `your.domain.com`                   |
| `.scheme(String)`               | URL scheme，默认 `https`                     |
| `.protocol(Protocol)`           | 路由协议，默认 `Protocol.NATIVE`                 |
| `.apiURL(String)`               | **最高优先级**：直接覆盖 API base URL               |
| `.sandboxBaseURL(String)`       | **最高优先级**：直接覆盖 sandbox envd base URL      |
| `.requestTimeoutMs(long)`       | 单次请求（list/kill/sendInput）的超时（毫秒）；同时限制 Start/ConnectToProcess 等待命令启动的时长。0 = 禁用；默认 60000 |
| `.port(int)`                    | envd 端口，默认 49983                          |
| `.codeInterpreterPort(int)`     | 代码解释器端口，默认 49999                          |
| `.debug(boolean)`               | 调试模式，kill/setTimeout 跳过实际调用               |
| `.headers(Map<String, String>)` | 自定义请求头                                    |
| `.addHeader(String, String)`    | 添加单个自定义请求头                                |
| `.httpClient(OkHttpClient)`     | 自定义 OkHttpClient，用于所有 HTTP 请求（代理、SSL、超时等） |

### 优先级

`apiURL` / `sandboxBaseURL`（显式覆盖） > `protocol` + `domain` 拼装 > 环境变量（`E2B_API_KEY`、`E2B_DOMAIN`） > 默认值

### 环境变量

Builder 构造时自动读取以下环境变量作为默认值，之后可通过 Builder 方法显式覆盖：

| 变量            | 说明         |
|---------------|------------|
| `E2B_API_KEY` | 默认 API Key |
| `E2B_DOMAIN`  | 默认域名       |

### 自定义 HTTP 客户端

你可以提供自定义的 `OkHttpClient` 来配置代理、SSL 证书、超时、拦截器等：

```java
import okhttp3.OkHttpClient;

import java.net.InetSocketAddress;
import java.net.Proxy;
import java.util.concurrent.TimeUnit;

// 构建自定义客户端，配置代理、SSL、超时等
OkHttpClient customClient=new OkHttpClient.Builder()
    .proxy(new Proxy(Proxy.Type.HTTP,new InetSocketAddress("proxy.host",8080)))
    .connectTimeout(30,TimeUnit.SECONDS)
    .readTimeout(120,TimeUnit.SECONDS)
    .build();

    ConnectionConfig config=new ConnectionConfig.Builder()
    .httpClient(customClient)  // 使用自定义客户端
    .build();

    SandboxApi api=new SandboxApi(config);
    Sandbox sandbox=api.create("code-interpreter");
```

**注意**：当提供 `httpClient` 时，它将直接用于所有 HTTP 请求（包括控制面 API 调用和数据面 Runtime 连接）。

---

## 七、K8s 直连模式

不通过 E2B 控制面，直接连接 K8s 集群中的 sandbox：

```java
import io.openkruise.agents.client.runtime.*;

RuntimeConfig config=new RuntimeConfig.Builder()
    .runtimeUrl("http://localhost:49983")
    .runtimeToken("your-token")
    .build();

    RuntimeClient client=RuntimeClient.create("sandbox-id",config);

    // 命令和文件操作
    CommandResult res=client.commands.run("echo hello");
    client.files.writeText("/tmp/test.txt","Hello!");

    client.close(); // 关闭连接 + 释放线程池
```

详见 Runtime 层文档：[README](../runtime/README.md) | [中文文档](../runtime/README_zh-CH.md)