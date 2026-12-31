# Ask Side Question Demo

[English](README.md) | 简体中文

第一轮主会话记住 `violet archive 7319`，第二轮调用由宿主控制释放的 `hold_then_echo`。工具阻塞时，宿主通过 `qoder.QuerySideQuestion.AskSideQuestion` 提问，检查 `control_request_progress` 的 `started` 事件，并断言真实回答复述第一轮的历史口令。宿主随后释放工具并等待主轮次完成。

先在本机登录 CLI，再在 Go SDK 仓库根目录运行。

```bash
QODERCLI_PATH=/absolute/path/to/qodercli go run ./examples/ask-side-question-demo
```

PowerShell 命令如下。

```powershell
$env:QODERCLI_PATH = 'C:\path\to\qodercli.exe'
go run ./examples/ask-side-question-demo
```

`QODERCLI_PATH` 也支持 `.js`、`.cjs`、`.mjs` 入口，并要求 `node` 在 `PATH` 中。省略路径时由 Go SDK 查找 CLI。初始化必须公告 `side_question_v1`。`QODER_E2E_MODEL` 默认使用 `performance`，可设置为本地 CLI 账户支持的模型。
