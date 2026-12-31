# E2B Java Client

Java client library for E2B Sandbox management, providing both control plane (sandbox lifecycle) and data plane (runtime
operations) APIs.

## Installation

```xml

<dependency>
    <groupId>io.openkruise</groupId>
    <artifactId>agents-client-e2b</artifactId>
    <version>0.6.0</version>
</dependency>
```

## Overview

| Class                  | Description                                                                                        |
|------------------------|----------------------------------------------------------------------------------------------------|
| `ConnectionConfig`     | Connection configuration with Builder pattern, supports environment variables, custom OkHttpClient |
| `SandboxApi`           | Control plane: create, connect, list, kill, pause, setTimeout, snapshots, network update           |
| `TemplateApi`          | Control plane: list, get info and delete templates                                                 |
| `Sandbox`              | Data plane entry: commands, files, codeInterpreter, pty                                             |
| `SandboxInfo`          | Immutable sandbox information returned by list/getInfo                                             |
| `SnapshotInfo`         | Snapshot information returned by createSnapshot/listSnapshots                                      |
| `SnapshotListResult`   | One page of snapshots and the cursor of the next page, returned by listSnapshots                   |

## Quick Start

```java
import io.openkruise.agents.client.e2b.*;

// Reads E2B_API_KEY and E2B_DOMAIN from environment variables
ConnectionConfig config = new ConnectionConfig.Builder().build();
SandboxApi api = new SandboxApi(config);

// Create → Use → Close connection + Explicitly kill sandbox
Sandbox sandbox = api.create("code-interpreter");
try (sandbox) {
    sandbox.commands.run("echo hello");
    sandbox.files.writeText("/tmp/demo.txt", "Hello!");
} finally {
    api.kill(sandbox.getSandboxID());
}
```

## Documentation

- [English Documentation](src/main/java/io/openkruise/agents/client/e2b/README.md) — Full API reference with examples
- [中文文档](src/main/java/io/openkruise/agents/client/e2b/README_zh-CH.md) — 完整 API 参考及示例

## Examples

- [Lifecycle Management](src/main/java/io/openkruise/agents/client/examples/SandboxApiManagerExample.java)
- [Commands](src/main/java/io/openkruise/agents/client/examples/SandboxCommandsExample.java)
- [Run as User](src/main/java/io/openkruise/agents/client/examples/SandboxRunAsUserExample.java)
- [Files](src/main/java/io/openkruise/agents/client/examples/SandboxFilesExample.java)
- [Code Interpreter](src/main/java/io/openkruise/agents/client/examples/SandboxCodeInterpreterExample.java)
- [Volume Management](src/main/java/io/openkruise/agents/client/examples/SandboxVolumeExample.java)
- [Volume subPath Mounts](src/main/java/io/openkruise/agents/client/examples/SandboxVolumeSubPathExample.java)

## Environment Variables

| Variable      | Description                                 |
|---------------|---------------------------------------------|
| `E2B_API_KEY` | API key for authentication                  |
| `E2B_DOMAIN`  | E2B API domain (default: `your.domain.com`) |

The volume examples read more variables: `E2B_TEMPLATE` and the `E2B_VOLUME_*` options are listed in the [Volume section](src/main/java/io/openkruise/agents/client/e2b/README.md#9-volume-management-volumeapi) of the package README, and `E2B_PROTOCOL`, `E2B_SCHEME` and `SSL_CERT_FILE` in the javadoc of the examples.
