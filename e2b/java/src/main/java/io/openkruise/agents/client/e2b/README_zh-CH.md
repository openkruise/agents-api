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

`SandboxApi` 提供 Sandbox 的完整生命周期管理：创建、连接、查询、暂停、恢复和终止，另含快照与网络配置更新。`TemplateApi` 负责模板的列表、查询和删除。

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
| `createSnapshot(String sandboxID)`                                                  | 为 sandbox 创建快照；404 → `SandboxNotFoundException` |
| `createSnapshot(String sandboxID, String name)`                                     | 创建带名称的快照                               |
| `listSnapshots(String sandboxID)`                                                    | 列出 sandbox 的快照                          |
| `listSnapshots(String sandboxID, String nextToken, Integer limit)`                   | 分页列出快照；`nextToken` 为下一页游标                   |
| `deleteSnapshot(String snapshotID)`                                                   | 删除快照；未找到返回 `false`                       |
| `updateNetwork(String sandboxID, SandboxNetworkUpdateConfig network)`                 | 替换出网配置；404 → `SandboxNotFoundException`    |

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

    // ---- 快照：快照 ID 可代替模板 ID 传给 create() ----
    SnapshotInfo snapshot=api.createSnapshot(id,"my-snapshot");
    SnapshotListResult page=api.listSnapshots(id);
    Sandbox restored=api.create(snapshot.getSnapshotID());
    api.deleteSnapshot(snapshot.getSnapshotID());

    // ---- 更新网络配置 ----
    api.updateNetwork(id,new SandboxNetworkUpdateConfig().allowOut(Arrays.asList("10.0.0.0/8")));

    // ---- 模板 ----
    TemplateApi templates=new TemplateApi(config);
    List<TemplateInfo> templateList=templates.list();
    TemplateDetail detail=templates.getInfo("code-interpreter");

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
| `codeInterpreter`    | 代码解释器模块（`CodeInterpreter`）        |
| `pty`                | 伪终端模块（`Pty`）                     |
| `getSandboxURL()`    | Sandbox envd URL            |
| `getConfig()`        | 连接配置                        |
| `getRuntimeClient()` | 底层 `RuntimeClient`          |
| `createSnapshot(String name)` | 为当前 sandbox 创建快照（`SnapshotInfo`）；无参重载只在 `SandboxApi` 上提供 |
| `listSnapshots()`    | 列出当前 sandbox 的快照（`SnapshotListResult`）  |
| `listSnapshots(String nextToken, Integer limit)` | 分页列出当前 sandbox 的快照；`nextToken` 为下一页游标，`limit` 为每页条数（最多 100）  |
| `close()`            | 关闭连接（支持 try-with-resources） |

### 快照（Snapshots）

快照从运行中的 sandbox 创建，其 ID 可代替模板 ID 传给 `SandboxApi.create`，基于快照启动新的 sandbox——对应官方的 `sandbox.createSnapshot` / `SandboxApi.createSnapshot`。

```java
SnapshotInfo snapshot=api.createSnapshot(sandboxID,"my-snapshot");
    String snapshotID=snapshot.getSnapshotID();

    // 逐页列出 sandbox 的快照。getNextToken() 为下一页游标，没有下一页时为空串。
    String nextToken=null;
    while (true) {
        SnapshotListResult page=api.listSnapshots(sandboxID,nextToken,10);
        nextToken=page.getNextToken();
        if (nextToken.isEmpty()) {
            break;
        }
    }

    // 基于快照启动新的 sandbox
    Sandbox restored=api.create(snapshotID);

    // 删除快照。与官方 SDK 一样（SandboxApi.deleteSnapshot），删除是 SandboxApi 层的操作。
    boolean deleted=api.deleteSnapshot(snapshotID);
```

`SnapshotInfo` 提供 `getSnapshotID()` 和 `getNames()`；`SnapshotListResult` 提供 `getSnapshots()`（`List<SnapshotInfo>`）和 `getNextToken()`。在 `Sandbox` 上，`sandbox.createSnapshot(name)`、`sandbox.listSnapshots()` 与 `sandbox.listSnapshots(nextToken, limit)` 始终限定于该 sandbox。管理面每页最多返回 100 条快照，把 `getNextToken()` 作为 `nextToken` 传入即可读取下一页。空白 `nextToken` 与小于等于 0 的 `limit` 像 `null` 一样不会上送（即第一页与服务端默认页大小）。创建快照只接受名称，不支持官方的 `mode` 选项；但 Kruise Agents 并不使用该名称：快照只以 ID 标识，`getNames()` 返回空列表。

- 创建快照只接受名称，不支持官方的 `mode` 选项。
- 不支持官方 `list_snapshots` 的 `name` 过滤：Kruise Agents 不按名称过滤快照。
- 在 Kruise Agents 上，删除不存在的快照同样返回成功，因此 `deleteSnapshot` 在那里恒返回 `true`（E2B 云返回 404，得到 `false`）。

### 模板 API（TemplateApi）

`TemplateApi` 负责模板的列表、查询和删除。快照的删除走同一个操作，`SandboxApi.deleteSnapshot` 即基于它实现。

```java
TemplateApi templates=new TemplateApi(config); // 与 SandboxApi 使用同一个 ConnectionConfig

    List<TemplateInfo> list=templates.list();                   // 一次返回团队的全部模板
    TemplateDetail info=templates.getInfo("code-interpreter");  // 单个模板及其构建记录
    boolean deleted=templates.delete("my-template");            // 未找到时返回 false
```

| 方法                                                | 说明                                        |
|-----------------------------------------------------|-------------------------------------------|
| `list()`                                            | 列出团队的模板，不分页                           |
| `getInfo(String templateID)`                        | 查询单个模板及其构建记录；404 抛 `ApiException`         |
| `delete(String templateID)`                         | 删除模板或快照；未找到返回 `false`                     |

`TemplateInfo` 提供模板的资源规格、构建状态和使用计数（`getTemplateID()`、`getBuildID()`、`getNames()`、`isPublic()`、`getBuildStatus()`、`getCpuCount()`、`getMemoryMB()`、`getDiskSizeMB()`、`getEnvdVersion()`、`getBuildCount()`、`getSpawnCount()`、`getCreatedAt()`、`getUpdatedAt()`、`getLastSpawnedAt()`）；`TemplateDetail` 提供 `getTemplateID()`、`getNames()`、`isPublic()`、`getSpawnCount()`、三个时间戳和 `getBuilds()`（`List<TemplateBuild>`）。

在 Kruise Agents 上，删除不存在的模板同样返回成功，因此 `delete` 在那里恒返回 `true`。

### 更新网络配置（Network Update）

`SandboxApi.updateNetwork` 用于替换运行中 sandbox 的出网配置——对应官方的 `sandbox.updateNetwork` / `SandboxApi.updateNetwork`：

```java
api.updateNetwork(sandboxID,new SandboxNetworkUpdateConfig()
    .allowOut(Arrays.asList("10.0.0.0/8"))); // 整份出网配置被替换
```

`SandboxNetworkUpdateConfig`（生成模型，位于 `io.openkruise.agents.client.e2b.api.models`）包含 `allowOut`、`denyOut`、`rules` 和 `allowInternetAccess`。每次调用都会携带 `rules`，因此未重复传入的七层规则会被移除。Kruise Agents 在 sandbox 仍在创建中时返回 409，在 sandbox 不存在或处于不允许更新的状态时返回 404，配置无效时返回 400，均以 `ApiException` 抛出。在 Kruise Agents 上，`allowInternetAccess` 仅对以网络策略注解创建的 sandbox 生效（见第八节）。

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
| `sendInput(int pid, String data)`               | 向指定进程的 stdin 写入数据（每次调用一个请求）                  |
| `sendSignal(int pid, Signal signal)`            | 向指定进程发送信号（`Signal.SIGNAL_SIGTERM` 等）；未找到返回 `false`          |
| `closeStdin(int pid)`                           | 关闭指定进程的 stdin，即发送 EOF。需要 envd 支持（见第八节）      |
| `streamInput(int pid)`                         | 打开一条有序输入流写入进程 stdin，返回 `CommandInputHandle`              |
| `streamInput(int pid, StreamInputOpts options)` | 同上，并设置该流的时间上限                                 |
| `connect(int pid)`                              | 重新连接到已运行的进程，订阅其后续输出                   |
| `connect(int pid, ConnectOptions options)`      | 重连（带 per-call 选项，与 Start 相同的两层超时，以及输出回调）             |

### RunOptions

```java
RunOptions opts=new RunOptions()
    .envs(Map.of("LANG","C"))               // 环境变量
    .cwd("/tmp")                              // 工作目录
    .user("nobody")                           // 以该用户执行（镜像内须已存在，不含 ':'）；仅作用于 run/runBackground；不设置 = 默认（root）
    .stdin(true)                              // 允许向进程 stdin 写入（sendInput、streamInput、closeStdin）
    .tag("my-task")                           // 命令标签；list() 通过 ProcessInfo.getTag() 返回。不设置 = 不打标签
    .requestTimeoutMs(3000)                   // 等待命令启动的时间上限（毫秒）；命令启动后即解除。0 = 禁用该等待（Go：无禁用值）。不设置 = 客户端默认（60 秒）
    .timeoutMs(60000)                         // 整条命令流的时间上限（毫秒）：连接握手到结束事件。0 或不设置 = 不限制（E2B 官方 SDK 默认 60 秒，需要限制请显式设置）。超时只断流报错，进程仍在沙箱中运行
    .onStdout(line->System.out.print(line)) // 流式 stdout 回调，每到达一块数据调用一次
    .onStderr(line->System.err.print(line));// 流式 stderr 回调，每到达一块数据调用一次
```

### ConnectOptions

`connect` 与 `start` 一样支持两层 per-call 超时，由
`connect(int pid, ConnectOptions)` 的 `ConnectOptions` 配置：

```java
ConnectOptions opts = new ConnectOptions()
    .requestTimeoutMs(3000)                   // 等待 connect start event 的时间上限（毫秒）；事件到达即解除。0 = 禁用该等待（Go：无禁用值）。不设置 = 客户端默认（60 秒）
    .timeoutMs(60000)                         // 整条 connect 流的时间上限（毫秒）。0 或不设置 = 不限制。超时只断流报错，进程仍在沙箱中运行
    .onStdout(chunk->System.out.print(chunk)) // stdout 回调，每到达一块数据调用一次（连接之前产生的输出不会重放）
    .onStderr(chunk->System.err.print(chunk));// stderr 回调，每到达一块数据调用一次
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
| `kill()`              | 终止进程；当 envd 报告进程已不存在时抛出 `IllegalStateException`（未发出信号，完成 claim 会回滚），当句柄创建时未带 kill action 时同样抛出（不会 claim 任何状态） |
| `disconnect()`        | 停止读取输出、不终止进程；阻塞中的 `waitForCompletion()` 会以异常失败 |
| `close()`             | 关闭流和底层资源                  |

句柄从 `runBackground()` / `connect()` 返回的那一刻起，就在后台线程上读取输出流，与官方 E2B SDK 一致：`RunOptions.onStdout` / `onStderr` 和 `ConnectOptions.onStdout` / `onStderr` 回调随数据到达即被调用，无需调用 `waitForCompletion()`。`waitForCompletion()` 只等待结束并返回累积的结果；它可以被调用多次，每次返回相同结果或抛出相同异常。当流在结束事件之前被切断时——`disconnect()` 之后、`timeoutMs` 到期、流出错——它失败且不返回结果；这些情况下 `isCompleted()` 始终为 `false`。回调在句柄的读线程上执行，不要在其中长时间阻塞。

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
- `kill()` 成功后再调用 `waitForCompletion()` 走快速路径，返回合成退出码 -1（envd 本身对 SIGKILL 也上报 -1）。`kill()` 不会关闭输出流：若 envd 在此之后保持静默，句柄的读线程会一直持有该流（及其连接）直到句柄被关闭——关闭句柄（例如使用 try-with-resources）即可释放。
- 流式 stdout/stderr 只投递给启动命令的那条连接；重连拿不到历史输出。应把命令输出重定向到文件，重连后用 `sandbox.files.readText` 读回。
- 要从新客户端进程重连，sandboxID 与 pid 必须持久化在进程之外（文件/DB）；否则命令无法再次附着。

命令超时 vs 沙箱存活时间——两个不同的时钟：

| 时钟 | 约束范围 | 到期后果 |
|---|---|---|
| `RunOptions.timeoutMs`（0 = 无限制） | 命令的输出流 | 流报错失败；进程继续在沙箱内运行 |
| 沙箱存活时间（控制面，创建时经 `NewSandbox.timeout` 设定） | 整个沙箱 | 沙箱被销毁，后台进程随之终止 |

完整可运行的两阶段示例（后台启动 → 立即返回 → 断开 → 新进程重连 → 等待 → 读取结果文件 → kill）见本模块示例包（`io.openkruise.agents.client.examples`）的 `SandboxBackgroundCommandExample`；reconnect 阶段加 `-kill` 可用 `CommandHandle.kill()` 提前终止重连的进程（被杀进程上报 -1 退出码），而非等待其自然结束。

### 输入流、信号与关闭 stdin

`sendInput` 每次调用发送一块输入。对于交互式命令，用 `streamInput` 打开一条有序输入流，并通过返回的 `CommandInputHandle` 写入，对应官方的 `sandbox.commands.streamInput(pid)`：

```java
CommandHandle handle=sandbox.commands.runBackground("cat",new Commands.RunOptions().stdin(true));
    int pid=(int)handle.getPid();

    // 可选：new Commands.StreamInputOpts().timeoutMs(120000)
    try (CommandInputHandle in=sandbox.commands.streamInput(pid)) {
    in.send("hello ".getBytes(StandardCharsets.UTF_8)); // 只是把输入按调用顺序入队
    in.send("world\n");                                  // String 重载（UTF-8）
    } // close()：结束输入流，并等待运行时确认

    // 向运行中的进程发送信号（未找到时与 kill 一样返回 false）
    boolean sent=sandbox.commands.sendSignal(pid,Signal.SIGNAL_SIGTERM);

    // 向以 stdin(true) 启动的进程发送 EOF。需要 envd 支持（见第八节）。
    // 官方 SDK 把这个调用放在命令句柄上；这里与同样按 PID 寻址的 sendInput 放在一起。
    sandbox.commands.closeStdin(pid);
```

| 方法                              | 说明                                                                                     |
|-------------------------------------|-------------------------------------------------------------------------------------------------|
| `send(byte[] data)` / `send(String data)` | 按调用顺序把输入入队。流已失败时抛 `SandboxException`；句柄已关闭或其流已结束时抛 `IllegalStateException` |
| `close()`                           | 结束输入流并等待运行时确认；可多次调用。**不会**发送 EOF |

- **结束输入流不等于向进程发送 EOF**：`cat` 会一直运行，直到 `closeStdin` 关闭其 stdin 或将其终止。
- `StreamInputOpts.timeoutMs` 约束整条输入流。不设置时与官方 SDK 一样默认 60 秒，`0` 表示不限制，负数抛出 `IllegalArgumentException`。流空闲时客户端会发送保活。
- 与官方 Python SDK 2.68.0 的差异：其同步版 `send_input` 一次接收一组数据块，没有输入流对象。本 SDK 在此以官方 JS SDK 为准。
- 必须设置 `RunOptions.stdin(true)`，进程才能读取输入。
- `RunOptions.tag("...")` 为命令打标签；`list()` 通过 `ProcessInfo.getTag()` 返回。

### 伪终端（PTY）

`sandbox.pty`（`Pty` 类型，也可通过 `RuntimeClient.pty` 获取）在伪终端中运行一个交互式 shell，对应官方的 `sandbox.pty.create` / `sandbox.pty.connect`。PTY 有自己的一套输入方法和自己的输出回调：其输出是一路字节流，投递给 `onData`——既不进入 stdout 回调，也不进入 `waitForCompletion()` 的结果。

```java
CommandHandle handle=sandbox.pty.create(new Pty.PtyCreateOptions()
    .cols(80)
    .rows(24)
    .onData(data->System.out.print(new String(data,StandardCharsets.UTF_8)))
    .timeoutMs(2*60*1000L)); // 不设置 = 默认 60 秒，0 = 不限制
    int pid=(int)handle.getPid();

    sandbox.pty.sendInput(pid,"echo hello\n".getBytes(StandardCharsets.UTF_8));
    sandbox.pty.resize(pid,120,40);

    // 通过一条有序流写入，而不是每块输入一个请求
    try (CommandInputHandle in=sandbox.pty.streamInput(pid)) {
    in.send("echo more\n");
    }

    handle.disconnect(); // shell 继续运行
    CommandHandle h2=sandbox.pty.connect(pid,
    new Pty.PtyConnectOptions().onData(data->System.out.print(new String(data,StandardCharsets.UTF_8))));
    h2.kill();
```

| 方法                                                                  | 说明                                                              |
|-------------------------------------------------------------------------|--------------------------------------------------------------------------|
| `create(PtyCreateOptions options)`                                      | 在新 PTY 中启动交互式登录 shell（`/bin/bash -i -l`），返回该 shell 的 `CommandHandle` |
| `connect(int pid)` / `connect(int pid, PtyConnectOptions options)`      | 按 PID 连接运行中的 PTY（PID 可由 `commands.list()` 列出）           |
| `sendInput(int pid, byte[] data)`                                       | 向 PTY 发送输入（每次调用一个请求）                            |
| `streamInput(int pid)` / `streamInput(int pid, StreamInputOpts options)` | 打开写入 PTY 的有序输入流（与 stdin 共用 `CommandInputHandle`） |
| `resize(int pid, int cols, int rows)`                                   | 调整终端大小                                                      |
| `kill(int pid)`                                                         | 以 SIGKILL 终止 PTY；未找到返回 `false`                 |

```java
Pty.PtyCreateOptions opts=new Pty.PtyCreateOptions()
    .cols(80).rows(24)            // 终端大小
    .onData(data->{/* ... */})    // 随数据到达接收 PTY 输出；不设置则丢弃输出
    .timeoutMs(120000)            // 输出流的时间上限。不设置 = 默认 60 秒（与官方 SDK 一致）；0 = 不限制；负数抛出 IllegalArgumentException
    .requestTimeoutMs(3000)      // 等待 PTY 启动的时间上限；0 = 禁用等待，不设置 = 客户端默认（60 秒）
    .user("nobody")               // 以该用户运行 shell（规则同 RunOptions.user）
    .envs(Map.of("LANG","C"))     // 环境变量；TERM、LANG、LC_ALL 默认为 xterm-256color 与 C.UTF-8
    .cwd("/tmp");                 // 工作目录；不设置 = 该用户的 home 目录

    Pty.PtyConnectOptions connectOpts=new Pty.PtyConnectOptions()
    .onData(data->{/* ... */})    // 同上
    .timeoutMs(120000)            // 语义同 PtyCreateOptions.timeoutMs
    .requestTimeoutMs(3000);      // 语义同 PtyCreateOptions.requestTimeoutMs
```

返回的 `CommandHandle` 是该 shell 进程的句柄：`getPid()`、`waitForCompletion()`（等待 shell 退出）、`isCompleted()`、`disconnect()`（停止接收输出，shell 继续运行）和 `kill()`。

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
| `rename(String oldPath, String newPath)` | 重命名/移动文件或目录，返回 `EntryInfo`；服务端未返回信息时返回空的 `EntryInfo`（此时 `getType()` 返回 `null`），与官方 E2B Python SDK 2.68.0 一致 |
| `move(String oldPath, String newPath)` | **已废弃**，`rename` 的别名；仅返回请求是否成功（`boolean`）         |

**文件信息**

| 方法                     | 说明                       |
|------------------------|--------------------------|
| `exists(String path)`  | 路径是否存在                   |
| `getInfo(String path)` | 获取文件/目录信息，返回 `EntryInfo`；服务端未返回信息时返回空的 `EntryInfo`（此时 `getType()` 返回 `null`），与官方 E2B Python SDK 2.68.0 一致 |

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
| `watchDir(String path, Consumer<FilesystemEvent> onEvent)`                    | 监听目录变更事件（不递归）    |
| `watchDir(String path, boolean recursive, Consumer<FilesystemEvent> onEvent)` | 监听目录变更（支持递归） |
| `watchDir(String path, WatchOptions options)`                                 | 带选项监听：时间上限与 `onExit` 回调     |

### WatchHandle

| 方法            | 说明                |
|---------------|-------------------|
| `stop()`      | 停止监听并关闭底层 HTTP 资源 |
| `isStopped()` | 是否已停止             |

### 目录监听（Directory Watching）

`watchDir` 在后台线程上把目录的变更投递给回调，直到监听结束：

```java
CountDownLatch exited=new CountDownLatch(1);
    AtomicReference<SandboxException> exitError=new AtomicReference<>();
    WatchHandle watch=sandbox.files.watchDir("/tmp/work",new Filesystem.WatchOptions()
    .recursive(true)
    .timeoutMs(30*1000L)      // 不设置 = 默认 60 秒，0 = 不限制
    .onEvent(event->System.out.printf("%s %s%n",event.getType(),event.getName())) // 例如 "CREATE sub/b.txt"
    .onExit(error->{exitError.set(error);exited.countDown();}));
    // ...
    watch.stop();              // onExit 被调用一次，参数为 null
    exited.await(15,TimeUnit.SECONDS); // exitError：结束监听的错误（超时、流失败），stop() 之后为 null
```

| `WatchOptions`                           | 说明                                                                                                      |
|------------------------------------------|--------------------------------------------------------------------------------------------------------------|
| `recursive(boolean)`                     | 同时监听子目录                                                                                                  |
| `timeoutMs(long)`                        | 整个监听的时间上限。不设置 = 默认 60 秒；`0` = 不限制；负数抛出 `IllegalArgumentException`                            |
| `requestTimeoutMs(long)`                 | 等待监听启动的时间上限。`0` = 禁用等待；不设置 = 客户端默认（60 秒）                                                 |
| `onEvent(Consumer<FilesystemEvent>)`     | 每个事件到达时在监听的读线程上被调用                                                                              |
| `onExit(Consumer<SandboxException>)`     | 监听结束时恰好调用一次：参数是结束监听的错误，`stop()` 之后为 `null`                                                |

`WatchHandle.FilesystemEvent` 提供 `getName()`（变更条目的路径，相对于被监听的目录）和 `getType()`（`WatchHandle.FilesystemEventType`：`CHMOD`、`CREATE`、`REMOVE`、`RENAME`、`WRITE`）。

- `watchDir` 在运行时确认监听后返回，事件随后投递。本 SDK 不认识的事件类型会被跳过。
- 监听在调用 `WatchHandle.stop()`（`onExit(null)`）、`timeoutMs` 到期或流出错时结束。`stop()` 可多次调用。
- `watchDir` 不支持 `include_entry` 与 `allow_network_mounts`。
- 与官方 Python SDK 的差异：其同步版 `watch_dir` 返回一个句柄，需用 `get_new_events` 拉取事件，而不是传入回调。本 SDK 在此以官方 JS SDK 为准。

### 示例

```java
// 目录操作
sandbox.files.makeDir("/tmp/work");
    List<EntryInfo> entries=sandbox.files.listDir("/tmp");
    EntryInfo renamed=sandbox.files.rename("/tmp/old.txt","/tmp/new.txt");
    System.out.println(renamed.getPath());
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

    // 带时间上限的目录监听
    WatchHandle wh2=sandbox.files.watchDir("/tmp",new Filesystem.WatchOptions()
    .timeoutMs(30000)
    .onEvent(event->System.out.printf("Event: %s %s%n",event.getType(),event.getName())));
    wh2.stop();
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
| `.requestTimeoutMs(long)`       | 单次请求（list/kill/sendInput）的超时（毫秒）；同时限制 Start/ConnectToProcess 等待命令启动的时长。0 = 禁用；默认 60000。`VolumeApi.create` 只对正值追加服务端等待 PVC 的时间，见 [VolumeApi](#九卷管理volumeapi) |
| `.port(int)`                    | envd 端口，默认 49983                          |
| `.codeInterpreterPort(int)`     | 代码解释器端口，默认 49999                          |
| `.debug(boolean)`               | 调试模式，kill/setTimeout 跳过实际调用               |
| `.headers(Map<String, String>)` | 自定义请求头，随所有请求发送（sandbox 控制面、volume 控制面、envd 运行时）。按次传头见 [VolumeApi](#九卷管理volumeapi) |
| `.addHeader(String, String)`    | 添加单个自定义请求头，随所有请求发送，同 `.headers(...)`                |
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

---

## 八、在 Kruise Agents 上与 E2B 官方 SDK 的差异

本 API 以 E2B 官方 SDK 为准，本版本对照的是官方 E2B Python SDK 2.68.0。Kruise Agents 不支持的部分，在其上的表现如下（连接 E2B 云时遵循官方行为）：

| 官方 SDK                                                    | 在 Kruise Agents 上                                                                                                    |
|-----------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------|
| `secure`（`NewSandbox.secure`）                                   | 被忽略：Kruise Agents 忽略该字段                                               |
| `mcp`（`NewSandbox.mcp`）                                        | 不生效                                                                                                            |
| `network.allowPublicTraffic`（`SandboxNetworkConfig`）            | 不生效                                                                                                            |
| `network.maskRequestHost`（`SandboxNetworkConfig`）              | 一旦设置即返回 400                                                                               |
| `egressProxy`                                                   | 一旦设置即返回 400。本 SDK 无法设置它：`SandboxNetworkConfig` 没有该字段 |
| `commands.closeStdin`（`Commands.closeStdin`）                    | 取决于沙箱中运行的 envd，见下文 |
| `sandbox.updateNetwork`（`allowInternetAccess`）                 | 仅对以网络策略注解创建的 sandbox 生效，走旧 TrafficPolicy 后端的 sandbox 会忽略该字段；`allowOut`、`denyOut` 和 `rules` 在两种情况下都正常生效 |
| Kruise Agents 上没有路由的端点（卷内容操作） | 404                                                                                          |

- **`Commands.closeStdin` 需要 envd 支持。** 在 Kruise Agents 上，能否调用取决于目标沙箱中运行的 envd 是否实现 `CloseStdin` RPC。若未实现，调用会失败，不会向进程发送 EOF。无论是否支持该 RPC，使用 `CommandInputHandle.close` 结束输入流都不会发送 EOF。官方 E2B Python SDK 2.68.0 还会在管理面上报的 envd 版本低于 0.5.2 时直接报错。本 SDK 不做这项检查：Kruise Agents 上报的版本是固定值（sandbox 为 `0.2.10`，模板为 `0.1.1`），不随沙箱里实际运行的 envd 变化，按它检查会把所有 sandbox 都拒绝。
- **`sendInput`、`closeStdin` 和 `streamInput` 是 `Commands` 的方法**（PTY 上是 `Pty` 的方法），按 PID 寻址；官方 SDK 把它们放在命令句柄上。`sendSignal` 同理。
- **`connect` 与 `Pty.connect` 会校验运行时返回的 PID。** 返回的 PID 与请求的不一致时调用失败；Go SDK 则以运行时返回的 PID 为准。只有运行时把流挂到了另一个进程上时两者才有差别。
- **新增流的默认时限为 60 秒。** `PtyCreateOptions.timeoutMs`、`PtyConnectOptions.timeoutMs`、`StreamInputOpts.timeoutMs` 和 `WatchOptions.timeoutMs` 遵循官方默认值：不设置即 60 秒，`0` 表示不限制，负数抛出 `IllegalArgumentException`（官方 SDK 以 0 表示“不限制”）。`RunOptions.timeoutMs` 和 `ConnectOptions.timeoutMs` 保持原有规则：不设置或 0 表示不限制。
- **新增流的 `requestTimeoutMs(0)` 表示禁用等待。** `PtyCreateOptions.requestTimeoutMs`、`PtyConnectOptions.requestTimeoutMs` 和 `WatchOptions.requestTimeoutMs` 与 `RunOptions` 规则一致：不设置回落到客户端级请求超时，`0` 禁用等待，负数抛出 `IllegalArgumentException`。Go SDK 与此不同：那边 `RequestTimeout` 没有可以禁用等待的取值，零值和负值都回落到客户端级请求超时。
- **`Keepalive-Ping-Interval` 只在新增的流上发送**：PTY 创建/连接、输入流和目录监听。既有的 `run`、`runBackground` 和 `connect` 请求暂不发送。
- **`watchDir` 不支持 `include_entry` 与 `allow_network_mounts`。**
- **快照与模板。** 在 Kruise Agents 上，`deleteSnapshot` 和 `TemplateApi.delete` 恒返回 `true`，即使快照或模板不存在。`TemplateApi.list` 一次返回全部模板，因为 Kruise Agents 不对模板分页。`list` 和 `getInfo` 读取的是 `/templates`，官方 SDK 使用 `/v2/templates`。创建快照只接受名称，不支持官方的 `mode`。对没有快照或不存在的 sandbox 调用 `listSnapshots` 返回空列表：Kruise Agents 对此返回 200，与 Go SDK 一致。
- **模板构建与 `/v2/templates` 本 SDK 暂未封装。** Kruise Agents master 已提供这些路由（模板预留与构建、构建状态、文件上传、分页的 `GET /v2/templates`、模板别名）；不含这些路由的 Kruise Agents 版本返回 404。`TemplateApi` 仍读取 `/templates`。

---

## 九、卷管理（VolumeApi）

`VolumeApi` 在控制面管理卷：创建、连接、查询、列出、销毁。官方 E2B SDK 的卷内容操作（读、写、列文件）不在本客户端内：Agents 服务端没有卷内容 API。请在挂载了卷的 sandbox 内读写卷文件。

### 方法一览

| 方法                                      | 说明                                                          |
|-------------------------------------------|---------------------------------------------------------------|
| `create(String name)`                     | 不带存储头创建卷，存储选项由服务端默认值填充                        |
| `create(String name, Map<String, String> headers)` | 按次传头创建卷，例如下面的存储头                                 |
| `connect(String volumeID)`                | 返回已有卷的句柄，卷不存在时抛 `VolumeNotFoundException`            |
| `getInfo(String volumeID)`                | 返回卷的描述和认证 token（`VolumeAndToken`）                      |
| `list()`                                  | 列出所有卷，空响应返回空列表                                     |
| `destroy(String volumeID)`                | 删除卷，卷不存在时返回 `false`                                   |

卷只能按 ID 查询（`Volume.getVolumeID()`），不能按名称。

### 示例

```java
ConnectionConfig config = new ConnectionConfig.Builder()
    .apiKey(System.getenv("E2B_API_KEY"))
    .domain(System.getenv("E2B_DOMAIN"))
    .build();

VolumeApi volumeApi = new VolumeApi(config);
SandboxApi sandboxApi = new SandboxApi(config);

// Agents 服务端的存储选项，以原始请求头传入（均可省略）
Map<String, String> headers = new HashMap<>();
headers.put("x-e2b-kruise-volume-storage-class", "nas");
headers.put("x-e2b-kruise-volume-access-mode", "ReadWriteMany");
headers.put("x-e2b-kruise-volume-size", "10Gi");
headers.put("x-e2b-kruise-volume-wait-success-seconds", "30");
// 名称带本次运行唯一的 UUID：服务端会直接返回已有的同名卷，
// 否则结尾的 destroy 会把它删掉
Volume volume = volumeApi.create("my-volume-" + UUID.randomUUID(), headers);

try {
    for (VolumeInfo item : volumeApi.list()) {
        System.out.println(item.getVolumeID() + " " + item.getName());
    }
    Volume reconnected = volumeApi.connect(volume.getVolumeID());

    // 挂载到 sandbox
    NewSandbox body = new NewSandbox().templateID("my-template");
    body.addVolumeMountsItem(new SandboxVolumeMount().name(volume.getName()).path("/mnt/my-data"));
    Sandbox sandbox = sandboxApi.create(body);
    try {
        // 通过 sandbox 读写卷
        sandbox.commands.run("ls -la /mnt/my-data");
    } finally {
        // 先终止 sandbox 并关闭本地句柄，再销毁卷
        sandboxApi.kill(sandbox.getSandboxID());
        sandbox.close();
    }
} finally {
    volumeApi.destroy(volume.getVolumeID());
}
```

挂载需要支持 CSI 的模板；官方默认模板名（`code-interpreter`）在给定的 Agents 集群上可能不存在，请从 `GET /templates` 中选择。

完整示例，对应 Go 的 `examples/volume-example` 和 `examples/volume-subpath-example`：
[SandboxVolumeExample.java](../examples/SandboxVolumeExample.java)（列出 → 错误映射 → 创建 → 把两个卷挂进同一个 sandbox 并验证隔离 → 按 ID 重连 → 销毁）和
[SandboxVolumeSubPathExample.java](../examples/SandboxVolumeSubPathExample.java)（同一个卷通过不同 subPath 挂载三次）。未设置 `E2B_TEMPLATE` 时，两者优先选择 ID 含 `-csi-` 的模板，否则取第一个：这只是命名约定，并不验证 CSI 能力，请把 `E2B_TEMPLATE` 设为已确认支持 CSI 的模板。存储请求头从
`E2B_VOLUME_STORAGE_CLASS`、`E2B_VOLUME_ACCESS_MODE`、`E2B_VOLUME_SIZE`、`E2B_VOLUME_WAIT_SUCCESS_SECONDS` 读取；设置
`E2B_VOLUME_KEEP` 可保留创建的资源，设置 `E2B_VOLUME_CHECK_AUTH`（仅卷示例）可在开启了 API key 认证的集群上额外验证 401 映射。

### 存储请求头

| 请求头                                           | 取值                                                                                      |
|--------------------------------------------------|-------------------------------------------------------------------------------------------|
| `x-e2b-kruise-volume-storage-class`              | 使用的 StorageClass；留空则解析 Agents 标记的默认类（不是 Kubernetes 默认类）                    |
| `x-e2b-kruise-volume-access-mode`                | `ReadWriteOnce`、`ReadOnlyMany`、`ReadWriteMany`、`ReadWriteOncePod`                        |
| `x-e2b-kruise-volume-size`                       | PVC 容量，Kubernetes quantity 格式，如 `"10Gi"`                                           |
| `x-e2b-kruise-volume-wait-success-seconds`       | 等待 PVC 绑定的秒数；0、负数或空值使用服务端默认的 60 秒。正的 `requestTimeoutMs` 会加上服务端实际采用的等待时间（默认 60 秒），`create` 不会在服务端返回前放弃；该值是整次调用预算的一部分，不是上限。`requestTimeoutMs(0)` 时 `create` 不设客户端超时 |

省略容量或访问模式时，服务端只从 StorageClass 的注解 `e2b.agents.kruise.io/default-volume-size` 和
`e2b.agents.kruise.io/default-volume-access-mode` 补充；访问模式是必需的，没有注解又未传时会以 400 失败。卷功能需要 Agents 服务端以
`--e2b-enable-volume-api` 启动，并且只支持 `Immediate` 绑定模式的 StorageClass（`WaitForFirstConsumer` 会被拒绝）。

### 请求头

`create` 的按次请求头会覆盖同名（不区分大小写）的已配置请求头，且只随该次调用发送。提供了自定义 `httpClient` 时按原样使用，其自身的超时和重定向策略对卷请求生效。SDK 自建的客户端不跟随重定向，因为 OkHttp 会把 `X-API-Key` 带到重定向目标。`requestTimeoutMs` 超过约 24.8 天（`create` 还要加上 PVC 等待）时超出 OkHttp 接受的超时上限，按该上限封顶，预算仍然有限。

### 异常

所有卷相关异常都继承 `ApiException`，错误映射与官方 Python SDK（`e2b` 2.68.0）一致：

| 异常                              | 触发条件                                                          |
|-----------------------------------|-------------------------------------------------------------------|
| `VolumeException`                 | 其他非 2xx 响应；消息为 `"<status>: <message|响应体>"`，`getStatusCode()` 返回状态码 |
| `VolumeNotFoundException`         | `connect` 和 `getInfo` 收到 404，消息为 `"Volume <id> not found"`；`destroy` 遇到 404 时返回 `false` |
| `VolumeAuthenticationException`   | 401                                                               |
| `VolumeRateLimitException`        | 429                                                               |
| `VolumeServiceBusyException`      | 503                                                               |

`VolumeException` 的消息在响应体是带 `message` 成员的 JSON 时取该成员（null 以外的任意值），否则取原始响应体，因此空响应体得到 `"<status>: "`（`e2b` 2.68.0 在这一分支把响应体按字节处理，会输出 `b'not json'` 这样的 Python 字节字面量，本 SDK 有意不复刻）。401、429 和 503 的消息为 `"401: Unauthorized, please check your credentials."`、`"429: Rate limit exceeded, please try again later."` 和 `"503: Service temporarily unavailable, please retry."`，仅当 message 为真值时追加 `" - <message>"`。
