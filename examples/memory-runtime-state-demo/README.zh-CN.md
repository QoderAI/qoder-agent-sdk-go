# Memory Runtime State Demo

[English](README.md) | 简体中文

这个 Demo 直接调用 Go SDK `qoder.Query`，覆盖以下场景。

1. `qoder.DisabledMemoryOptions{}` 不向 CLI 发送 SDK Memory 配置。
2. `qoder.NativeMemoryOptions{}` 默认注册 USER + PROJECT Root。
3. `qoder.NativeMemoryOptions{UserScope: &disabled}` 只注册 PROJECT Root，其中 `disabled` 为 `false`。
4. `qoder.NativeMemoryOptions{ProjectScope: &disabled}` 只注册 USER Root。
5. Native 三种情况下 generation、TurnComplete 和 consumption 都默认开启。
6. 原生消费结果通过 `NativeMemoryConsumptionOptions.OnResult` 返回。
7. Native 同时关闭 `ProjectScope` 和 `UserScope` 时，SDK 提示使用 `DisabledMemoryOptions{}` 完全关闭。

先构建需要验证的 CLI，然后在 Go SDK 仓库根目录运行。

```bash
QODERCLI_PATH=/path/to/qodercli/packages/cli/dist/index.js \
  go run ./examples/memory-runtime-state-demo
```

PowerShell 命令如下。

```powershell
$env:QODERCLI_PATH = 'C:\path\to\qodercli\packages\cli\dist\index.js'
go run ./examples/memory-runtime-state-demo
```

`QODERCLI_PATH` 可指向 CLI 二进制或本地 JavaScript 入口。使用 JavaScript 入口时需将 Node.js 放入 `PATH`。默认路径为 `../qodercli/packages/cli/dist/index.js`。

Demo 启动真实 CLI、读取初始化协议并断言原生 Memory 消费结果。空输入流不发送模型请求。默认 Workspace 路径如下。

```text
~/.qoder-test/memory-runtime-states/workspace
```

SDK 初始化协议目前不返回 Dream 状态。CLI 仓库的 `npm run demo:auto-memory:states` 验证 Dream 强制关闭。

以 CLI `v1.1.107` 源码检出的本地 `bundle/qodercli.js` 验证了 `daemon.initialize` 握手。该构建自报 `1.0.0`，daemon 协议版本为 `2`，公告包含 `multi_session_v2` 和 `daemon_queries_v1`。会话初始化仍需要 CLI 登录状态。
