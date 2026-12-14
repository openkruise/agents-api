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
├── traffic_token.go              #   TrafficTokenProvider 与 transport 包装：注入 traffic JWT 请求头
├── commands.go                   #   Commands：Run / Start / Kill / SendStdin / List / ConnectToProcess
├── command_handle.go             #   CommandHandle：Wait / Disconnect / Kill
├── filesystem.go                 #   Filesystem：List / Exists / GetInfo / MakeDir / Rename / Remove / Read / Write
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
| `WithTrafficTokenProvider(p TrafficTokenProvider)` | 附加短时效 traffic JWT（见下文） |
| `WithConfig(cfg *Config)`             | 传入预构建的 Config 替换默认配置             |

### Traffic Token（JWT 鉴权）

以元数据 `"security.agents.kruise.io/enable-jwt-auth": "true"` 创建的 sandbox，其每个数据面请求都必须在
`e2b-traffic-access-token` 请求头中携带短时效的 Traffic JWT。`WithTrafficTokenProvider` 安装一个在每个
请求发送前一刻调用的 provider，token 的获取与刷新可以完全透明：

```go
c, err := runtime.NewWithConfig(sandboxID, &runtime.Config{
    Domain: "sandbox-gateway.sandbox-system.svc:7788",
    TrafficTokenProvider: func(ctx context.Context) (string, error) {
        return fetchOrRefreshTrafficToken(ctx, sandboxID) // 你的 token 来源
    },
})
```

返回 `("", nil)` 时不发送 traffic 请求头（legacy 行为）；返回 error 时请求在离开进程前即失败
（fail-closed）。provider 必须在构造客户端时设置 —— 它以 Transport 包装的形式在 `New` /
`NewWithConfig` 中安装，不能事后补加。

> `e2b` 包会为 JWT 保护的 sandbox 自动接线此选项（透明刷新、并发合并、退避）。完整机制见
> [E2B SDK Traffic JWT 自动刷新](https://github.com/openkruise/agents-api/blob/master/e2b/README_zh-CH.md#traffic-jwt-自动刷新)章节。

---

## 命令执行（Commands）

通过 `c.Commands` 操作容器内进程。底层走 envd 的 `Process` gRPC 服务。

### 方法

| 方法                                                          | 说明                                           |
|-------------------------------------------------------------|----------------------------------------------|
| `Run(ctx, cmd, opts...) (*CommandResult, error)`            | **前台执行**：启动命令并等待完成，返回 stdout/stderr/exitCode |
| `Start(ctx, cmd, opts...) (*CommandHandle, error)`          | **后台启动**：返回 handle，调用方决定何时 `Wait`            |
| `List(ctx) ([]ProcessInfo, error)`                          | 列出所有运行中的进程                                   |
| `Kill(ctx, pid uint32) (bool, error)`                       | 向指定 PID 发送 SIGKILL；进程已不存在返回 `false, nil`     |
| `SendStdin(ctx, pid uint32, data string) error`             | 向指定进程的 stdin 写入数据                            |
| `ConnectToProcess(ctx, pid uint32, opts ...ConnectOpts) (*CommandHandle, error)` | 重新连接到一个已运行的进程，订阅其后续输出（支持 per-call 选项）  |

### `RunOpts` 字段

```go
type RunOpts struct {
Envs       map[string]string // 进程环境变量
Cwd        string            // 工作目录
User       string            // 以该用户执行（镜像内须已存在，不含 ':'）；仅作用于 Run/Start；留空 = 默认（root）
Shell      string            // Shell 程序（默认 /bin/bash，经 `-l -c <cmd>` 执行；镜像内无 bash 时可设 /bin/sh 等）
Stdin      bool // 是否允许通过 SendStdin 写入
RequestTimeout time.Duration // 等待命令启动的时间上限；命令启动后即解除，不限制后续运行与输出。零值 = 客户端默认（60 秒）；Go 无禁用值——要放宽等待请设大该值（Java：requestTimeoutMs(0) = 禁用）
Timeout    time.Duration // 整条命令流的时间上限（发起 start 到结束事件）。零值 = 不限制（E2B 官方 SDK 默认 60 秒，需要请显式设置）。超时只断流报错，进程仍在沙箱中运行
OnStdout   func (string) // 流式 stdout 回调（前台执行）
OnStderr   func (string) // 流式 stderr 回调（前台执行）
}
```

> 命令统一通过 `<shell> -l -c <cmd>` 执行（默认 shell 为 `/bin/bash`），保留登录环境。

### `ConnectOpts` 字段

`ConnectToProcess` 与 `Start` 一样支持两层 per-call 超时，由 `ConnectOpts` 配置：

```go
type ConnectOpts struct {
RequestTimeout time.Duration // 等待 connect start event 的时间上限；事件到达即解除。零值 = 客户端默认（60 秒）；Go 无禁用值（Java：requestTimeoutMs(0) = 禁用）
Timeout        time.Duration // 整条 connect 流的时间上限（发起 connect 到结束事件）。零值 = 不限制。超时只断流报错，进程仍在沙箱中运行
}

// 以可选尾参传入：c.Commands.ConnectToProcess(ctx, pid, runtime.ConnectOpts{Timeout: 30 * time.Second})
```

### `CommandHandle`

由 `Start` / `ConnectToProcess` 返回，用于交互或等待：

| 方法                                                 | 说明                                    |
|----------------------------------------------------|---------------------------------------|
| `Pid() uint32`                                     | 返回进程 PID                              |
| `Wait(onStdout, onStderr) (*CommandResult, error)` | 阻塞等待结束；非 0 退出码会附带 `*CommandExitError` |
| `Disconnect()`                                     | 断开订阅但**不杀进程**                         |
| `Kill() bool`                                      | 杀掉进程                                  |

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
res, _ := h2.Wait(nil, nil)
```

生命周期要点：

- `Disconnect`、超时或连接中断只切断输出流 —— 进程继续在沙箱内运行；终止进程始终是显式操作（`CommandHandle.Kill` / `Commands.Kill`）。
- `Wait` 返回时即释放输出流 —— 正常结束与出错都会关闭流并取消其子 context；只有想在命令结束前停止读取时才需要 `Disconnect`。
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

