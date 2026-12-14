# E2B Go SDK（e2b 管理客户端）

## 依赖导入

在你的 `go.mod` 中引入 `agents-api` 依赖：[版本查看](https://github.com/openkruise/agents-api/releases)

```
require github.com/openkruise/agents-api <tag>
```

| 包       | 导入路径                                   | 定位                                                                                                    |
|---------|----------------------------------------|-------------------------------------------------------------------------------------------------------|
| **e2b** | `github.com/openkruise/agents-api/e2b` | **管理客户端（Management Client）**：Sandbox 生命周期管理（Create / Connect / Pause / Kill）+ 容器内操作（Commands / Files） |

---

## 包结构

```
e2b/
├── api/                              #   OpenAPI 生成的 REST 客户端（sandbox 管理）
├── sandbox.go                        #   Sandbox 结构体：Create / Connect / Pause / Kill
├── sandbox_api.go                    #   底层 REST 客户端（SandboxApi）：List / GetInfo / Kill / ...
├── traffic_token.go                  #   Traffic JWT 管理器：透明刷新、退避重试、fail-closed
├── keys.go                           #   EncodeForE2BSDK：E2B 生态的 key 兼容编码
└── config.go                         #   ConnectionConfig：Protocol / Scheme / Domain / API URL
```

---

## 快速开始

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

完整的演示可参考：[管理客户端示例](https://github.com/openkruise/agents-api/blob/master/examples/e2b-example/main.go)

---

## 连接配置

### Scheme 与 Protocol

连接行为通过 `ConnectionConfig` 控制，由 **Scheme** 和 **Protocol** 两个正交维度决定 URL 形态。

#### Protocol（路由协议）

| 值              | 常量                    | API URL                          | Sandbox URL                                     |
|----------------|-----------------------|----------------------------------|-------------------------------------------------|
| **Native（默认）** | `e2b.ProtocolNative`  | `https://api.<domain>`           | `https://<port>-<sandboxID>.<domain>`           |
| **Private**    | `e2b.ProtocolPrivate` | `<scheme>://<domain>/kruise/api` | `<scheme>://<domain>/kruise/<sandboxID>/<port>` |

- **Native**：基于子域名路由，对应原生公网部署
- **Private**：基于路径前缀（`/kruise/...`）通过统一网关路由，适用于私有化或本地端口转发场景

> 代码解释器（`sb.CodeInterpreter`）使用独立端口（默认 `49999`），因此其 URL 与上表的 Sandbox URL 不同：
> Native 为 `https://49999-<sandboxID>.<domain>`，Private 为 `<scheme>://<domain>/kruise/<sandboxID>/49999`。
> 该路由由 `sb.CodeInterpreter` 自动处理，API 用法见
> [Runtime SDK 代码解释器](https://github.com/openkruise/agents-api/blob/master/runtime/README_zh-CH.md#代码解释器code-interpreter)章节。

#### Scheme（协议头）

| 值                 | 适用场景              |
|-------------------|-------------------|
| **`"https"`（默认）** | 生产环境 / 公网         |
| **`"http"`**      | 本地端口转发、内网无 TLS 调试 |

#### ConnectionConfigOption 列表

通过 `e2b.NewConnectionConfig(opts...)` 或在 `Create/Connect` 中嵌入 `WithConfig(...)` 应用：

| 选项                                    | 说明                                                |
|---------------------------------------|---------------------------------------------------|
| `WithAPIKey(key string)`              | API Key，写入请求头 `X-API-Key`                         |
| `WithDomain(domain string)`           | 域名，默认 `your.domain.com`                           |
| `WithScheme(scheme string)`           | URL scheme，默认 `https`                             |
| `WithProtocol(p Protocol)`            | 路由协议，默认 `ProtocolNative`                          |
| `WithAPIURL(url string)`              | **最高优先级**：直接覆盖 API base URL，绕过 Protocol/Domain 拼装 |
| `WithSandboxBaseURL(url string)`      | **最高优先级**：直接覆盖 sandbox envd base URL              |
| `WithCodeInterpreterPort(port int)`   | 代码解释器端口，默认 `49999`                              |
| `WithRequestTimeout(d time.Duration)` | 单次请求（list/kill/sendInput）的超时；同时限制 Start/ConnectToProcess 等待命令启动的时长。默认 60s。0 禁用单次请求超时，等待命令启动则仍回退 60s 默认值                                  |
| `WithHTTPClient(client *http.Client)` | 自定义 HTTP 客户端用于 API 请求                            |
| `WithHeader(key, value string)`         | 为每个请求添加自定义 header                              |

#### 优先级

`WithAPIURL` / `WithSandboxBaseURL`（显式覆盖） > `WithProtocol` + `WithDomain` 拼装 > 环境变量 > 默认值

---

## 创建 / 连接 Sandbox

### `Create(ctx, template, opts...) (*Sandbox, error)`

从一个模板创建新 sandbox。`template` 为空时默认 `"code-interpreter"`。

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

连接到已存在 sandbox。

```go
sb, err := e2b.Connect(ctx, "default--xxx-xxx",
e2b.WithConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")),
)
```

### SandboxOption 列表

| 选项                           | 说明                            |
|------------------------------|-------------------------------|
| `WithConfig(opts...)`        | 内嵌一组 `ConnectionConfigOption` |
| `WithTimeout(seconds int32)` | sandbox 存活超时，默认 300 秒         |
| `WithMetadata(map)`          | sandbox 元数据                   |
| `WithEnvVars(map)`           | 注入 sandbox 的环境变量              |
| `WithAutoPause(bool)`        | 是否启用自动暂停                      |
| `WithSecure(bool)`           | 启用安全模式                        |

### Sandbox 实例方法

| 方法                                     | 说明                       |
|----------------------------------------|--------------------------|
| `SandboxID() string`                   | 返回 sandbox ID            |
| `TemplateID() string`                  | 返回模板 ID                  |
| `GetInfo(ctx) (*SandboxInfo, error)`   | 获取 sandbox 详情            |
| `SetTimeout(ctx, timeout int32) error` | 修改超时时间                   |
| `Pause(ctx) (string, error)`           | 暂停                       |
| `Kill(ctx) (bool, error)`              | 销毁                       |
| `Close(ctx) error`                     | `Kill` 的别名，方便 `defer` 使用 |
| `TrafficAccessToken() string`          | 当前缓存的 traffic token（不触发刷新） |
| `RefreshTrafficAccessToken(ctx) (string, error)` | 强制刷新 traffic token |

`Sandbox` 暴露两个子模块：

- `sb.Commands` — 命令执行（`*Commands`）
- `sb.Files` — 文件系统（`*Filesystem`）

---

## Sandbox 管理 API（SandboxApi）

`SandboxApi` 是底层 REST 客户端，可在不创建具体 Sandbox 实例时单独使用（例如列出所有 sandbox）。

```go
api := e2b.NewSandboxApi(e2b.NewConnectionConfig(
e2b.WithAPIKey("xxx"),
e2b.WithDomain("example.com"),
))
```

| 方法                                                                           | 说明                                  |
|------------------------------------------------------------------------------|-------------------------------------|
| `List(ctx, opts ...ListSandboxOpts) (*ListResult, error)`                    | 列出 sandbox，支持分页查询                  |
| `GetInfo(ctx, sandboxID) (*SandboxInfo, error)`                              | 获取 sandbox 详情，404 返回 `not found` 错误 |
| `Kill(ctx, sandboxID) (bool, error)`                                         | 销毁 sandbox；`Debug` 模式下直接返回 `true`   |
| `SetTimeout(ctx, sandboxID, timeout int32) error`                            | 修改超时时间                              |
| `CreateSandbox(ctx, opts CreateSandboxOpts) (*SandboxCreateResponse, error)` | 底层创建接口                              |
| `ConnectSandbox(ctx, sandboxID, timeout int32) (*client.Sandbox, error)`     | 底层连接接口                              |
| `Pause(ctx, sandboxID) (string, error)`                                      | 暂停 sandbox                          |
| `RefreshTrafficAccessToken(ctx, sandboxID) (*TrafficAccessToken, error)`      | 获取新的 traffic access token         |

### ListSandboxOpts

分页查询选项：

```go
type ListSandboxOpts struct {
    // Metadata 通过元数据键值对过滤 sandbox。
    // 键和值会自动进行 URL 编码。
    Metadata map[string]string
    // State 按一个或多个状态过滤 sandbox（如 "running", "paused"）。
    State []api.SandboxState
    // NextToken 分页游标，用于从指定位置开始查询。
    NextToken string
    // Limit 每页返回的最大数量。
    Limit int32
}
```

### ListResult

分页查询结果：

```go
type ListResult struct {
    Sandboxes []SandboxInfo  // 当前页的 sandbox 列表
    NextToken string         // 下一页的游标（为空表示没有更多页）
}
```

### 分页查询示例

```go
// 分页获取所有 sandbox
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
    
    // 检查是否还有更多页
    if result.NextToken == "" {
        break
    }
    nextToken = result.NextToken
}

fmt.Printf("总计: %d 个 sandbox\n", len(allSandboxes))
```

---

## Traffic JWT 自动刷新

当 sandbox 以元数据 `"security.agents.kruise.io/enable-jwt-auth": "true"` 创建时，sandbox-manager 会签发一个
短时效的 **Traffic JWT**。此后每个数据面请求（Commands / Files / CodeInterpreter）都必须携带
`e2b-traffic-access-token` 请求头，否则网关返回 403。

SDK 会透明地处理这一切 —— **调用方无需修改任何代码**：

1. `Create` / `Connect` 从管理 API 获取初始 token 并安装 token 管理器（连接一个已在运行但响应中未带
   token 的 JWT sandbox 时，通过首次刷新以空 token 自举）。
2. 每个数据面请求在发送前一刻获取有效 token。token 会在过期前主动刷新
   （提前量 `min(300s, max(60s, 时长/5))`，再减去少量随机抖动以分散刷新时机）。
3. 多个请求同时需要刷新时，会合并为**一次**刷新调用（刷新失败时同样成立：并发强制刷新保留当前
   token，共享同一次重试）。
4. 刷新失败时按指数退避重试（遵循服务端 `Retry-After`）。当前 token 仍有效时继续使用旧 token；
   一旦过期则**fail-closed**，返回 `*TrafficAccessTokenExpired`，而不是发出一个注定被拒绝的请求。
5. 刷新与调用方的 context 解耦：取消调用方不会中止进行中的刷新。

```go
sb, err := e2b.Create(ctx, "code-interpreter",
    e2b.WithConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")),
    e2b.WithMetadata(map[string]string{"security.agents.kruise.io/enable-jwt-auth": "true"}),
)
// ...数据面调用（Commands / Files / CodeInterpreter）直接可用 ——
// token 的附带与刷新全部自动完成。

// 可选的手动控制：
token := sb.TrafficAccessToken()                 // 缓存中的 token，不触发刷新；非 JWT sandbox 返回 ""
token, err = sb.RefreshTrafficAccessToken(ctx)   // 强制刷新（并发强制刷新会合并）

// 外部签发的初始 token（外部身份提供方部署场景）：
sb2, err := e2b.Connect(ctx, id,
    e2b.WithConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")),
    e2b.WithTrafficAccessToken(jwt), // 种入 manager；后续刷新仍走管理 API
)
```

非 JWT sandbox（没有 traffic token、legacy 不透明 token）以及 `WithDebug(true)` 保持旧行为：不带 traffic
请求头、不刷新，且 `RefreshTrafficAccessToken` 返回错误。

> 底层 `SandboxApi.RefreshTrafficAccessToken(ctx, sandboxID)` POST
> `/sandboxes/{sandboxID}/traffic-access-token` 并返回原始的
> `*TrafficAccessToken{Token, ExpiresAt}`；推荐使用上面 `Sandbox` 层的封装。
> 上游 sandbox-manager 将该端点**仅**注册在 `/kruise/api` 前缀下，因此 SDK 恒定请求
> `{scheme}://{domain}/kruise/api/sandboxes/{sandboxID}/traffic-access-token`，与路由协议无关（默认的
> `ProtocolNative` 也一样）——对齐 Python 补丁（其推导出的 `api_url` 本身自带该前缀）。显式的
> `WithAPIURL` 覆盖仍然原样优先（代理、端口转发场景请指向能服务该刷新路径的 base）。

### 对接启用 JWT 的网关做端到端验证

`examples/jwt-gateway-example` 是 Python SDK `demo_jwt_gateway.py` 的 Go 对应版本：针对开启 `enableJwtAuth=true`
的 sandbox-gateway 与外部 OIDC 签发器跑完整流程 —— 无有效 JWT 的数据面请求被拒绝、携带外部签发 token 的调用
正常（`WithTrafficAccessToken`）、短时效 token 自动轮换。本地翻译代理把刷新端点路由到外部签发器（OSS
sandbox-manager 签发的是不透明 UUID token），因此 SDK 的完整刷新链路 —— header、Retry-After 处理、响应校验 ——
得到端到端验证。部署前置与环境变量见示例文件头部注释。

### Key 兼容编码

`keys.go` 提供 `EncodeForE2BSDK`，将原始（OpenKruise）API key 包装成 E2B 生态工具能识别的
`e2b_` 前缀格式：

```go
encoded := e2b.EncodeForE2BSDK("my-raw-key") // e2b_6f6b6167...
```

编码格式为 `e2b_` + 固定 magic + 版本 `01` + 8 位十六进制长度 + hex body + 8 字节 SHA-256 校验和 ——
与 Python SDK 的 `encode_for_e2b_sdk` 逐字节兼容。

### 上线指引（Rollout）

sandbox-manager 默认保留 legacy 的约 100 年 Traffic JWT 有效期。请先部署本 SDK（或其他具备同等刷新能力的
客户端），再为现有启用 JWT 认证的工作负载配置更短的 `--traffic-access-token-validity`；不具备刷新能力的
客户端在短时效 token 过期后会失去数据面访问。

请先部署 lazy-Connect 行为（重连时通过 sandbox 元数据恢复缺失的 token），再将 sandbox-manager 升级到不再
从 Connect 签发 Traffic JWT 的版本。旧客户端在按 sandbox ID 重连时无法恢复缺失的 token。

---

## 命令执行（Commands）

通过 `sb.Commands` 操作容器内进程。底层走 envd 的 `Process` gRPC 服务。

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

// 以可选尾参传入：sb.Commands.ConnectToProcess(ctx, pid, runtime.ConnectOpts{Timeout: 30 * time.Second})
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
h, _ := sb.Commands.Start(ctx, "sleep 60; echo done > /tmp/result.txt", runtime.RunOpts{Timeout: 0})
fmt.Println("pid =", h.Pid())

// 断开订阅但不杀进程；此时客户端进程可以直接退出。
h.Disconnect()

// 之后在新的客户端进程上：按 sandboxID 重新附着沙箱（paused 时自动恢复），
// 再按 pid 订阅运行中的命令并等待结束。
sb2, _ := e2b.Connect(ctx, sandboxID) // sandboxID 与 pid 需自行持久化到进程外
h2, _ := sb2.Commands.ConnectToProcess(ctx, pid)
res, _ := h2.Wait(nil, nil)
```

生命周期要点：

- `Disconnect`、超时或连接中断只切断输出流 —— 进程继续在沙箱内运行；终止进程始终是显式操作（`CommandHandle.Kill` / `Commands.Kill`）。
- `Wait` 返回时即释放输出流 —— 正常结束与出错都会关闭流并取消其子 context；只有想在命令结束前停止读取时才需要 `Disconnect`。
- 非零退出码使 `Wait` 在返回结果的同时返回 `*CommandExitError`。
- 流式 stdout/stderr 只投递给启动命令的那条连接，重连拿不到历史输出。需要历史输出请把命令输出重定向到文件，重连后用 `sb.Files.Read` 读回。
- 要在新客户端进程重连，sandboxID 与 pid 必须持久化到进程外（文件/DB）；没有它们就无法再次附着该命令。

命令超时 vs 沙箱存活时间 —— 两个不同的时钟：

| 时钟 | 约束范围 | 到期后果 |
|---|---|---|
| `RunOpts.Timeout`（0 = 无限制） | 命令的输出流 | 流报错失败；进程继续在沙箱内运行 |
| 沙箱存活时间（控制面，创建时经 `e2b.WithTimeout` 设定） | 整个沙箱 | 沙箱被销毁，后台进程随之终止 |

完整可运行的两阶段示例（后台启动 → 断开 → 新进程重连 → 等待 → 读取结果文件 → kill）见 [examples/background-command](../examples/background-command)；reconnect 阶段加 `-kill` 可用 `CommandHandle.Kill` 提前终止重连的进程（被杀进程 envd 上报的 -1 退出码以 `*CommandExitError` 呈现），而非等待其自然结束。

### 示例

```go
// 前台执行 + 流式输出
res, err := sb.Commands.Run(ctx, "ls -la /tmp", runtime.RunOpts{
Cwd:      "/tmp",
Envs:     map[string]string{"LANG": "C"},
OnStdout: func (line string) { fmt.Print(line) },
})

// 后台启动 + 主动 Kill
h, _ := sb.Commands.Start(ctx, "sleep 60")
fmt.Println("pid =", h.Pid())
h.Kill()
```

---

## 文件系统（Filesystem）

通过 `sb.Files` 操作容器内文件。元数据操作走 envd Filesystem gRPC，文件内容读写走 HTTP `/files` 端点。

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
sb.Files.MakeDir(ctx, "/tmp/work")

entries, _ := sb.Files.List(ctx, "/tmp")
for _, e := range entries {
fmt.Printf("%s %s (%d bytes)\n", e.Type, e.Name, e.Size)
}

sb.Files.Rename(ctx, "/tmp/work", "/tmp/done")
sb.Files.Remove(ctx, "/tmp/done")

// 文件内容读写
sb.Files.WriteText(ctx, "/tmp/hello.txt", "Hello, World!")
content, _ := sb.Files.ReadText(ctx, "/tmp/hello.txt")
fmt.Println(content) // Hello, World!

// 流式读取大文件（需关闭）
rc, _ := sb.Files.ReadStream(ctx, "/tmp/large.log")
defer rc.Close()
io.Copy(os.Stdout, rc)
```
