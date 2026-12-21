# Runtime Go SDK（运行时客户端）

## 依赖导入

在你的 `go.mod` 中引入 `agents-api` 依赖：[版本查看](https://github.com/openkruise/agents-api/releases)

```
require github.com/openkruise/agents-api <tag>
```

| 包           | 导入路径                                       | 定位                                                            |
|-------------|--------------------------------------------|---------------------------------------------------------------|
| **runtime** | `github.com/openkruise/agents-api/runtime` | **运行时客户端（Runtime Client）**：直接操作运行中的沙箱容器内的 envd 服务，进行命令执行和文件操作 |

---

## 包结构

```
runtime/
├── client.go                     #   Client 结构体：New / NewWithConfig
├── k8s.go                        #   NewFromK8s：从 K8s 自动解析 sandboxID 和 runtimeToken
├── config.go                     #   Config 与 Options：Domain / Scheme / RuntimeToken / ...
├── commands.go                   #   Commands：Run / Start / List / Kill / SendSignal / SendStdin / CloseStdin / StreamInput / ConnectToProcess
├── command_handle.go             #   CommandHandle：Wait / IsCompleted / Disconnect / Kill
├── input_handle.go               #   CommandInputHandle：StreamInput 打开的有序输入流（Send / Close）
├── pty.go                        #   Pty：Create / Connect / SendInput / StreamInput / Resize / Kill
├── filesystem.go                 #   Filesystem：List / Exists / GetInfo / MakeDir / Rename / Remove / Read / Write
├── watch.go                      #   Filesystem.WatchDir：目录变更事件（WatchHandle / WatchOpts）
├── codeinterpreter.go            #   CodeInterpreter：RunCode / RunCodeStreaming / CreateContext / RemoveContext / ListContexts
├── codeinterpreter_types.go      #   代码解释器类型：Execution / Result / Logs / Context / 事件
└── envd/                         #   protobuf 生成代码
    ├── process/                  #   envd Process gRPC
    │   ├── process.pb.go
    │   └── processconnect/
    └── filesystem/               #   envd Filesystem gRPC
        ├── filesystem.pb.go
        └── filesystemconnect/
```

---

## 快速开始

在集群内或有 kubeconfig 权限时，使用 `NewFromK8s` 自动从 Sandbox CR 解析 `sandboxID` 和 `runtimeToken`：

```go
package main

import (
	"context"
	"fmt"

	"github.com/openkruise/agents-api/runtime"
)

func main() {
	ctx := context.Background()

	// domain 是 sandbox gateway 的地址。
	// 集群内访问：使用 K8s Service DNS，如 "sandbox-gateway.sandbox-system.svc:7788"
	// 本地开发：使用 port-forward 地址，如 "127.0.0.1:7788"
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

**关键说明：**

- `NewFromK8s` 查询 Sandbox CR 并从 annotation `agents.kruise.io/runtime-access-token` 提取 `runtimeToken`
- `sandboxID` 格式为 `namespace--name`（双横线连接）
- kubeconfig 解析顺序：`KUBECONFIG` 环境变量 → `~/.kube/config` → in-cluster config

完整的演示可参考：[运行时客户端示例](https://github.com/openkruise/agents-api/blob/master/runtime/examples/runtime-example/main.go)

---

## 连接配置

运行时客户端**不涉及 Protocol**，只需 `Scheme` + `Domain` 即可确定 envd 地址（`<scheme>://<domain>`）。

### Option 列表

| 选项                                    | 说明                               |
|---------------------------------------|----------------------------------|
| `WithDomain(domain string)`           | envd 域名，默认 `your.domain.com`     |
| `WithScheme(scheme string)`           | URL scheme，默认 `http`             |
| `WithRuntimeToken(token string)`      | 运行时 Token，写入请求头 `X-Access-Token` |
| `WithRuntimePort(port int)`           | 运行时端口，默认 `49983`                 |
| `WithCodeInterpreterPort(port int)`   | 代码解释器端口，默认 `49999`              |
| `WithAPIKey(apiKey string)`           | 可选 API Key                       |
| `WithAuthHeader(header string)`       | 覆盖默认的 Authorization 头            |
| `WithSandboxBaseURL(url string)`      | 完全覆盖 URL 拼装                      |
| `WithCodeInterpreterBaseURL(url string)` | 覆盖代码解释器 base URL（E2B NATIVE/PRIVATE 协议将端口内嵌在 URL 中） |
| `WithHeader(key, value string)`       | 添加单个自定义 header                   |
| `WithHeaders(headers map)`            | 合并多个自定义 headers                  |
| `WithRequestTimeout(d time.Duration)` | 单次请求（list/kill/sendInput）的超时；同时限制 Start/ConnectToProcess 等待命令启动的时长。默认 60s。0 禁用单次请求超时，等待命令启动则仍回退 60s 默认值 |
| `WithConfig(cfg *Config)`             | 传入预构建的 Config 替换默认配置             |

---

## 命令执行（Commands）

通过 `c.Commands` 操作容器内进程。底层走 envd 的 `Process` gRPC 服务。

### 方法

| 方法                                                          | 说明                                           |
|-------------------------------------------------------------|----------------------------------------------|
| `Run(ctx, cmd, opts...) (*CommandResult, error)`            | **前台执行**：启动命令并等待完成，返回 stdout/stderr/exitCode |
| `Start(ctx, cmd, opts...) (*CommandHandle, error)`          | **后台启动**：返回 handle；输出回调无需调用 `Wait` 即会执行       |
| `List(ctx) ([]ProcessInfo, error)`                          | 列出所有运行中的进程                                   |
| `Kill(ctx, pid uint32) (bool, error)`                       | 向指定 PID 发送 SIGKILL；进程已不存在返回 `false, nil`     |
| `SendSignal(ctx, pid uint32, signal process.Signal) (bool, error)` | 向指定 PID 发送信号（`process.Signal_SIGNAL_SIGTERM` 等）；进程已不存在返回 `false, nil` |
| `SendStdin(ctx, pid uint32, data string) error`             | 向指定进程的 stdin 写入数据（每次调用一个请求）                  |
| `CloseStdin(ctx, pid uint32) error`                          | 关闭进程的 stdin，即发送 EOF。需要 envd 支持（见下文“与 E2B 官方的差异”） |
| `StreamInput(ctx, pid uint32, opts ...StreamInputOpts) *CommandInputHandle` | 打开一条发往进程 stdin 的有序输入流并开始发送 |
| `ConnectToProcess(ctx, pid uint32, opts ...ConnectOpts) (*CommandHandle, error)` | 重新连接到一个已运行的进程，订阅其后续输出（支持 per-call 选项）  |

### `RunOpts` 字段

```go
type RunOpts struct {
Envs       map[string]string // 进程环境变量
Cwd        string            // 工作目录
User       string            // 以该用户执行（镜像内须已存在，不含 ':'）；仅作用于 Run/Start；留空 = 默认（root）
Shell      string            // Shell 程序（默认 /bin/bash，经 `-l -c <cmd>` 执行；镜像内无 bash 时可设 /bin/sh 等）
Stdin      bool // 是否允许写入 stdin（SendStdin、StreamInput、CloseStdin）
Tag        string // 命令的标签；List 会回报它（ProcessInfo.Tag）。留空则不带标签
RequestTimeout time.Duration // 等待命令启动的时间上限；命令启动后即解除，不限制后续运行与输出。零值 = 客户端默认（60 秒）；Go 无禁用值——要放宽等待请设大该值（Java：requestTimeoutMs(0) = 禁用）
Timeout    time.Duration // 整条命令流的时间上限（发起 start 到结束事件）。零值 = 不限制（E2B 官方 SDK 默认 60 秒，需要请显式设置）。超时只断流报错，进程仍在沙箱中运行
OnStdout   func (string) // stdout 回调，每到达一块就调用一次（Run 与 Start 均如此，无需先调用 Wait）
OnStderr   func (string) // stderr 回调，每到达一块就调用一次（Run 与 Start 均如此，无需先调用 Wait）
}
```

> 命令统一通过 `<shell> -l -c <cmd>` 执行（默认 shell 为 `/bin/bash`），保留登录环境。

### `ConnectOpts` 字段

`ConnectToProcess` 与 `Start` 一样支持两层 per-call 超时，由 `ConnectOpts` 配置：

```go
type ConnectOpts struct {
RequestTimeout time.Duration // 等待 connect start event 的时间上限；事件到达即解除。零值 = 客户端默认（60 秒）；Go 无禁用值（Java：requestTimeoutMs(0) = 禁用）
Timeout        time.Duration // 整条 connect 流的时间上限（发起 connect 到结束事件）。零值 = 不限制。超时只断流报错，进程仍在沙箱中运行
OnStdout       func (string) // stdout 回调，每到达一块就调用一次（connect 之前产生的输出不会重放）
OnStderr       func (string) // stderr 回调，每到达一块就调用一次
}

// 以可选尾参传入：c.Commands.ConnectToProcess(ctx, pid, runtime.ConnectOpts{Timeout: 30 * time.Second})
```

### `CommandHandle`

由 `Start` / `ConnectToProcess` 返回，用于交互或等待：

| 方法                                                 | 说明                                    |
|----------------------------------------------------|---------------------------------------|
| `Pid() uint32`                                     | 返回进程 PID                              |
| `Wait() (*CommandResult, error)`                    | 阻塞直到输出流结束；非 0 退出码会附带 `*CommandExitError`。可多次调用 |
| `IsCompleted() bool`                                | 是否已收到结束事件；不会阻塞                     |
| `Disconnect()`                                     | 断开订阅但**不杀进程**                         |
| `Kill() bool`                                      | 杀掉进程（SIGKILL）                            |

句柄在创建时即启动后台 goroutine 读取输出流，与官方 E2B SDK 一致：`RunOpts` / `ConnectOpts` 的回调在输出到达时被调用，
`Wait` 只负责等待结束并返回累积的结果。若输出流在结束事件之前被切断，`Wait` 失败且不返回结果：
调用 `Disconnect` 之后
（`command stream disconnected; the process may still be running in the sandbox`）、`Timeout` 超时
（`timed out ... (RunOpts.Timeout; ...)`）或输出流出错。这些情况下 `IsCompleted` 均保持 `false`。

### `CommandResult` / `CommandExitError`

```go
type CommandResult struct {
Stdout   string
Stderr   string
ExitCode int32
Error    string
}

// 退出码非 0 时返回此错误（同时返回 *CommandResult）
type CommandExitError struct {
Stdout, Stderr string
ExitCode       int32
ErrorMessage   string
}
```

### 后台命令（Background Commands）

`Commands.Start` 本身就等价于官方 E2B SDK 的 `commands.run(cmd, background=True)`：
启动命令并立即返回句柄（携带 pid）、不等待结束。`Commands.Run` 才是"启动并等待"
的阻塞便捷版 —— 等/不等待在方法层分流，与 Java 侧 `run` / `runBackground` 同构。
`Disconnect` 与 `ConnectToProcess` 并非启动后台命令所需：它们对应官方的
`CommandHandle.disconnect()` / `commands.connect(pid)`，服务于后续生命周期
（断开不杀进程、按 pid 重连）。本 SDK 没有 `RunOpts.Background` 布尔字段。

```go
// 后台启动：Start 在 envd 确认 start 事件（携带 pid）后立即返回，
// 命令随后在沙箱内继续运行。
// Timeout: 0 禁用命令超时（对应官方 timeout=0；本实现未设置与 0 均为无限制，
// 官方默认 60s）。
h, _ := c.Commands.Start(ctx, "sleep 60; echo done > /tmp/result.txt", runtime.RunOpts{Timeout: 0})
fmt.Println("pid =", h.Pid())

// 断开订阅但不杀进程；此时客户端进程可以直接退出。
h.Disconnect()

// 之后在新的客户端进程上：按 pid 重新附着（pid 需自行持久化到进程外）并等待结束。
h2, _ := c.Commands.ConnectToProcess(ctx, pid)
res, _ := h2.Wait()
```

生命周期要点：

- `Disconnect`、超时或连接中断只切断输出流 —— 进程继续在沙箱内运行；终止进程始终是显式操作（`CommandHandle.Kill` / `Commands.Kill`）。
- `Wait` 在输出流结束时返回，且只负责等待：输出回调由句柄的后台读取 goroutine 调用，不需要调用 `Wait`。输出流被 `Disconnect`、超时或流错误切断时，阻塞中的 `Wait` 会失败；只有在命令结束前停止读取时才需要 `Disconnect`。
- 非零退出码使 `Wait` 在返回结果的同时返回 `*CommandExitError`。
- 流式 stdout/stderr 只投递给启动命令的那条连接，重连拿不到历史输出。需要历史输出请把命令输出重定向到文件，重连后用 `Files.Read` 读回。
- 要在新客户端进程重连，sandboxID 与 pid 必须持久化到进程外（文件/DB）；没有它们就无法再次附着该命令。

命令超时 vs 沙箱存活时间 —— 两个不同的时钟：

| 时钟 | 约束范围 | 到期后果 |
|---|---|---|
| `RunOpts.Timeout`（0 = 无限制） | 命令的输出流 | 流报错失败；进程继续在沙箱内运行 |
| 沙箱存活时间（控制面，创建沙箱时设定） | 整个沙箱 | 沙箱被销毁，后台进程随之终止 |

完整可运行的两阶段示例（后台启动 → 断开 → 新进程重连 → 等待 → 读取结果文件 → kill）见 [examples/background-command](../examples/background-command)；reconnect 阶段加 `-kill` 可用 `CommandHandle.Kill` 提前终止重连的进程（被杀进程 envd 上报的 -1 退出码以 `*CommandExitError` 呈现），而非等待其自然结束。

### 示例

```go
// 前台执行 + 流式输出
res, err := c.Commands.Run(ctx, "ls -la /tmp", runtime.RunOpts{
Cwd:      "/tmp",
Envs:     map[string]string{"LANG": "C"},
OnStdout: func (line string) { fmt.Print(line) },
})

// 后台启动 + 主动 Kill
h, _ := c.Commands.Start(ctx, "sleep 60")
fmt.Println("pid =", h.Pid())
h.Kill()
```

### 输入流、信号与关闭 stdin

`SendStdin` 每次调用发送一段输入。对交互式命令，用 `StreamInput` 打开一条有序输入流，再通过返回的
`*CommandInputHandle` 写入，与官方的 `sandbox.commands.streamInput(pid)` 一致：

```go
h, _ := c.Commands.Start(ctx, "cat", runtime.RunOpts{Stdin: true})

in := c.Commands.StreamInput(ctx, h.Pid()) // 可选：StreamInputOpts{Timeout: ...}
in.Send([]byte("hello ")) // 只把输入入队，按调用顺序发送
in.Send([]byte("world\n"))
err := in.Close()         // 结束输入流，并等待运行时确认

// 向运行中的进程发送信号（进程不存在时与 Kill 相同：返回 false, nil）
sent, _ := c.Commands.SendSignal(ctx, h.Pid(), process.Signal_SIGNAL_SIGTERM)

// 向以 Stdin: true 启动的进程发送 EOF。需要 envd 支持（见下文“与 E2B 官方的差异”）。
// 官方把这个调用放在命令句柄上；本 SDK 把它与同样按 PID 定位进程的 SendStdin 放在一起。
err = c.Commands.CloseStdin(ctx, h.Pid())
```

- 输入流失败后，`Send` 返回该失败；句柄已关闭或其输入流已结束时，`Send` 返回错误。输入会被拷贝，
  `Send` 返回后可以立即复用该切片。
- `Close` 可以多次调用，返回相同的结果。**结束输入流不会向进程发送 EOF**：`cat` 会一直运行，直到
  `CloseStdin` 关闭它的 stdin 或它被 kill。传给 `StreamInput` 的 context 同样约束输入流：取消它会使输入流失败。
- `StreamInputOpts.Timeout` 约束整条输入流。零值采用官方默认的 60 秒，负值表示不限制。输入流空闲时，
  客户端会发送保活消息。
- `ProcessInfo.Tag` 带回启动时设置的 `RunOpts.Tag`，便于在 `List` 的结果中区分命令。
- 进程要读取输入，必须以 `RunOpts.Stdin = true` 启动。

---

## PTY（伪终端）

`c.Pty` 在伪终端中运行一个交互式 shell，与官方的 `sandbox.pty.create` / `sandbox.pty.connect` 对应。PTY 有
自己的输入方法和自己的输出回调：输出是单一路径的字节流，投递给 `OnData` —— 它不是命令输出，既不进
stdout 回调，也不进 `Wait` 的结果。

### 方法

| 方法                                                                 | 说明                                                     |
|------------------------------------------------------------------------|----------------------------------------------------------|
| `Create(ctx, opts PtyCreateOpts) (*CommandHandle, error)`               | 在新的 PTY 中启动交互式登录 shell（`/bin/bash -i -l`）                |
| `Connect(ctx, pid uint32, opts ...PtyConnectOpts) (*CommandHandle, error)` | 按 PID 连接到运行中的 PTY（PID 见 `Commands.List`）                |
| `SendInput(ctx, pid uint32, data []byte) error`                         | 向 PTY 发送输入（每次调用一个请求）                                      |
| `StreamInput(ctx, pid uint32, opts ...StreamInputOpts) *CommandInputHandle` | 打开一条发往 PTY 的有序输入流（句柄类型与 stdin 相同）                      |
| `Resize(ctx, pid uint32, cols, rows uint16) error`                      | 调整终端大小                                                   |
| `Kill(ctx, pid uint32) (bool, error)`                                   | 用 SIGKILL 结束 PTY；进程已不存在返回 `false, nil`                      |

```go
type PtyCreateOpts struct {
Cols, Rows uint16     // 终端大小（必填）
OnData      func([]byte) // 输出到达时接收 PTY 的输出；不设置则输出被丢弃
Timeout     time.Duration // 输出流的时限。零值 = 默认 60 秒（与官方一致）；负值 = 不限制
RequestTimeout time.Duration // 等待 PTY 启动的时限；零值 = 客户端默认（60 秒）
User        string      // 以该用户运行 shell（规则同 RunOpts.User）
Envs        map[string]string // 环境变量；TERM、LANG、LC_ALL 默认为 xterm-256color 与 C.UTF-8
Cwd         string      // 工作目录；留空 = 该用户的 home 目录
}

type PtyConnectOpts struct {
OnData      func([]byte) // 输出到达时接收 PTY 的输出
Timeout     time.Duration // 语义同 PtyCreateOpts.Timeout
RequestTimeout time.Duration // 语义同 PtyCreateOpts.RequestTimeout
}
```

返回的 `CommandHandle` 是这个 shell 进程的句柄：`Pid`、`Wait`（等到 shell 退出）、`IsCompleted`、
`Disconnect`（停止接收输出，shell 继续运行）和 `Kill`。

### 示例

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

// 用一条有序输入流发送输入，而不是每段输入发一个请求
in := c.Pty.StreamInput(ctx, pid)
in.Send([]byte("echo more\n"))
in.Close()

h.Disconnect() // shell 继续运行
h2, _ := c.Pty.Connect(ctx, pid, runtime.PtyConnectOpts{OnData: func(data []byte) { out.Write(data) }})
h2.Kill()
```

---

## 与 E2B 官方的差异

数据面 API 以官方 E2B JS SDK 为准，本版本对照的官方 Python SDK 是 2.68.0。以下是两者不一致之处，以及同一调用在 Kruise Agents 与 E2B 官方云上表现不同之处：

- **`CloseStdin` 需要 envd 支持。** 在 Kruise Agents 上，能否调用取决于目标沙箱中运行的 envd 是否实现
  `CloseStdin` RPC。若未实现，调用会失败，不会向进程发送 EOF。无论是否支持该 RPC，使用
  `CommandInputHandle.Close` 结束输入流都不会发送 EOF。官方 E2B Python SDK 2.68.0 还会在管理面上报的 envd 版本
  低于 0.5.2 时直接报错。本 SDK 不做版本检查：Kruise Agents 上报的版本是固定值（sandbox 为 `0.2.10`，模板为
  `0.1.1`），不随沙箱里实际运行的 envd 变化。
- **新增流的时限默认 60 秒。** `PtyCreateOpts.Timeout`、`PtyConnectOpts.Timeout`、`StreamInputOpts.Timeout`
  和 `WatchOpts.Timeout` 采用官方默认值：零值即 60 秒，负值表示不限制（官方 SDK 用 0 表示“不限制”；Go 里
  零值 `time.Duration` 无法与未设置区分）。`RunOpts.Timeout` 与 `ConnectOpts.Timeout` 保持原有规则：零值表示不限制。
- **`Keepalive-Ping-Interval` 只在新增的流上发送**：PTY 的创建与连接、输入流和目录监听。现有的 `run`、
  `start`、`connect` 请求暂不发送该请求头。
- **`WatchDir` 不支持 `include_entry` 和 `allow_network_mounts`**，官方 SDK 的这两个参数未提供。
- **与官方 Python SDK 2.68.0 的差异：** Python 同步版的 `send_input` 在一次调用里传入一组数据块，没有输入流对象；
  同步版的 `watch_dir` 不接收回调，而是返回句柄，再用 `get_new_events` 拉取事件。这两处本 SDK 都以 JS SDK
  为准。它的 `rename` 和 `get_info` 在服务端没有返回文件信息时返回空的文件信息、不报错；本 SDK 的 `Rename`
  和 `GetInfo` 与之一致。

---

## 文件系统（Filesystem）

通过 `c.Files` 操作容器内文件。元数据操作走 envd Filesystem gRPC，文件内容读写走 HTTP `/files` 端点。

### 方法

| 方法                                                                  | 说明                             |
|---------------------------------------------------------------------|--------------------------------|
| `List(ctx, path, depth...) ([]EntryInfo, error)`                    | 列出目录条目；`depth` 默认 1            |
| `Exists(ctx, path) (bool, error)`                                   | 路径是否存在（基于 `Stat`，404 返回 false） |
| `GetInfo(ctx, path) (*EntryInfo, error)`                            | 获取文件 / 目录信息                    |
| `MakeDir(ctx, path) (bool, error)`                                  | 递归创建目录；已存在返回 `false, nil`      |
| `Rename(ctx, oldPath, newPath) (*EntryInfo, error)`                 | 重命名 / 移动                       |
| `Remove(ctx, path) error`                                           | 删除文件或目录                        |
| `Read(ctx, path, user...) ([]byte, error)`                          | 读取文件内容（二进制）；`user` 可选，缺省 → envd 默认用户 |
| `ReadText(ctx, path, user...) (string, error)`                      | 读取文件内容（文本）                     |
| `ReadStream(ctx, path, user...) (io.ReadCloser, error)`             | 流式读取文件；调用方需关闭            |
| `Write(ctx, path, data []byte, user...) (*WriteInfo, error)`        | 写入文件内容（二进制）；自动创建父目录            |
| `WriteText(ctx, path, content string, user...) (*WriteInfo, error)` | 写入文件内容（文本）                     |
| `WatchDir(ctx, path, onEvent, opts ...WatchOpts) (*WatchHandle, error)` | 监听目录变更，每发生一次变更调用一次 `onEvent` |

与官方 E2B Python SDK 2.68.0 一致：服务端没有返回文件或目录的信息时，`Rename` 和 `GetInfo` 返回空的 `EntryInfo`，
不报错，此时 `EntryInfo.Type` 为空字符串。

### 目录监听

`WatchDir` 在后台 goroutine 中把目录的变更报告给回调，直到监听结束：

```go
exited := make(chan error, 1)
watch, err := c.Files.WatchDir(ctx, "/tmp/work", func(e runtime.FilesystemEvent) {
fmt.Printf("%s %s\n", e.Type, e.Name) // 例如 "create sub/b.txt"
}, runtime.WatchOpts{
Recursive: true,
Timeout:   30 * time.Second, // 零值 = 默认 60 秒，负值 = 不限制
OnExit:    func(err error) { exited <- err },
})
if err != nil { /* 监听未能启动 */ }
// ...
watch.Stop() // OnExit 被调用一次，err 为 nil
err = <-exited // 结束监听的原因：超时、流错误；Stop 之后为 nil
```

```go
type FilesystemEvent struct {
Name string             // 发生变更的条目的路径，相对于被监听的目录
Type FilesystemEventType // FilesystemEventChmod、FilesystemEventCreate、FilesystemEventRemove、FilesystemEventRename 或 FilesystemEventWrite
}

type WatchOpts struct {
Recursive      bool          // 是否同时监听子目录
Timeout        time.Duration // 整个监听的时限；零值 = 默认 60 秒，负值 = 不限制
RequestTimeout time.Duration // 等待监听启动的时限；零值或负值 = 客户端默认（60 秒）。没有可以禁用该等待的取值，需要放宽时请设更大的值
OnExit         func(error)   // 监听结束时恰好调用一次，参数为结束监听的原因，正常结束为 nil
}
```

- 运行时确认监听后 `WatchDir` 才返回，事件在此之后投递。本 SDK 不认识的事件类型会被跳过。
- 调用 `WatchHandle.Stop`（`OnExit(nil)`）、`WatchOpts.Timeout` 到期、传给 `WatchDir` 的 context 被取消
  或流出错时，监听结束。取消 context 时，`OnExit` 收到该取消的错误。
- `Stop` 可以多次调用。

### 示例

```go
// 目录操作
c.Files.MakeDir(ctx, "/tmp/work")

entries, _ := c.Files.List(ctx, "/tmp")
for _, e := range entries {
fmt.Printf("%s %s (%d bytes)\n", e.Type, e.Name, e.Size)
}

c.Files.Rename(ctx, "/tmp/work", "/tmp/done")
c.Files.Remove(ctx, "/tmp/done")

// 文件内容读写
c.Files.WriteText(ctx, "/tmp/hello.txt", "Hello, World!")
content, _ := c.Files.ReadText(ctx, "/tmp/hello.txt")
fmt.Println(content) // Hello, World!

// 二进制读写
c.Files.Write(ctx, "/tmp/data.bin", []byte{0x00, 0x01, 0x02})
data, _ := c.Files.Read(ctx, "/tmp/data.bin")

// 流式读取大文件（需关闭）
rc, _ := c.Files.ReadStream(ctx, "/tmp/large.log")
defer rc.Close()
io.Copy(os.Stdout, rc)
```

---

## 代码解释器（Code Interpreter）

通过 `c.CodeInterpreter` 在沙箱内执行代码。代码解释器服务运行在独立端口（默认 `49999`），通过
`e2b-sandbox-port` 请求头路由；`/execute` 端点以 NDJSON 流返回结果 —— 每行一个 JSON 事件
（`stdout`、`stderr`、`result`、`error`、`number_of_executions`、`end_of_execution`）。

支持的语言：`python`（默认）、`javascript`、`typescript`、`r`、`java`、`bash`。

### 方法

| 方法                                                              | 说明                                          |
|-----------------------------------------------------------------|---------------------------------------------|
| `RunCode(ctx, code, opts...) (*Execution, error)`               | **阻塞执行**：收集所有事件到结构化的 Execution         |
| `RunCodeStreaming(ctx, code, opts...) error`                    | **流式执行**：通过回调处理事件，低内存占用            |
| `CreateContext(ctx, cwd, language) (*Context, error)`           | 创建隔离的执行上下文（跨执行保持状态）                 |
| `ListContexts(ctx) ([]*Context, error)`                         | 列出所有执行上下文                                 |
| `RemoveContext(ctx, contextID) error`                           | 按 ID 删除执行上下文                              |

### `RunCodeOpts` 字段

```go
type RunCodeOpts struct {
Language  string            // python / javascript / typescript / r / java / bash
Cwd       string            // 工作目录
Envs      map[string]string // 环境变量
Timeout   time.Duration     // 服务端执行超时（秒）
ContextID string            // 在已有上下文中执行（设置后 Language 被忽略）
OnStdout  func (StdoutEvent)     // 实时 stdout 回调
OnStderr  func (StderrEvent)     // 实时 stderr 回调
OnResult  func (*Result)         // 实时结果回调
OnError   func (*ExecutionError) // 代码抛出错误时的回调
OnEvent   func (ExecutionEvent)  // 所有事件的回调（含开始/结束）
}
```

> 代码本身抛出的错误通过 `Execution.Error` 报告，**不**作为 Go error 返回。Go error 仅用于传输层失败
> （HTTP 状态码、网络错误、ctx 取消）。

### `Execution` / `Result`

```go
type Execution struct {
Results        []*Result      // 所有可展示结果（类似 Jupyter 输出）
Logs           Logs           // 按到达顺序收集的 Stdout / Stderr
Error          *ExecutionError // 代码抛出的错误（成功时为 nil）
ExecutionCount int            // 上下文中的执行次数
}

type Result struct {
Text, HTML, Markdown, SVG, PNG, JPEG, PDF, LaTeX, Javascript string
JSON, Data, Extra map[string]interface{}
MainResult bool // 是否为主结果（最终结果）
}

// Formats() 返回 Result 中存在的格式名称列表，
// 如 ["text", "png"]（与 Java getFormats() / Python formats() 一致）
res.Formats() []string
```

### 示例

```go
// 阻塞执行：聚合结果
exec, err := c.CodeInterpreter.RunCode(ctx, "import math\nmath.sqrt(16)")
if err != nil { /* 传输层错误 */ }
fmt.Println(exec.Text())   // "4.0"
fmt.Println(exec.Logs.Stdout)

// 选项 + 实时回调（同时仍会聚合）
exec, err = c.CodeInterpreter.RunCode(ctx, "console.log('hi')", runtime.RunCodeOpts{
Language: runtime.LanguageJavaScript,
Envs:     map[string]string{"KEY": "value"},
Timeout:  30 * time.Second,
OnStdout: func(e runtime.StdoutEvent) { fmt.Print(e.Text) },
OnResult: func(res *runtime.Result) { fmt.Println(res.Text) },
})

// 纯流式：不聚合，恒定内存
err = c.CodeInterpreter.RunCodeStreaming(ctx, "for i in range(3):\n    print(i)", runtime.RunCodeOpts{
OnStdout: func(e runtime.StdoutEvent) { fmt.Print(e.Text) },
})

// 上下文跨执行保持状态（变量、导入）
ctxObj, _ := c.CodeInterpreter.CreateContext(ctx, "/home/user/proj", runtime.LanguagePython)
c.CodeInterpreter.RunCode(ctx, "counter = 40", runtime.RunCodeOpts{ContextID: ctxObj.ID})
exec, _ = c.CodeInterpreter.RunCode(ctx, "counter + 2", runtime.RunCodeOpts{ContextID: ctxObj.ID})
fmt.Println(exec.Text()) // "42"
c.CodeInterpreter.RemoveContext(ctx, ctxObj.ID)
```

