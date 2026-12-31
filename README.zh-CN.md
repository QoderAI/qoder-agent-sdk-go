# Qoder Agent SDK for Go

[English](README.md) | 简体中文

在 Go 应用中调用 Qoder Agent，读取流式消息，并由应用管理工具、权限、工作目录、MCP 服务和会话。模块路径为 `github.com/QoderAI/qoder-agent-sdk-go`，主包名为 `qoder`。协议类型位于 `github.com/QoderAI/qoder-agent-sdk-go/protocol`。

## 安装

- 安装 Go 1.26.0 或更高版本。本仓库在 `go.mod` 中指定了 Go 1.26.12 工具链，首次接入可使用这个版本。
- 首次启动本地查询时，SDK 从缓存加载或自动安装默认版本的原生 CLI。如果指定了本地 CLI，SDK 会优先使用该程序，并在启动后协商协议和能力。

### 从模块仓库安装

SDK 通过公开 Go 模块代理分发，无需额外的 Git 凭据配置。若应用尚无 `go.mod`，先在应用目录执行 `go mod init example.com/qoder-go-demo`。

选择对应品牌的 Go 模块，根包名均为 `qoder`。

| 品牌 | 模块 |
| --- | --- |
| Global | `github.com/QoderAI/qoder-agent-sdk-go` |
| CN | `github.com/QoderAI/qoder-agent-sdk-go/cn` |

```bash
go get github.com/QoderAI/qoder-agent-sdk-go
```

在应用中导入所选模块，通过 `qoder` 包名调用 SDK。可在 `go get` 命令末尾加 `@版本` 固定发布标签。

### 从本地源码接入

开发 SDK 或验证尚未发布的提交时，在同一个父目录中检出 SDK 并创建示例应用。所检出的版本应使用上面的模块路径。

```bash
git clone https://github.com/QoderAI/qoder-agent-sdk-go.git
mkdir qoder-go-demo
cd qoder-go-demo
go mod init qoder-go-demo
go mod edit -require=github.com/QoderAI/qoder-agent-sdk-go@v0.0.0
go mod edit -replace=github.com/QoderAI/qoder-agent-sdk-go=../qoder-agent-sdk-go
```

已有 Go 项目可以在其模块根目录执行最后两条命令。

## 运行时行为

普通本地 `qoder.Query` 通过进程级 daemon 调用 Qoder CLI。首次查询按需启动 daemon，后续查询共享已就绪的实例，各自打开会话。应用退出前调用 `qoder.ShutdownDaemon()`，等待默认实例停止。

未指定 CLI 时，SDK 优先使用锁定版本的托管缓存。缓存缺失时下载安装并校验 SHA-256。平台未被锁表覆盖时，SDK 查找当前品牌的本机安装目录和 `PATH`。对于锁表覆盖的平台，安装失败会返回具体错误。

### 在 CI 或离线部署前预装

在应用模块目录运行预装命令，使用应用依赖的 SDK 版本和锁表。`--target` 省略时使用宿主平台。CN 应用使用带 `/cn` 的模块路径，并设置 `QODERCN_RUNTIME_CACHE_DIR`。

```bash
go run github.com/QoderAI/qoder-agent-sdk-go/cmd/qoder-runtime-install \
  --target linux-x64 --cache-dir ./runtime-cache
export QODER_RUNTIME_CACHE_DIR="$(pwd)/runtime-cache"
export QODER_SKIP_DOWNLOAD=1
```

也可用 `--local-archive` 提供锁表指定的 ZIP 或 tar.gz。缓存目录应位于可执行的本地文件系统。随容器镜像交付时，将该目录连同安装标记一起复制到运行环境。

使用内部镜像时，将 `QODER_CLI_MIRROR` 设为 HTTPS 基础地址，并将原始制品放在该地址下的 `releases/<CLI 版本>/<制品文件名>`。SDK 仍按同一份锁表校验 SHA-256。

`qoder.StartDaemon` 每次显式启动一个 daemon，并等待握手。最近启动成功的实例会成为默认实例。应用可通过 `Options.Daemon` 将查询绑定到指定实例，并通过该实例的 `Stop()` 管理其生命周期。绑定后，认证、CLI 路径和代理等进程级配置由 `StartDaemonOptions` 提供，查询的工作目录和工具权限由 `Options` 提供。

默认传输以独立进程启动 CLI。若安装的命令为 `qoder`，可在运行 Go 程序的终端中显式指定它。

```bash
export QODERCLI_PATH="$(command -v qoder)"
```

Windows PowerShell 使用以下命令。

```powershell
$env:QODERCLI_PATH = (Get-Command qoder -CommandType Application).Source
```

也可把绝对路径传给 `StartDaemonOptions.PathToQoderCLIExecutable`。隐式启动默认 daemon 时，对应字段为 `Options.PathToQoderCLIExecutable`。需要 Worker 形态时，在 `StartDaemonOptions` 中将 `LaunchMode` 指向 `"worker"`，用 `PathToQoderWorkerRuntime` 指定运行时入口，并准备 Node.js。已就绪的默认 daemon 会沿用启动时的传输和进程级配置。

## 认证

本机首次使用时，在终端运行 `qoder` 并按提示登录，然后在同一用户下运行示例。`qoder.QodercliAuth()` 复用本机已有的 CLI 登录状态。 [CLI 登录与认证](https://docs.qoder.com/zh/cli/authentication)

| 场景 | Go SDK 配置 | 凭据来源 |
| --- | --- | --- |
| 本地开发 | `qoder.QodercliAuth()` | 当前用户的 CLI 登录状态 |
| 使用个人权限执行自动化 | `qoder.AccessTokenFromEnv(nil)` | `QODER_PERSONAL_ACCESS_TOKEN` |
| 使用组织服务账号 | `qoder.ServiceAccountFromEnv(nil)` | `QODER_SERVICE_ACCOUNT_KEY` |

由 `Query` 按需启动 daemon 时，将认证配置写入 `Options.Auth`。显式启动 daemon 时，设置 `StartDaemonOptions.Auth`，随后通过 `Options.Daemon` 绑定该实例并继承认证。个人访问令牌可在 Qoder 账户的集成页面创建，由宿主通过环境变量或密钥管理服务提供。 [个人访问令牌](https://qoder.com/account/integrations)

## 快速开始

在示例应用目录创建 `main.go`。这个程序在当前目录提问，逐条读取消息，最后输出查询结果。

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) (err error) {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()

	return runQuery(ctx, "请用三句话总结当前目录的代码。", qoder.Options{
		Auth: qoder.QodercliAuth(),
		CWD:  &cwd,
	})
}

func runQuery(ctx context.Context, prompt string, options qoder.Options) error {
	_, err := runPrompt(ctx, qoder.TextPrompt(prompt), options)
	return err
}

func runPrompt(ctx context.Context, prompt qoder.Prompt, options qoder.Options) (sessionID string, err error) {
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  prompt,
		Options: options,
	})
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, q.Close()) }()

	for {
		message, err := q.Next(ctx)
		if errors.Is(err, io.EOF) {
			return sessionID, nil
		}
		if err != nil {
			return sessionID, err
		}

		switch result := message.(type) {
		case *qoder.SDKResultSuccess:
			if result.IsError {
				return sessionID, fmt.Errorf("查询失败：%s", result.Result)
			}
			sessionID = result.SessionID
			fmt.Println(result.Result)
		case *qoder.SDKResultError:
			return sessionID, fmt.Errorf("查询失败（%s）：%v", result.Subtype, result.Errors)
		}
	}
}
```

保存后，在示例应用目录执行以下命令。

```bash
go mod tidy
go run .
```

## 基本用法

`qoder.Query(ctx, params)` 返回 `QueryHandle`。创建时的 `ctx` 控制整场查询，`Next(ctx)` 的 `ctx` 约束本次读取。读到 `io.EOF` 后，使用 `Close()` 清理会话。`SDKAssistantMessage.Message.Content` 包含完整的助手内容块，其中 `Type == "text"` 且 `Text != nil` 的块可直接展示。需要逐步更新界面时，可启用 `Options.IncludePartialMessages` 并处理 `SDKPartialAssistantMessage`。

应用需要主动启动并复用 daemon 时，将下面的函数加到快速开始的 `main.go` 中，并把 `main` 中的 `run(ctx)` 调用换成 `runWithDaemon(ctx, "请用中文回答，并引用相对于工作目录的文件路径。", 5)`。两次 `Query` 共用同一个 daemon，各自创建会话，并分别应用同一条系统提示和 5 轮的执行上限。

```go
func runWithDaemon(ctx context.Context, systemPrompt string, maxTurns int) (err error) {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	startCtx, cancelStart := context.WithTimeout(ctx, 30*time.Second)
	d, err := qoder.StartDaemon(startCtx, qoder.StartDaemonOptions{
		Auth: qoder.QodercliAuth(),
	})
	cancelStart()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.Stop()) }()

	options := qoder.Options{
		Daemon:       d,
		CWD:          &cwd,
		SystemPrompt: qoder.TextSystemPrompt(systemPrompt),
		MaxTurns:     &maxTurns,
	}
	if err := runQuery(ctx, "当前目录有哪些主要文件？", options); err != nil {
		return err
	}
	return runQuery(ctx, "当前目录的代码应该从哪个文件开始阅读？", options)
}
```

`SystemPrompt` 和 `MaxTurns` 都在创建查询时传入。`qoder.TextSystemPrompt` 将字符串转换为 SDK 接受的系统提示类型，`MaxTurns` 接收整数指针。传入 `StartDaemon` 的上下文只约束启动，所有绑定查询结束后再调用 `d.Stop()`。也可直接从 `d` 调用 `ListSessions`、`GetModels`、`AccountInfo` 和 `Mcp()` 等管理 API。

## 业务归因

接入方可在 `StartDaemonOptions.Business` 中配置宿主的 `Product` 和可选的 `Version`，再通过 `Options.Business` 为各个查询设置 `Type` 或 `ModelKey`。值由集成方分配。模型选择使用 `Options.Model`，业务归因要求 CLI 公告相应的 daemon 能力。

## 代码安全

从本节开始，示例沿用「快速开始」中的 `main.go`。只展示调用语句的代码块可替换 `run` 中最后的 `return runQuery(...)`，保留现有的工作目录读取和 daemon 清理。定义了函数或类型的代码块可加到文件末尾，按文中给出的调用方式运行。

`Options.SecurityScan` 可开启编辑后的静态检查 `L1StaticCheck`、轻量仓库扫描 `L2LightweightScan` 和深度扫描 `L3DeepScan`。下面开启前两项。开关用布尔指针表示，省略的开关默认关闭。

```go
enabled := true
return runQuery(ctx, "检查当前仓库，列出需要优先修复的代码安全问题。", qoder.Options{
	Auth: qoder.QodercliAuth(),
	CWD:  &cwd,
	SecurityScan: &qoder.SecurityScanOptions{
		L1StaticCheck:     &enabled,
		L2LightweightScan: &enabled,
	},
})
```

## 工具与权限

`AllowedTools` 中的工具可自动批准，其余工具按 `PermissionMode` 和 `CanUseTool` 处理。`DisallowedTools` 禁用指定工具。下面自动批准读取、列举和搜索操作，并显式禁用 Shell。

```go
return runQuery(ctx, "阅读 README 并总结项目用途。", qoder.Options{
	Auth:            qoder.QodercliAuth(),
	CWD:             &cwd,
	AllowedTools:    []string{"Read", "Glob", "Grep"},
	DisallowedTools: []string{"Bash"},
})
```

需要由宿主作出授权决定时，提供 `CanUseTool` 回调。下面用 `Tools` 选择可用的内置工具集，并在回调收到授权请求时，只允许 `Read`。回调的上下文控制本次授权请求。

```go
mode := qoder.PermissionMode("default")
return runQuery(ctx, "读取 README，列出项目的主要功能。", qoder.Options{
	Auth:           qoder.QodercliAuth(),
	CWD:            &cwd,
	Tools:          qoder.ToolNames{"Read", "Glob", "Grep"},
	PermissionMode: &mode,
	CanUseTool: func(ctx context.Context, name string, _ map[string]any, _ qoder.CanUseToolOptions) (qoder.PermissionResult, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name == "Read" {
			return qoder.AllowPermissionResult{}, nil
		}
		return qoder.DenyPermissionResult{Message: "当前任务只授权读取文件。"}, nil
	},
})
```

## 计划模式

将 `Options.PlanMode` 指向 `true`，可以在处理第一条用户消息前启用计划模式。计划模式有独立状态，`Options.PermissionMode` 仍用于工具权限。

```go
enabled := true
mode := qoder.PermissionMode("default")
return runQuery(ctx, "先为新增单元测试制订计划，列出拟覆盖的场景。", qoder.Options{
	Auth:           qoder.QodercliAuth(),
	CWD:            &cwd,
	PermissionMode: &mode,
	PlanMode:       &enabled,
})
```

在交互界面中，保留 `qoder.Query` 返回的句柄 `q`。例如用户确认方案后，在发送下一条消息前调用 `setPlanMode(ctx, q, false)`。这些操作需要 CLI 公告 `plan_mode_v1`。

```go
func setPlanMode(ctx context.Context, q qoder.QueryHandle, active bool) error {
	plan, ok := q.(qoder.QueryPlanMode)
	if !ok {
		return errors.New("当前查询不支持计划模式")
	}
	state, err := plan.GetPlanMode(ctx)
	if err != nil {
		return err
	}
	if state.Active == active {
		return nil
	}
	_, err = plan.SetPlanMode(ctx, active)
	return err
}
```

## 工作目录

`Options.CWD` 指定查询的项目目录，`Options.AdditionalDirectories` 可添加其他目录。给 `main.go` 的导入列表加上 `"path/filepath"`，将下面的 `my-project` 改成相对于当前目录的项目路径。

```go
projectDir := filepath.Join(cwd, "my-project")
return runQuery(ctx, "分析这个项目的目录结构。", qoder.Options{
	Auth: qoder.QodercliAuth(),
	CWD:  &projectDir,
})
```

## 交互式会话

单轮请求使用 `qoder.TextPrompt`。多轮会话可用 `qoder.StreamPrompt` 传入实现 `qoder.UserMessages` 的输入流。下面把两条消息发给同一个查询。把 `"github.com/QoderAI/qoder-agent-sdk-go/protocol"` 加入导入列表，把以下代码加到文件末尾，并在 `run` 的最后调用 `return runConversation(ctx, cwd)`。

```go
type chatInput <-chan string

func (input chatInput) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	select {
	case <-ctx.Done():
		return qoder.SDKUserMessage{}, ctx.Err()
	case text, ok := <-input:
		if !ok {
			return qoder.SDKUserMessage{}, io.EOF
		}
		return qoder.SDKUserMessage{
			Message: qoder.MessageParam{
				Role:    "user",
				Content: protocol.TextContent(text),
			},
		}, nil
	}
}

func runConversation(ctx context.Context, cwd string) error {
	input := make(chan string, 2)
	input <- "总结当前项目的主要模块。"
	input <- "再列出每个模块的入口文件。"
	close(input)

	_, err := runPrompt(ctx, qoder.StreamPrompt{Messages: chatInput(input)}, qoder.Options{
		Auth: qoder.QodercliAuth(),
		CWD:  &cwd,
	})
	return err
}
```

接入聊天界面时，可在用户提交后向通道写入消息，结束输入时关闭通道。持续调用 `QueryHandle.Next` 读取多轮输出，每条 `result` 表示一轮结束。运行中可用 `StreamInput` 提交额外输入，用 `Interrupt(ctx)` 停止当前回复并保留会话。需要撤销排队的异步消息时，为它分配会话内唯一的 `UUID`，再调用 `CancelAsyncMessage(ctx, uuid)`。

首次打开或恢复会话默认最多等待 120 秒，可用 `Options.SessionOpenTimeoutMs` 调整，单位为毫秒。协议初始化单独计时。

## 外部会话存储

查询默认在本地保存会话。配置 `Options.SessionStore` 后，SDK 会将 CLI 已写入的记录镜像到宿主存储。以下示例用同一个内存存储运行两次查询，以第一次返回的会话 ID 恢复对话。在 `run` 的最后调用 `return runWithSessionStore(ctx, cwd)`。

```go
func runWithSessionStore(ctx context.Context, cwd string) error {
	options := qoder.Options{
		Auth:         qoder.QodercliAuth(),
		CWD:          &cwd,
		SessionStore: &qoder.InMemorySessionStore{},
	}
	sessionID, err := runPrompt(ctx, qoder.TextPrompt("总结这个项目的主要模块。"), options)
	if err != nil {
		return err
	}
	if sessionID == "" {
		return errors.New("查询未返回会话 ID")
	}

	options.Resume = &sessionID
	return runQuery(ctx, "根据上次的总结，推荐一个阅读顺序。", options)
}
```

`InMemorySessionStore` 的数据随应用进程退出而消失。一次性查询可以把 `Options.PersistSession` 指向 `false`，此配置与 `SessionStore` 互斥。

宿主也可以用 `Options.ResolveSessionArtifacts` 提供会话产物的完整快照。例如，应用已经生成了 `outputs/report.pdf`，可在查询选项中注册下面的回调。使用此例时，在导入列表中加入 `"path/filepath"`。返回空切片会清空快照，返回错误会沿用 CLI 快照。

```go
return runQuery(ctx, "概述本次会话的交付内容。", qoder.Options{
	Auth: qoder.QodercliAuth(),
	CWD:  &cwd,
	ResolveSessionArtifacts: func(_ string, dir string) (qoder.ResolveSessionArtifactsResult, error) {
		return qoder.ResolveSessionArtifactsResult{
			Artifacts: []qoder.SessionArtifact{
				qoder.PresentedSessionArtifact{
					SessionArtifactBase: qoder.SessionArtifactBase{
						Path:        filepath.Join(dir, "outputs", "report.pdf"),
						DisplayPath: "outputs/report.pdf",
						Name:        "report.pdf",
					},
				},
			},
		}, nil
	},
})
```

### 生产环境存储

用宿主管理的共享存储实现 `SessionStore.Append` 和 `SessionStore.Load`。写入时按会话键隔离数据，读取时保留追加顺序。需要列出、删除会话或读取子代理记录时，可实现对应的可选接口。下面将一场已有的本地会话导入宿主传入的 `store`。导入成功后，后续查询可以用同一个 `store` 和 `sessionID` 恢复会话。

```go
func importLocalSession(ctx context.Context, cwd, sessionID string, store qoder.SessionStore) error {
	return qoder.ImportSessionToStore(ctx, sessionID, store, &qoder.ImportSessionToStoreOptions{
		Dir: &cwd,
	})
}
```

## 自定义工具

`qoder.Tool` 将工具声明和 Go 处理函数绑定，`qoder.CreateSdkMcpServer` 将工具注册为同进程 MCP 服务。将 `"github.com/modelcontextprotocol/go-sdk/mcp"` 加入导入列表，添加下面的函数，并在 `run` 的最后调用 `return runWithGreetingTool(ctx, cwd)`。运行时工具名中的 `greetings` 取自 `Options.McpServers` 的键。

```go
func runWithGreetingTool(ctx context.Context, cwd string) error {
	hello, err := qoder.Tool(&mcp.Tool{
		Name:        "hello",
		Description: "返回应用的欢迎语。",
		InputSchema: map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "你好，欢迎使用 Qoder！"}},
		}, nil
	}, nil)
	if err != nil {
		return err
	}

	tools := []qoder.SdkMcpToolDefinition{hello}
	server, err := qoder.CreateSdkMcpServer(qoder.CreateSdkMcpServerOptions{
		Name:  "greetings",
		Tools: &tools,
	})
	if err != nil {
		return err
	}

	return runQuery(ctx, "调用 hello 工具，告诉我应用的欢迎语。", qoder.Options{
		Auth:         qoder.QodercliAuth(),
		CWD:          &cwd,
		McpServers:   map[string]qoder.McpServerConfig{"greetings": server},
		AllowedTools: []string{"mcp__greetings__hello"},
	})
}
```

也可以连接 stdio、SSE 或 Streamable HTTP 服务。下面以已安装、能从 `PATH` 启动的 `report-mcp-server` 为例，设置 30 秒的单次工具调用上限。将命令和工具名换成实际值，并把 `"github.com/QoderAI/qoder-agent-sdk-go/protocol"` 加入导入列表。

```go
timeoutMs := 30_000
return runQuery(ctx, "用报表工具生成项目摘要。", qoder.Options{
	Auth: qoder.QodercliAuth(),
	CWD:  &cwd,
	McpServers: map[string]qoder.McpServerConfig{
		"reports": qoder.McpStdioServerConfig{
			McpStdioServerConfig: protocol.McpStdioServerConfig{
				Command: "report-mcp-server",
				Timeout: &timeoutMs,
			},
		},
	},
	AllowedTools: []string{"mcp__reports__run_report"},
})
```

`QueryHandle.Mcp()` 用于管理当前查询的服务，`Daemon.Mcp()` 可在没有查询会话时管理 daemon 的服务。

## 钩子

通过 `Options.Hooks` 按事件注册 Go 回调。`PreToolUse` 可在工具执行前检查请求，`PostToolUse` 可记录结果，`UserPromptSubmit` 可记录或校验用户输入。下面注册一个 `PreToolUse` 回调，通过 `Matcher` 只匹配 `Bash`，并在执行前拒绝它。

```go
matcher := "^Bash$"
return runQuery(ctx, "阅读项目文档并总结安装步骤。", qoder.Options{
	Auth: qoder.QodercliAuth(),
	CWD:  &cwd,
	Hooks: map[qoder.HookEvent][]qoder.HookCallbackMatcher{
		"PreToolUse": {{
			Matcher: &matcher,
			Hooks: []qoder.HookCallback{
				func(ctx context.Context, _ qoder.HookInput, _ *string) (qoder.HookJSONOutput, error) {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					decision := qoder.HookPermissionDecision("deny")
					reason := "本次查询不允许执行 Shell 命令。"
					return qoder.SyncHookJSONOutput{
						HookSpecificOutput: qoder.PreToolUseHookSpecificOutput{
							PermissionDecision:       &decision,
							PermissionDecisionReason: &reason,
						},
					}, nil
				},
			},
		}},
	},
})
```

## 错误处理

- 处理 `Query` 的返回错误以及 `Next` 在读流时返回的错误。通过 `errors.Is(err, io.EOF)` 识别正常结束。
- 轮次失败也会作为消息交付。处理 `SDKResultError`，并检查 `SDKResultSuccess.IsError`。
- 用 `errors.As` 检查 `ProtocolVersionMismatchError`、`QoderCliInitializationError` 和认证环境变量错误。发现协议不兼容时，检查正在运行的 CLI 是否与 SDK 匹配。
- 用 `Close()` 释放查询资源。程序退出前关闭默认 daemon，或在所有绑定查询结束后停止显式 daemon。

快速开始已将消息中的轮次失败转换成 Go 错误。应用还可以检查结构化错误，向用户提示如何处理。把以下函数加到 `main.go` 末尾，并在 `main` 的错误分支中调用 `log.Fatal(explainQueryError(err))`。

```go
func explainQueryError(err error) error {
	var protocolErr *qoder.ProtocolVersionMismatchError
	var tokenErr *qoder.AuthAccessTokenEnvVarError
	var policyErr *qoder.ModelPolicyTimeoutError
	var abortErr *qoder.AbortError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("查询等待超时：%w", err)
	case errors.Is(err, context.Canceled), errors.As(err, &abortErr):
		return fmt.Errorf("查询已取消：%w", err)
	case errors.As(err, &tokenErr):
		return fmt.Errorf("请设置个人访问令牌环境变量 %s：%w", tokenErr.EnvVar, err)
	case errors.As(err, &protocolErr):
		return fmt.Errorf("请检查 Qoder CLI 与 Go SDK 的协议版本：%w", err)
	case errors.As(err, &policyErr):
		return fmt.Errorf("等待宿主模型策略超时：%w", err)
	default:
		return err
	}
}
```

## 许可证

版权所有 © 2026 Qoder。基于 [Apache License 2.0](LICENSE) 许可发布。
