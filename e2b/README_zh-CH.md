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
├── sandbox.go                        #   Sandbox 结构体：Create / Connect / Pause / Kill / CreateSnapshot / ListSnapshots
├── sandbox_api.go                   #   底层 REST 客户端（SandboxApi）：List / GetInfo / Kill / 快照 / ...
├── template.go                      #   TemplateApi：List / GetInfo / Delete（模板与快照）
├── volume.go                        #   VolumeApi（Create / Connect / List / Destroy）+ Volume 句柄
├── errors.go                        #   类型化错误：AuthenticationError / RateLimitError / VolumeError / ...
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
| `WithRequestTimeout(d time.Duration)` | 单次请求（list/kill/sendInput）的超时；同时限制 Start/ConnectToProcess 等待命令启动的时长。默认 60s。0 禁用单次请求超时，等待命令启动则仍回退 60s 默认值。`VolumeApi.Create` 只对正的超时追加服务端等待 PVC 的时间，该值是整次调用预算的一部分，不是上限；0 时 `Create` 同样不设超时 |
| `WithHTTPClient(client *http.Client)` | 自定义 HTTP 客户端用于 API 请求                            |
| `WithHeaders(headers map[string]string)` | 附加请求头，合并到已配置的请求头之上（请求头名不区分大小写）；只随 volume 控制面请求和 envd 运行时请求发送，不会随 sandbox 控制面请求（创建/杀死/列出 sandbox）发送。`VolumeApi.Create` 的 Agents 存储选项通过它传入 |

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

| 选项                                    | 说明                                            |
|---------------------------------------|-----------------------------------------------|
| `WithConfig(opts...)`                  | 内嵌一组 `ConnectionConfigOption`                 |
| `WithTimeout(seconds int32)`           | sandbox 存活超时，默认 300 秒                       |
| `WithMetadata(map)`                    | sandbox 元数据                                   |
| `WithEnvVars(map)`                     | 注入 sandbox 的环境变量                            |
| `WithAutoPause(bool)`                  | 是否启用自动暂停                                    |
| `WithAutoResume(*api.SandboxAutoResumeConfig)` | 自动恢复配置                                |
| `WithAllowInternetAccess(bool)`        | sandbox 是否可以访问互联网                             |
| `WithNetwork(*api.SandboxNetworkConfig)` | 网络配置（`allowPublicTraffic`、`allowOut`、`denyOut`、`maskRequestHost`） |
| `WithMcp(map)`                        | MCP 配置。在 Kruise Agents 上不生效                       |
| `WithVolumeMounts([]api.SandboxVolumeMount)` | 将 volume 挂载到 sandbox，见 [Volume（VolumeApi / Volume）](#volumevolumeapi--volume) |
| `WithSecure(bool)`                     | **已废弃，空操作**：Kruise Agents 忽略该字段，该选项也不再设置它。保留它只为让已有调用方仍能编译；需要在线上携带该字段时用 `CreateSandboxOpts.Secure` |

### Sandbox 实例方法

| 方法                                     | 说明                       |
|----------------------------------------|--------------------------|
| `SandboxID() string`                   | 返回 sandbox ID            |
| `TemplateID() string`                  | 返回模板 ID                  |
| `EnvdVersion() string`                 | 返回管理 API 上报的 envd 版本      |
| `GetInfo(ctx) (*SandboxInfo, error)`   | 获取 sandbox 详情            |
| `SetTimeout(ctx, timeout int32) error` | 修改超时时间                   |
| `Pause(ctx) (string, error)`           | 暂停                       |
| `Kill(ctx) (bool, error)`              | 销毁                       |
| `CreateSnapshot(ctx, opts...) (*SnapshotInfo, error)` | 为当前 sandbox 创建快照（见“快照”） |
| `ListSnapshots(ctx, opts...)(*SnapshotListResult, error)` | 列出由当前 sandbox 创建的快照     |
| `UpdateNetwork(ctx, network SandboxNetworkUpdate) error` | 替换当前 sandbox 的出网配置（见“更新网络配置”） |
| `Close(ctx) error`                     | `Kill` 的别名，方便 `defer` 使用 |

`Sandbox` 内嵌 `*runtime.Client`，暴露四个子模块：

- `sb.Commands` — 命令执行（`*runtime.Commands`）
- `sb.Pty` — PTY 会话（`*runtime.Pty`）
- `sb.Files` — 文件系统（`*runtime.Filesystem`）
- `sb.CodeInterpreter` — 代码解释器（`*runtime.CodeInterpreter`）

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
| `ConnectSandbox(ctx, sandboxID, timeout int32) (*api.Sandbox, error)`      | 底层连接接口                              |
| `Pause(ctx, sandboxID) (string, error)`                                      | 暂停 sandbox                          |
| `CreateSnapshot(ctx, sandboxID, opts ...CreateSnapshotOpts) (*SnapshotInfo, error)` | 为 sandbox 创建快照                 |
| `ListSnapshots(ctx, opts ...ListSnapshotsOpts) (*SnapshotListResult, error)` | 列出快照，支持分页                       |
| `DeleteSnapshot(ctx, snapshotID) (bool, error)`                                | 删除快照；快照不存在返回 `false, nil`            |
| `UpdateNetwork(ctx, sandboxID, network SandboxNetworkUpdate) error`          | 替换出网配置；404 返回 `not found` 错误 |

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

### 快照（Snapshots）

快照从运行中的 sandbox 创建。快照 ID 可以代替模板 ID 传给 `e2b.Create`，用它启动一个新的 sandbox —— 与官方的
`sandbox.createSnapshot` / `SandboxApi.createSnapshot` 对应。

```go
snap, err := sb.CreateSnapshot(ctx, e2b.CreateSnapshotOpts{Name: "my-snapshot"})

// 列出某个 sandbox 的快照。在 Sandbox 上，列表总是限定于该 sandbox；
// 在 SandboxApi 上可以按条件过滤并分页。
page, err := sb.ListSnapshots(ctx)
page, err = api.ListSnapshots(ctx, e2b.ListSnapshotsOpts{SandboxID: sandboxID, Limit: 10, NextToken: page.NextToken})

// 用快照启动一个新的 sandbox
restored, err := e2b.Create(ctx, snap.SnapshotID, e2b.WithConfig(configOpts...))

// 删除快照。与官方 SDK（SandboxApi.deleteSnapshot）一样，删除是 SandboxApi 上的操作。
deleted, err := api.DeleteSnapshot(ctx, snap.SnapshotID)
```

```go
type SnapshotInfo struct {
SnapshotID string // 传给 Create 即可用该快照启动 sandbox
Names      []string
}

type SnapshotListResult struct {
Snapshots []SnapshotInfo
NextToken string // 下一页的游标，为空表示没有下一页
}
```

- 创建快照只接受 `Name`，不支持官方的 `mode` 选项。但 Kruise Agents 并不使用该名称：快照只以 `SnapshotID`
  标识，返回结果里的 `Names` 为空。
- 在 Kruise Agents 上，删除不存在的快照同样返回成功，所以 `DeleteSnapshot` 在 Kruise Agents 上恒返回 `true`
  （E2B 官方云对此返回 404，对应 `false`）。

### 更新网络配置

`UpdateNetwork` 用于替换运行中 sandbox 的出网配置，与官方的 `sandbox.update_network` / `SandboxApi.update_network`
对应。`Sandbox` 和 `SandboxApi` 上都可以调用。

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

出网配置被整份替换：没有给出的字段（包括 `Rules`）在服务端被清空；nil 与空 map 是同一个请求，已有的规则只能通过重新发送来保留。
Kruise Agents 在 sandbox 仍在创建中时返回 409，在 sandbox 不存在或处于不允许更新的状态时返回 404，
配置无效时返回 400。

### 模板 API（TemplateApi）

`TemplateApi` 用于列出、读取和删除模板。快照的删除走的是同一个操作，`SandboxApi.DeleteSnapshot` 用的就是它。

```go
templates := e2b.NewTemplateApi(e2b.NewConnectionConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")))

list, err := templates.List(ctx)                        // 一次调用返回团队的全部模板
info, err := templates.GetInfo(ctx, "code-interpreter") // 单个模板及其构建信息
deleted, err := templates.Delete(ctx, "my-template")    // 模板不存在时返回 false, nil
```

| 方法                                              | 说明                               |
|-----------------------------------------------------|-----------------------------------|
| `List(ctx) ([]TemplateInfo, error)`                 | 列出团队的模板。不分页                       |
| `GetInfo(ctx, templateID) (*TemplateDetail, error)` | 获取模板及其构建信息；404 返回 `not found`        |
| `Delete(ctx, templateID) (bool, error)`              | 删除模板或快照；不存在时返回 `false, nil`          |

`TemplateInfo` 包含模板的资源、构建状态和使用计数（`TemplateID`、`Names`、`Public`、`BuildStatus`、`CpuCount`、
`MemoryMB`、`DiskSizeMB`、`EnvdVersion`、`BuildCount`、`SpawnCount`、`CreatedAt`、`UpdatedAt`、`LastSpawnedAt`）；
`TemplateDetail` 包含 `TemplateID`、`Names`、`Public`、`SpawnCount`、三个时间戳和 `Builds []TemplateBuild`。

在 Kruise Agents 上，删除不存在的模板同样返回成功，所以 `Delete` 在 Kruise Agents 上恒返回 `true`。

---

## Volume（VolumeApi / Volume）

Volume 是可挂载到 sandbox 中的持久化文件系统。接口与 E2B 官方 SDK `Volume` 的控制面一致：`VolumeApi` 在控制面（`/volumes`）管理 volume 生命周期，`Volume` 实例是 volume 的句柄（ID、name、token）。官方 SDK 的 volume 内容操作不属于本包：Agents 服务端尚未提供 volume 内容 API（`/volumecontent`），请通过挂载了该 volume 的 sandbox 读写 volume 文件。

完整示例：[examples/volume-example](../examples/volume-example)（创建 → 挂载到 sandbox 并验证 → 重新连接 → 销毁；加 `-keep` 可保留 volume 和 sandbox；`-storage-class`、`-access-mode`、`-size`、`-wait-success-seconds` 用于设置 `Create` 的存储请求头，不传则使用 Agents 标记的默认 StorageClass；`-check-auth` 额外验证 401 映射，适用于启用了 API Key 认证的集群）。同一个 volume 以不同 subPath 挂载多次：[examples/volume-subpath-example](../examples/volume-subpath-example)。

```go
volApi := e2b.NewVolumeApi(e2b.NewConnectionConfig(
	e2b.WithAPIKey("xxx"),
	e2b.WithDomain("example.com"),
))

// 创建 volume。Agents 存储选项以 x-e2b-kruise-volume-* 原始请求头的形式
// 通过 WithHeaders 传入。不传 storage-class 请求头时，使用 Agents 标记的
// 默认 StorageClass（而不是 Kubernetes 默认 StorageClass）。
vol, err := volApi.Create(ctx, "my-vol", e2b.WithHeaders(map[string]string{
	"x-e2b-kruise-volume-size":        "10Gi",
	"x-e2b-kruise-volume-access-mode": "ReadWriteMany",
}))
if err != nil {
	log.Fatal(err)
}

// 将其挂载到新 sandbox 的 /mnt/my-data
sb, err := e2b.Create(ctx, "code-interpreter",
	e2b.WithConfig(e2b.WithAPIKey("xxx"), e2b.WithDomain("example.com")),
	e2b.WithVolumeMounts([]api.SandboxVolumeMount{{Name: vol.Name, Path: "/mnt/my-data"}}),
)
```

### 同一个 volume 以 subPath 挂载多次（Agents）

`SandboxVolumeMount` 与官方一致只有 name 和 path。在 Agents 上还可以把同一个 volume 挂到多个路径，每个路径暴露它的一个 `subPath`（或整个 volume）：通过 CSI 挂载元数据 `e2b.agents.kruise.io/csi-volume-config` 传入 `CSIMountConfig` 的 JSON 数组，`pvName` 填 volumeID。服务端会把每个 `subPath` 合并到 volume 的 CSI 路径上，因此这些挂载都是同一个 volume 的不同视图。若某个挂载路径同时出现在 `WithVolumeMounts` 中，以这里的配置为准。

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

### 通过凭证提供方挂载 volume（Agents）

`CSIMountConfig.Attributes` 可以为单次挂载附加参数：服务端会用它覆盖本次挂载所用的 PV 连接参数（CSI `volumeAttributes`），只影响这一次挂载，PV 本身不变。不填时，挂载直接使用 PV 自带的连接参数和凭据。

其中 `credentialProviderName` 用来指定一个凭证提供方（例如上游测试用例里的 `oss-rw`、`oss-bs-rw`、`rrsa-provider`）。开源版 Agents 不处理这个键，它由部署方注册的钩子解析；可用的 provider 及其参数以所用部署的说明为准。

### VolumeApi

每个方法都支持按次传入 `ConnectionConfigOption` 覆盖配置（`opts ...ConnectionConfigOption`），对应官方的按次连接配置。

| 方法                                                   | 说明                                                                   |
|------------------------------------------------------|----------------------------------------------------------------------|
| `Create(ctx, name, opts...) (*Volume, error)`        | 创建 volume（官方：`Volume.create`）；下列 Agents 存储选项通过 `WithHeaders` 传入 |
| `Connect(ctx, volumeID, opts...) (*Volume, error)`   | 按 ID 连接已存在的 volume，通过 `GET /volumes/{volumeID}` 解析（官方：`Volume.connect`）；404 返回 `*VolumeNotFoundError` |
| `GetInfo(ctx, volumeID, opts...) (*VolumeAndToken, error)` | 返回 volume 信息和 token；404 返回 `*VolumeNotFoundError`（官方：`Volume.getInfo`）            |
| `List(ctx, opts...) ([]VolumeInfo, error)`           | 列出全部 volume；响应体为 `null` 或空时返回空列表（官方：`Volume.list`）                                     |
| `Destroy(ctx, volumeID, opts...) (bool, error)`      | 删除 volume；不存在时返回 `false, nil`（官方：`Volume.destroy`）                                |

`Create` 的 Agents 存储选项以 `x-e2b-kruise-volume-*` 原始扩展请求头传入，通过 `WithHeaders`（对应官方的 `headers` 连接选项），不为每个请求头单独提供 option。未传的项只有在 StorageClass 带有 `e2b.agents.kruise.io/default-volume-size` / `e2b.agents.kruise.io/default-volume-access-mode` 注解时才会被填充；access mode 是必填的，既不传请求头又没有注解时 `Create` 返回 400，size 同理。不传 `x-e2b-kruise-volume-storage-class` 时选用的是 Agents 标记的默认 StorageClass，而不是 Kubernetes 默认 StorageClass：只配置了 Kubernetes 默认类的集群仍需显式传该请求头，否则 `Create` 返回 400。显式传入 0 或负数 size 会被拒绝，且仅支持 `Immediate` 绑定模式的 StorageClass（`WaitForFirstConsumer` 会被拒绝）：

| 请求头                                             | 含义                                                        |
|----------------------------------------------------|-------------------------------------------------------------|
| `x-e2b-kruise-volume-storage-class`                | 使用的 StorageClass；留空则解析 Agents 标记的默认类（不是 Kubernetes 默认类） |
| `x-e2b-kruise-volume-access-mode`                  | `ReadWriteOnce`、`ReadOnlyMany`、`ReadWriteMany`、`ReadWriteOncePod` |
| `x-e2b-kruise-volume-size`                         | PVC 容量，Kubernetes quantity 格式，如 `"10Gi"`             |
| `x-e2b-kruise-volume-wait-success-seconds`         | 等待 PVC 绑定的秒数；0、负数或空值使用服务端默认的 60 秒。正的 `WithRequestTimeout` 会加上服务端实际采用的等待时间（默认 60 秒），`Create` 不会在服务端返回前放弃；该值是整次调用预算的一部分，不是上限。`WithRequestTimeout(0)` 时 `Create` 不设客户端超时，只受 context 约束 |

```go
vol, err := volApi.Create(ctx, "my-volume", e2b.WithHeaders(map[string]string{
	"x-e2b-kruise-volume-storage-class":        "standard",
	"x-e2b-kruise-volume-access-mode":          "ReadWriteMany",
	"x-e2b-kruise-volume-size":                 "10Gi",
	"x-e2b-kruise-volume-wait-success-seconds": "30",
}))
```

`WithHeaders` 将请求头合并到连接上已配置的请求头之上，仅对本次调用生效，可与其他按次选项组合使用；请求头名不区分大小写，按次传入的请求头会替换配置中同名但大小写不同的请求头。在 volume 控制面请求上，认证请求头最后设置，因此自定义请求头无法覆盖 `X-API-Key`。

`Volume` 持有 `VolumeID`、`Name`、`Token`、`Domain`（`Token` 和 `Domain` 为官方 API 的保留字段，在 Agents 上为空），也可通过 `NewVolume(volumeID, name, token, domain string, config *ConnectionConfig)` 在本地构造——对应官方的 `new Volume(...)` 构造函数，不发起 API 调用。

### 错误

Volume 相关失败以类型化错误返回，错误映射与官方 Python SDK（`e2b` 2.68.0）一致：

| HTTP               | 错误类型                                                  |
|--------------------|-------------------------------------------------------|
| 401                | `*AuthenticationError`                                |
| 429                | `*RateLimitError`                                     |
| 503                | `*ServiceBusyError`                                   |
| volume 不存在      | `*VolumeNotFoundError`（内嵌 `VolumeError`）          |
| 其他               | `*VolumeError{StatusCode, Message}`                   |

`VolumeError` 的消息为 `"<status>: <message|body>"`：响应体是带 `message` 成员的 JSON 时取该成员（null 以外的任意值），否则取原始响应体，因此空响应体得到 `"<status>: "`（`e2b` 2.68.0 在这一分支把响应体按字节处理，会输出 `b'not json'` 这样的 Python 字节字面量，本 SDK 有意不复刻）。`VolumeNotFoundError` 的消息为 `"Volume <id> not found"`。401、429 和 503 的消息为 `"401: Unauthorized, please check your credentials."`、`"429: Rate limit exceeded, please try again later."` 和 `"503: Service temporarily unavailable, please retry."`，仅当 message 为真值时追加 `" - <message>"`。可用 `e2b.AsVolumeError(err)` 取出内嵌的 `VolumeError`：

```go
if _, err := volApi.GetInfo(ctx, "missing"); err != nil {
    var notFound *e2b.VolumeNotFoundError
    if errors.As(err, &notFound) {
        // volume 不存在
    }
}
if volErr, ok := e2b.AsVolumeError(err); ok {
    // 任意 volume 错误（VolumeError / VolumeNotFoundError）
    fmt.Println(volErr.StatusCode, volErr.Message)
}
```

### 超时

- 控制面请求（`Create`、`Connect`、`GetInfo`、`List`、`Destroy`）受请求超时约束（默认 60s），可通过按次传入的 `WithRequestTimeout` 覆盖。若通过 `WithHTTPClient` 传入了自定义 HTTP 客户端，则原样使用，由它自身的超时决定。

> 平台说明（OpenKruise Agents）：仅当 controller 以 `--e2b-enable-volume-api` 启动时才提供 volume API；当前上游尚未提供 `/volumecontent` 路由、volume token 返回为空，sandbox 详情/列表也不会返回 `volumeMounts`。因此 SDK 只提供 volume 控制面；读写 volume 文件请通过挂载了该 volume 的 sandbox 进行。在 Agents 上，`Connect` 和 `GetInfo` 只能按 volumeID 解析（传 name 会得到 `VolumeNotFoundError`），官方控制面则两者都接受。将卷挂载进 sandbox 在当前上游可用，但需要 CSI 模板；官方默认模板名（`code-interpreter`）在具体集群上可能不存在，需从 `GET /templates` 中选取。

---

## 命令执行（Commands）

通过 `sb.Commands` 操作容器内进程。底层走 envd 的 `Process` gRPC 服务。

### 方法

| 方法                                                          | 说明                                           |
|-------------------------------------------------------------|----------------------------------------------|
| `Run(ctx, cmd, opts...) (*CommandResult, error)`            | **前台执行**：启动命令并等待完成，返回 stdout/stderr/exitCode |
| `Start(ctx, cmd, opts...) (*CommandHandle, error)`          | **后台启动**：返回 handle；输出回调无需调用 `Wait` 即会执行       |
| `List(ctx) ([]ProcessInfo, error)`                          | 列出所有运行中的进程                                   |
| `Kill(ctx, pid uint32) (bool, error)`                       | 向指定 PID 发送 SIGKILL；进程已不存在返回 `false, nil`     |
| `SendSignal(ctx, pid uint32, signal process.Signal) (bool, error)` | 向指定 PID 发送信号（`process.Signal_SIGNAL_SIGTERM` 等）；进程已不存在返回 `false, nil` |
| `SendStdin(ctx, pid uint32, data string) error`             | 向指定进程的 stdin 写入数据（每次调用一个请求）                  |
| `CloseStdin(ctx, pid uint32) error`                         | 关闭进程的 stdin，即发送 EOF。需要 envd 支持（见下文“与 E2B 官方的差异”） |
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

// 以可选尾参传入：sb.Commands.ConnectToProcess(ctx, pid, runtime.ConnectOpts{Timeout: 30 * time.Second})
```

### `CommandHandle`

由 `Start` / `ConnectToProcess` 返回，用于交互或等待：

| 方法                                                 | 说明                                    |
|----------------------------------------------------|---------------------------------------|
| `Pid() uint32`                                     | 返回进程 PID                              |
| `Wait() (*CommandResult, error)`                   | 阻塞直到输出流结束；非 0 退出码会附带 `*CommandExitError`。可多次调用 |
| `IsCompleted() bool`                                | 是否已收到结束事件且输出流已随之关闭；不会阻塞 |
| `Disconnect()`                                     | 断开订阅但**不杀进程**                         |
| `Kill() bool`                                      | 杀掉进程（SIGKILL）                            |

句柄在创建时即启动后台 goroutine 读取输出流，与官方 E2B SDK 一致：`RunOpts` / `ConnectOpts` 的回调在输出到达时被调用，
`Wait` 只负责等待结束并返回累积的结果。若输出流在结束事件之前被切断，`Wait` 失败且不返回结果：调用
`Disconnect` 之后、`Timeout` 超时或输出流出错。这些情况下 `IsCompleted` 均保持 `false`。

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
res, _ := h2.Wait()
```

生命周期要点：

- `Disconnect`、超时或连接中断只切断输出流 —— 进程继续在沙箱内运行；终止进程始终是显式操作（`CommandHandle.Kill` / `Commands.Kill`）。
- `Wait` 在输出流结束时返回，且只负责等待：输出回调由句柄的后台读取 goroutine 调用，不需要调用 `Wait`。输出流被 `Disconnect`、超时或流错误切断时，阻塞中的 `Wait` 会失败；只有在命令结束前停止读取时才需要 `Disconnect`。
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

### 输入流、信号与关闭 stdin

`SendStdin` 每次调用发送一段输入。对交互式命令，用 `StreamInput` 打开一条有序输入流，再通过返回的
`*CommandInputHandle` 写入，与官方的 `sandbox.commands.streamInput(pid)` 一致：

```go
h, _ := sb.Commands.Start(ctx, "cat", runtime.RunOpts{Stdin: true})

in := sb.Commands.StreamInput(ctx, h.Pid()) // 可选：StreamInputOpts{Timeout: ...}
in.Send([]byte("hello ")) // 只把输入入队，按调用顺序发送
in.Send([]byte("world\n"))
err := in.Close()         // 结束输入流，并等待运行时确认

// 向运行中的进程发送信号（进程不存在时与 Kill 相同：返回 false, nil）
sent, _ := sb.Commands.SendSignal(ctx, h.Pid(), process.Signal_SIGNAL_SIGTERM)

// 向以 Stdin: true 启动的进程发送 EOF。需要 envd 支持（见下文“与 E2B 官方的差异”）。
// 官方把这个调用放在命令句柄上；本 SDK 把它与同样按 PID 定位进程的 SendStdin 放在一起。
err = sb.Commands.CloseStdin(ctx, h.Pid())
```

- 输入流失败后，`Send` 返回该失败；句柄已关闭或其输入流已结束时，`Send` 返回错误。输入会被拷贝，
  `Send` 返回后可以立即复用该切片。
- `Close` 可以多次调用，返回相同的结果。**结束输入流不会向进程发送 EOF**：`cat` 会一直运行，直到
  `CloseStdin` 关闭它的 stdin 或它被 kill。传给 `StreamInput` 的 context 同样约束输入流：取消它会使输入流失败。
- `StreamInputOpts.Timeout` 约束整条输入流。零值采用官方默认的 60 秒，负值表示不限制。输入流空闲时，
  客户端会发送保活消息。
- `RunOpts.Tag` 为命令设置标签，`Commands.List` 以 `ProcessInfo.Tag` 回报它。
- 进程要读取输入，必须以 `RunOpts.Stdin = true` 启动。

---

## PTY（伪终端）

`sb.Pty` 在伪终端中运行一个交互式 shell，与官方的 `sandbox.pty.create` / `sandbox.pty.connect` 对应：

```go
h, _ := sb.Pty.Create(ctx, runtime.PtyCreateOpts{
Cols:   80,
Rows:   24,
OnData: func(data []byte) { fmt.Print(string(data)) }, // PTY 的输出，到达即回调
})

sb.Pty.SendInput(ctx, h.Pid(), []byte("echo hello\n"))
sb.Pty.Resize(ctx, h.Pid(), 120, 40)
h.Kill()
```

| 方法                                                                 | 说明                                                     |
|------------------------------------------------------------------------|----------------------------------------------------------|
| `Create(ctx, opts PtyCreateOpts) (*CommandHandle, error)`               | 在新的 PTY 中启动交互式登录 shell（`/bin/bash -i -l`）                |
| `Connect(ctx, pid uint32, opts ...PtyConnectOpts) (*CommandHandle, error)` | 按 PID 连接到运行中的 PTY（PID 见 `Commands.List`）                |
| `SendInput(ctx, pid uint32, data []byte) error`                         | 向 PTY 发送输入（每次调用一个请求）                                      |
| `StreamInput(ctx, pid uint32, opts ...StreamInputOpts) *CommandInputHandle` | 打开一条发往 PTY 的有序输入流（句柄类型与 stdin 相同）                      |
| `Resize(ctx, pid uint32, cols, rows uint16) error`                      | 调整终端大小                                                   |
| `Kill(ctx, pid uint32) (bool, error)`                                   | 用 SIGKILL 结束 PTY；进程已不存在返回 `false, nil`                      |

PTY 的输出是单一路径的字节流，投递给 `PtyCreateOpts.OnData` / `PtyConnectOpts.OnData`：它既不进 stdout 回调，
也不进 `Wait` 的结果。返回的 `CommandHandle` 是这个 shell 进程的句柄（`Pid`、`Wait`、`IsCompleted`、
`Disconnect`、`Kill`）。选项说明与完整示例见
[Runtime SDK 的 PTY 章节](https://github.com/openkruise/agents-api/blob/master/runtime/README_zh-CH.md#pty伪终端)。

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
| `WatchDir(ctx, path, onEvent, opts ...WatchOpts) (*WatchHandle, error)` | 监听目录变更，每发生一次变更调用一次 `onEvent` |

与官方 E2B Python SDK 2.68.0 一致：服务端没有返回文件或目录的信息时，`Rename` 和 `GetInfo` 返回空的 `EntryInfo`，
不报错，此时 `EntryInfo.Type` 为空字符串。

`WatchDir` 在后台 goroutine 中把目录的变更报告给回调，直到监听结束：

```go
exited := make(chan error, 1)
watch, err := sb.Files.WatchDir(ctx, "/tmp/work", func(e runtime.FilesystemEvent) {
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

选项（`WatchOpts`）、事件类型以及监听如何结束，见
[Runtime SDK 的“目录监听”章节](https://github.com/openkruise/agents-api/blob/master/runtime/README_zh-CH.md#目录监听)。
`WatchDir` 不支持 `include_entry` 和 `allow_network_mounts`。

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

---

## 与 E2B 官方的差异

本 SDK 的 API 以官方 E2B SDK 为准，本版本对照的是官方 E2B Python SDK 2.68.0。Kruise Agents 不支持的部分，在 Kruise Agents
上的表现如下（连接 E2B 官方云时，遵循官方行为）：

| 官方 SDK                                                    | 在 Kruise Agents 上的表现                                                                                      |
|-------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------|
| `secure`（`WithSecure`，已废弃）                                 | 被忽略：Kruise Agents 忽略该字段；`WithSecure` 不再发送它                                                                     |
| `mcp`（`WithMcp`）                                            | 不生效                                                                                                          |
| `network.allowPublicTraffic`（`WithNetwork`）                 | 不生效                                                                                                          |
| `network.maskRequestHost`（`WithNetwork`）                    | 一旦设置，请求即返回 400                                                                                             |
| `egressProxy`                                                | 一旦设置，请求即返回 400。本 SDK 无法设置它：`api.SandboxNetworkConfig` 没有对应的字段                                          |
| `commands.closeStdin`（`Commands.CloseStdin`）                | 取决于沙箱中运行的 envd，见下文 |
| `sandbox.updateNetwork`（`UpdateNetwork` 的 `allow_internet_access`）     | 仅对以网络策略注解创建的 sandbox 生效，走旧 TrafficPolicy 后端的 sandbox 会忽略该字段；`allowOut`、`denyOut` 和 `rules` 在两种情况下都正常生效 |
| Kruise Agents 上没有路由的端点（卷内容操作）          | 404                                                                                                            |

- **`Commands.CloseStdin` 需要 envd 支持。** 在 Kruise Agents 上，能否调用取决于目标沙箱中运行的 envd 是否实现
  `CloseStdin` RPC。若未实现，调用会失败，不会向进程发送 EOF。无论是否支持该 RPC，使用
  `CommandInputHandle.Close` 结束输入流都不会发送 EOF。官方 E2B Python SDK 2.68.0 还会在管理面上报的 envd 版本
  低于 0.5.2 时直接报错。本 SDK 不做这项检查：Kruise Agents 上报的版本是固定值（sandbox 为 `0.2.10`，模板为
  `0.1.1`），不随沙箱里实际运行的 envd 变化，按它检查会把所有 sandbox 都拒绝。
- **新增流的时限默认 60 秒。** `PtyCreateOpts.Timeout`、`PtyConnectOpts.Timeout`、`StreamInputOpts.Timeout`
  和 `WatchOpts.Timeout` 采用官方默认值：零值即 60 秒，负值表示不限制（官方 SDK 用 0 表示“不限制”）。
  `RunOpts.Timeout` 与 `ConnectOpts.Timeout` 保持原有规则：零值表示不限制。
- **新增流的 `RequestTimeout` 没有可以禁用等待的取值。** `PtyCreateOpts.RequestTimeout`、`PtyConnectOpts.RequestTimeout`
  和 `WatchOpts.RequestTimeout` 为零值或负值时回落到客户端级请求超时（默认 60 秒），与 `RunOpts.RequestTimeout`
  一致。Java SDK 与此不同：那边 `requestTimeoutMs(0)` 表示禁用等待，负值抛出 `IllegalArgumentException`。
- **`Keepalive-Ping-Interval` 只在新增的流上发送**：PTY 的创建与连接、输入流和目录监听。现有的 `run`、
  `start`、`connect` 请求暂不发送该请求头。
- **`WatchDir` 不支持 `include_entry` 和 `allow_network_mounts`。**
- **快照与模板。** 在 Kruise Agents 上，`DeleteSnapshot` 与 `TemplateApi.Delete` 恒返回 `true`，快照或模板
  不存在时也是如此。Kruise Agents 的模板列表不分页，`TemplateApi.List` 因此一次调用返回全部模板。`List` 与
  `GetInfo` 读取的是 `/templates`，官方 SDK 使用的是 `/v2/templates`。创建快照只接受 `Name`，不支持官方的 `mode`。
- **模板构建与 `/v2/templates` 本 SDK 暂未封装。** Kruise Agents master 已提供这些路由（模板预留与构建、构建状态、
  文件上传、分页的 `GET /v2/templates`、模板别名）；不含这些路由的 Kruise Agents 版本返回 404。`TemplateApi` 仍读取 `/templates`。
