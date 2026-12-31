# Examples

[English](README.md) | 简体中文

以下案例对应 TypeScript SDK 固定版本中的 `examples/` 目录。查询、权限、MCP 和会话存储的基础用法见 [Go SDK README](../README.zh-CN.md)。

| 目录 | 用途 |
| --- | --- |
| [interactive-chat-demo/](interactive-chat-demo/) | 交互式多轮对话，显示流式输出并处理工具审批。 |
| [list-models-demo/](list-models-demo/) | 显示 CLI 的可用模型、默认模型和来源。 |
| [service-account-token-demo/](service-account-token-demo/) | 由宿主交换服务账号令牌，验证模型目录、推理和排队恢复。 |
| [usage-info-demo/](usage-info-demo/) | 显示账号配额与会话积分。 |
| [steer-control-demo/](steer-control-demo/) | 验证 CLI 原始输入和 SDK 流式输入中的优先级、转向、中断及排队取消。 |
| [inprocess-mcp-demo/](inprocess-mcp-demo/) | 注册同进程天气和温度换算工具。 |
| [memory-runtime-state-demo/](memory-runtime-state-demo/) | 验证 CLI 的原生 Memory 配置、作用域和消费结果。 |
| [byok-validation-demo/](byok-validation-demo/) | 列出 BYOK 供应商并验证模型和密钥。 |
| [image-input-demo/](image-input-demo/) | 将本地图像或 HTTP(S) 图片 URL 作为内容块发送。 |
| [session-stores/redis/](session-stores/redis/) | Redis `SessionStore` 参考实现。 |
| [session-stores/postgres/](session-stores/postgres/) | PostgreSQL `SessionStore` 参考实现。 |
| [quick-start-demo/](quick-start-demo/) | 创建一次查询，在临时目录中修改示例 README 并校验结果。 |
| [ask-side-question-demo/](ask-side-question-demo/) | 在主会话工具运行时提出旁路问题，验证两条请求彼此独立。 |
| [mcp-oauth-demo/](mcp-oauth-demo/) | 使用模拟 CLI 演练宿主驱动的 MCP OAuth。 |
| [model-policy-demo/](model-policy-demo/) | 用 `ResolveModel` 按请求选择运行时可用模型。 |
| [rewind-edit-session-demo/](rewind-edit-session-demo/) | 回退文件和会话，再验证替换输入及恢复后的历史。 |
| [rewind-edit-web-demo/](rewind-edit-web-demo/) | 在本地网页中查看、预览并回退会话。 |
| [skill-demo/](skill-demo/) | 演练单轮、多轮、同进程工具、权限回调和会话恢复。 |

## 前置条件

在 Go SDK 仓库根目录运行。工具链版本以 [go.mod](../go.mod) 为准。

```bash
go mod download
go build ./examples/...
```

调用真实运行时的案例需要可用的 Qoder CLI。先运行 `qoder` 完成登录，再在同一终端运行案例。使用本地构建时，可显式指定路径。

```bash
export QODERCLI_PATH=/absolute/path/to/qodercli
"$QODERCLI_PATH" --version
```

```powershell
$env:QODERCLI_PATH = (Get-Command qodercli -CommandType Application).Source
& $env:QODERCLI_PATH --version
```

## 运行

以下命令从仓库根目录启动。多数案例复用 CLI 登录，服务账号和数据库案例按各自说明配置凭据。

```bash
go run ./examples/quick-start-demo
go run ./examples/list-models-demo
go run ./examples/usage-info-demo
go run ./examples/steer-control-demo
go run ./examples/inprocess-mcp-demo
go run ./examples/memory-runtime-state-demo
go run ./examples/byok-validation-demo
go run ./examples/image-input-demo
go run ./examples/image-input-demo ./picture.png "用一句话描述这张图片。"
go run ./examples/image-input-demo https://example.com/image.png "图中有什么？"
go run ./examples/ask-side-question-demo
go run ./examples/mcp-oauth-demo
go run ./examples/model-policy-demo
go run ./examples/rewind-edit-session-demo
go run ./examples/rewind-edit-web-demo
go run ./examples/skill-demo all
```

交互式案例默认询问工具权限。可以预授权少量工具，或对整个交互会话启用自动审批。

```bash
go run ./examples/interactive-chat-demo
go run ./examples/interactive-chat-demo --allowed Read,Glob
go run ./examples/interactive-chat-demo --auto-approve
```

交互界面使用 Go SDK 当前公开的消息类型。TypeScript 示例中的限流通知展示需要 Go SDK 提供对应事件。

`byok-validation-demo` 可读取 `BYOK_PROVIDER`、`BYOK_MODEL`、`BYOK_API_KEY`、`BYOK_URL` 和 `BYOK_STYLE`。未设置 `BYOK_API_KEY` 时，案例使用测试值演示失败结果。回退网页的端口、工作目录和恢复方式见 [Rewind Edit Web Demo](rewind-edit-web-demo/README.zh-CN.md)。

服务账号案例从环境读取已配置的 `QODER_SERVICE_ACCOUNT_KEY` 或 `QODERCN_SERVICE_ACCOUNT_KEY`。若同时设置两者，用 `QODER_SA_DEMO_BRAND=global` 或 `cn` 选择。也可用 `QODER_SA_DEMO_MODEL` 选择模型。

```bash
go run ./examples/service-account-token-demo

QODERCLI_PATH=/absolute/path/to/qodercli \
QODER_SA_DEMO_REQUIRE_QUEUE=1 \
QODER_SA_DEMO_ATTEMPTS=5 \
go run ./examples/service-account-token-demo
```

排队验证需要运行环境和模型实际触发容量排队。案例会检查这组事件是否完整出现。

```text
宿主 SAT 回调 → 模型请求进入队列 → queued → ready → 助手回复与成功结果
```

数据库启动、适配器运行和一致性测试见 [SessionStore 参考适配器](session-stores/README.zh-CN.md)。

本地验证命令使用模拟 CLI、同进程 MCP、HTTP 测试服务和临时文件。运行真 CLI 的端到端场景前，按相应案例说明准备 CLI 版本、认证和服务。

```bash
go test ./examples/... ./tests
```

## 调试模式

交互式案例用 `--debug` 将 SDK 消息写为 NDJSON。每行是一条 JSON 消息，程序启动时会显示日志路径。

```bash
go run ./examples/interactive-chat-demo --debug

tail -f /path/to/chat.ndjson
jq . /path/to/chat.ndjson
```

日志可能包含会话输入、工具结果和路径，分享前请检查内容。
