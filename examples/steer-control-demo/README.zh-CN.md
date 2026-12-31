# Steer Control Demo

[English](README.md) | 简体中文

这个示例启动真实 qodercli，检查原生流式输入和 SDK 的会话控制。

| `--scenario` | 验证内容 |
| --- | --- |
| `headless-stdin` | 进程启动后向 stdin 写入一条 NDJSON 用户消息，并收到模型结果。 |
| `headless-priority` | 原生 CLI 收到 `priority: "now"` 后中断正在执行 Bash 的轮次。 |
| `should-query` | SDK 的 `ShouldQuery: false` 写入上下文，首个结果为 0 轮，下一次模型请求能复述该上下文。 |
| `steer` | `StreamInput` 提交 `Priority: "now"`，中断正在等待 MCP 工具的轮次，再执行新指令。 |
| `cancel` | `Interrupt` 返回有序的待处理 UUID。`CancelAsyncMessage` 移除其中一条消息，只有保留的消息执行工具。 |

先登录 CLI。在 Go SDK 仓库根目录执行全部场景。

```bash
QODERCLI_PATH=/absolute/path/to/qodercli go run ./examples/steer-control-demo
```

以下 PowerShell 命令单独执行一个场景。

```powershell
$env:QODERCLI_PATH = 'C:\path\to\qodercli.exe'
go run ./examples/steer-control-demo --scenario cancel --verbose
```

`--verbose` 输出收到的完整消息。`QODERCLI_PATH` 可指向原生 CLI 或本地 JavaScript 入口。两个原生场景需要显式路径。JavaScript 入口和 `headless-priority` 使用 `PATH` 中的 Node.js。`QODER_E2E_MODEL` 默认使用 `performance`，可设置为本地 CLI 账户支持的模型。`cancel` 场景要求初始化公告 `interrupt_receipt_v1`。
