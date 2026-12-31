# Qoder Agent SDK for Go

English | [简体中文](README.zh-CN.md)

Call Qoder Agent from Go applications, read streaming messages, and let your application manage tools, permissions, working directories, MCP servers, and sessions. The module path is `github.com/QoderAI/qoder-agent-sdk-go/cn`, and the root package is `qoder`. Protocol types live in `github.com/QoderAI/qoder-agent-sdk-go/cn/protocol`.

## Installation

- Install Go 1.26.0 or later. This repository specifies a Go 1.26.12 toolchain in `go.mod`, which you can use for your first integration.
- On the first local query, the SDK loads or automatically installs the default native CLI from the cache. If you specify a local CLI, the SDK prefers that program and negotiates protocol and capabilities after startup.

### Install from the module repository

The SDK is distributed through public Go module proxies and needs no additional Git credentials. If your application has no `go.mod` yet, run `go mod init example.com/qoder-go-demo` from the application directory.

Choose the Go module for your brand; the root package name is `qoder` in both cases.

| Brand | Module |
| --- | --- |
| Global | `github.com/QoderAI/qoder-agent-sdk-go` |
| CN | `github.com/QoderAI/qoder-agent-sdk-go/cn` |

```bash
go get github.com/QoderAI/qoder-agent-sdk-go/cn
```

Import the chosen module in your application and call the SDK through the `qoder` package. Append `@version` to the `go get` command to pin a release tag.

### Use local source

When developing the SDK or validating an unreleased commit, check out the SDK and create an example application in the same parent directory. The checked-out version should use the module path above.

```bash
git clone https://github.com/QoderAI/qoder-agent-sdk-go.git
mkdir qoder-go-demo
cd qoder-go-demo
go mod init qoder-go-demo
go mod edit -require=github.com/QoderAI/qoder-agent-sdk-go/cn@v0.0.0
go mod edit -replace=github.com/QoderAI/qoder-agent-sdk-go/cn=../qoder-agent-sdk-go
```

Existing Go projects can run the last two commands from their module root.

## Runtime behavior

A regular local `qoder.Query` calls Qoder CLI through a process-level daemon. The first query starts the daemon on demand; later queries share the ready instance and open their own sessions. Call `qoder.ShutdownDaemon()` before the application exits to wait for the default instance to stop.

When no CLI is specified, the SDK prefers the managed cache for the pinned version. If the cache is missing, it downloads, installs, and verifies the SHA-256. For platforms not covered by the locked table, the SDK looks in the brand's local installation directory and in `PATH`. For platforms covered by the locked table, an installation failure returns a specific error.

### Preinstall for CI or offline deployments

Run the preinstall command from your application module directory to use the SDK version and locked table your application depends on. When `--target` is omitted, the host platform is used. CN applications use the module path with `/cn` and set `QODERCN_RUNTIME_CACHE_DIR`.

```bash
go run github.com/QoderAI/qoder-agent-sdk-go/cn/cmd/qoder-runtime-install \
  --target linux-x64 --cache-dir ./runtime-cache
export QODER_RUNTIME_CACHE_DIR="$(pwd)/runtime-cache"
export QODER_SKIP_DOWNLOAD=1
```

You can also supply the ZIP or tar.gz specified by the locked table with `--local-archive`. The cache directory must be on a local filesystem that allows execution. When shipping in a container image, copy the directory together with its install marker into the runtime environment.

To use an internal mirror, set `QODER_CLI_MIRROR` to an HTTPS base URL and place the original artifacts under `releases/<CLI version>/<artifact filename>` at that address. The SDK still verifies SHA-256 against the same locked table.

Each `qoder.StartDaemon` call explicitly starts a daemon and waits for the handshake. The most recently started instance becomes the default instance. Applications can bind queries to a specific instance through `Options.Daemon` and manage its lifetime through the instance's `Stop()`. Once bound, process-level configuration such as authentication, CLI path, and proxy comes from `StartDaemonOptions`, while the query's working directory and tool permissions come from `Options`.

The default transport starts the CLI as a separate process. If the installed command is `qoder`, specify it explicitly in the terminal running the Go program.

```bash
export QODERCLI_PATH="$(command -v qoder)"
```

On Windows PowerShell, use the following command.

```powershell
$env:QODERCLI_PATH = (Get-Command qoder -CommandType Application).Source
```

You can also pass an absolute path to `StartDaemonOptions.PathToQoderCLIExecutable`. When the default daemon starts implicitly, the corresponding field is `Options.PathToQoderCLIExecutable`. For the Worker mode, point `LaunchMode` in `StartDaemonOptions` to `"worker"`, specify the runtime entry with `PathToQoderWorkerRuntime`, and prepare Node.js. A ready default daemon keeps the transport and process-level configuration from startup.

## Authentication

On first use on a local machine, run `qoder` in a terminal and sign in as prompted, then run the examples under the same user. `qoder.QodercliAuth()` reuses the existing local CLI sign-in state. [CLI sign-in and authentication](https://docs.qoder.com/zh/cli/authentication)

| Scenario | Go SDK configuration | Credential source |
| --- | --- | --- |
| Local development | `qoder.QodercliAuth()` | CLI sign-in state of the current user |
| Run automation with personal permissions | `qoder.AccessTokenFromEnv(nil)` | `QODER_PERSONAL_ACCESS_TOKEN` |
| Use an organization service account | `qoder.ServiceAccountFromEnv(nil)` | `QODER_SERVICE_ACCOUNT_KEY` |

When `Query` starts the daemon on demand, put the authentication configuration in `Options.Auth`. When starting a daemon explicitly, set `StartDaemonOptions.Auth`, bind the instance through `Options.Daemon`, and inherit the authentication. Personal access tokens can be created on the integrations page of your Qoder account and supplied by the host through environment variables or a secret manager. [Personal access tokens](https://qoder.com/account/integrations)

## Quick start

Create `main.go` in the example application directory. The program asks a question about the current directory, reads messages one by one, and prints the query result.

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

	"github.com/QoderAI/qoder-agent-sdk-go/cn"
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

	return runQuery(ctx, "Summarize the code in the current directory in three sentences.", qoder.Options{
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
				return sessionID, fmt.Errorf("query failed: %s", result.Result)
			}
			sessionID = result.SessionID
			fmt.Println(result.Result)
		case *qoder.SDKResultError:
			return sessionID, fmt.Errorf("query failed (%s): %v", result.Subtype, result.Errors)
		}
	}
}
```

After saving, run the following commands in the example application directory.

```bash
go mod tidy
go run .
```

## Basic usage

`qoder.Query(ctx, params)` returns a `QueryHandle`. The `ctx` passed at creation controls the whole query, and the `ctx` passed to `Next(ctx)` bounds a single read. After `io.EOF`, call `Close()` to clean up the session. `SDKAssistantMessage.Message.Content` contains the complete assistant content blocks; blocks with `Type == "text"` and `Text != nil` can be displayed directly. To update the UI incrementally, enable `Options.IncludePartialMessages` and handle `SDKPartialAssistantMessage`.

When your application wants to start and reuse a daemon explicitly, add the function below to the quick start `main.go` and replace the `run(ctx)` call in `main` with `runWithDaemon(ctx, "Always answer in English and cite file paths relative to the working directory.", 5)`. Both `Query` calls share one daemon, create separate sessions, and apply the same system prompt and the 5-turn limit.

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
	if err := runQuery(ctx, "What are the main files in the current directory?", options); err != nil {
		return err
	}
	return runQuery(ctx, "Which file should I start reading to understand the code in this directory?", options)
}
```

`SystemPrompt` and `MaxTurns` are both passed when creating a query. `qoder.TextSystemPrompt` converts a string into the system prompt type the SDK accepts, and `MaxTurns` takes an `int` pointer. The context passed to `StartDaemon` only bounds startup; call `d.Stop()` after all bound queries finish. You can also call management APIs such as `ListSessions`, `GetModels`, `AccountInfo`, and `Mcp()` directly on `d`.

## Business attribution

Integrators can configure the host's `Product` and optional `Version` in `StartDaemonOptions.Business`, then set `Type` or `ModelKey` for each query through `Options.Business`. The values are assigned by the integrator. Model selection uses `Options.Model`. Business attribution requires the CLI to advertise the corresponding daemon capability.

## Code security

Starting here, the examples build on the `main.go` from Quick start. Code blocks that show only a call can replace the final `return runQuery(...)` in `run` while keeping the existing working directory lookup and daemon cleanup. Code blocks that define functions or types can be appended to the file and invoked as described.

`Options.SecurityScan` enables the static check after edits `L1StaticCheck`, the lightweight repository scan `L2LightweightScan`, and the deep scan `L3DeepScan`. The example below enables the first two. Switches are boolean pointers; omitted switches are off by default.

```go
enabled := true
return runQuery(ctx, "Inspect the current repository and list the code security issues that should be fixed first.", qoder.Options{
	Auth: qoder.QodercliAuth(),
	CWD:  &cwd,
	SecurityScan: &qoder.SecurityScanOptions{
		L1StaticCheck:     &enabled,
		L2LightweightScan: &enabled,
	},
})
```

## Tools and permissions

Tools in `AllowedTools` are approved automatically, while other tools are handled according to `PermissionMode` and `CanUseTool`. `DisallowedTools` disables the specified tools. The example below automatically approves read, list, and search operations and explicitly disables Shell.

```go
return runQuery(ctx, "Read the README and summarize the purpose of the project.", qoder.Options{
	Auth:            qoder.QodercliAuth(),
	CWD:             &cwd,
	AllowedTools:    []string{"Read", "Glob", "Grep"},
	DisallowedTools: []string{"Bash"},
})
```

When the host must make the permission decision, provide a `CanUseTool` callback. The example below selects the available built-in tool set with `Tools` and only allows `Read` when the callback receives a permission request. The callback's context controls this permission request.

```go
mode := qoder.PermissionMode("default")
return runQuery(ctx, "Read the README and list the main features of the project.", qoder.Options{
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
		return qoder.DenyPermissionResult{Message: "This task only authorizes reading files."}, nil
	},
})
```

## Plan mode

Point `Options.PlanMode` to `true` to enable plan mode before the first user message is processed. Plan mode has its own state; `Options.PermissionMode` still governs tool permissions.

```go
enabled := true
mode := qoder.PermissionMode("default")
return runQuery(ctx, "First draft a plan for new unit tests and list the scenarios to cover.", qoder.Options{
	Auth:           qoder.QodercliAuth(),
	CWD:            &cwd,
	PermissionMode: &mode,
	PlanMode:       &enabled,
})
```

In an interactive UI, keep the handle `q` returned by `qoder.Query`. For example, after the user approves the plan, call `setPlanMode(ctx, q, false)` before sending the next message. These operations require the CLI to advertise `plan_mode_v1`.

```go
func setPlanMode(ctx context.Context, q qoder.QueryHandle, active bool) error {
	plan, ok := q.(qoder.QueryPlanMode)
	if !ok {
		return errors.New("this query does not support plan mode")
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

## Working directory

`Options.CWD` sets the project directory of the query, and `Options.AdditionalDirectories` adds other directories. Add `"path/filepath"` to the import list of `main.go` and change `my-project` below to a project path relative to the current directory.

```go
projectDir := filepath.Join(cwd, "my-project")
return runQuery(ctx, "Analyze the directory structure of this project.", qoder.Options{
	Auth: qoder.QodercliAuth(),
	CWD:  &projectDir,
})
```

## Interactive sessions

Single-turn requests use `qoder.TextPrompt`. Multi-turn sessions can pass an input stream implementing `qoder.UserMessages` through `qoder.StreamPrompt`. The example below sends two messages to the same query. Add `"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"` to the import list, append the code below to the file, and call `return runConversation(ctx, cwd)` at the end of `run`.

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
	input <- "Summarize the main modules of the current project."
	input <- "Then list the entry file of each module."
	close(input)

	_, err := runPrompt(ctx, qoder.StreamPrompt{Messages: chatInput(input)}, qoder.Options{
		Auth: qoder.QodercliAuth(),
		CWD:  &cwd,
	})
	return err
}
```

In a chat UI, write a message to the channel after the user submits and close the channel when input ends. Keep calling `QueryHandle.Next` to read multi-turn output; each `result` marks the end of one turn. While running, you can submit extra input with `StreamInput` and stop the current reply with `Interrupt(ctx)` while keeping the session. To cancel a queued async message, assign it a session-unique `UUID` and call `CancelAsyncMessage(ctx, uuid)`.

Opening or resuming a session waits up to 120 seconds by default; adjust it with `Options.SessionOpenTimeoutMs` in milliseconds. Protocol initialization is timed separately.

## External session storage

Queries save sessions locally by default. With `Options.SessionStore` configured, the SDK mirrors the records already written by the CLI into the host store. The example below runs two queries with the same in-memory store and resumes the conversation with the session ID returned by the first query. Call `return runWithSessionStore(ctx, cwd)` at the end of `run`.

```go
func runWithSessionStore(ctx context.Context, cwd string) error {
	options := qoder.Options{
		Auth:         qoder.QodercliAuth(),
		CWD:          &cwd,
		SessionStore: &qoder.InMemorySessionStore{},
	}
	sessionID, err := runPrompt(ctx, qoder.TextPrompt("Summarize the main modules of this project."), options)
	if err != nil {
		return err
	}
	if sessionID == "" {
		return errors.New("query did not return a session ID")
	}

	options.Resume = &sessionID
	return runQuery(ctx, "Based on the previous summary, recommend a reading order.", options)
}
```

Data in `InMemorySessionStore` disappears when the application process exits. For one-off queries, point `Options.PersistSession` to `false`; this setting is mutually exclusive with `SessionStore`.

The host can also provide a complete snapshot of session artifacts with `Options.ResolveSessionArtifacts`. For example, if the application has already generated `outputs/report.pdf`, register the callback below in the query options. Add `"path/filepath"` to the import list when using this example. Returning an empty slice clears the snapshot, and returning an error keeps the CLI snapshot.

```go
return runQuery(ctx, "Summarize the deliverables of this session.", qoder.Options{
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

### Production storage

Implement `SessionStore.Append` and `SessionStore.Load` with host-managed shared storage. Isolate data by session key on write and preserve append order on read. To list or delete sessions or read subagent records, implement the corresponding optional interfaces. The example below imports an existing local session into the `store` provided by the host. After a successful import, later queries can resume the session with the same `store` and `sessionID`.

```go
func importLocalSession(ctx context.Context, cwd, sessionID string, store qoder.SessionStore) error {
	return qoder.ImportSessionToStore(ctx, sessionID, store, &qoder.ImportSessionToStoreOptions{
		Dir: &cwd,
	})
}
```

## Custom tools

`qoder.Tool` binds a tool declaration to a Go handler, and `qoder.CreateSdkMcpServer` registers tools as an in-process MCP server. Add `"github.com/modelcontextprotocol/go-sdk/mcp"` to the import list, append the function below, and call `return runWithGreetingTool(ctx, cwd)` at the end of `run`. At runtime, the `greetings` part of the tool name comes from the key in `Options.McpServers`.

```go
func runWithGreetingTool(ctx context.Context, cwd string) error {
	hello, err := qoder.Tool(&mcp.Tool{
		Name:        "hello",
		Description: "Return the welcome message of the application.",
		InputSchema: map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "Hello, welcome to Qoder!"}},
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

	return runQuery(ctx, "Call the hello tool and tell me the welcome message of the application.", qoder.Options{
		Auth:         qoder.QodercliAuth(),
		CWD:          &cwd,
		McpServers:   map[string]qoder.McpServerConfig{"greetings": server},
		AllowedTools: []string{"mcp__greetings__hello"},
	})
}
```

You can also connect to stdio, SSE, or Streamable HTTP servers. The example below uses an installed `report-mcp-server` that can be started from `PATH` and sets a 30-second timeout per tool call. Replace the command and tool name with real values and add `"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"` to the import list.

```go
timeoutMs := 30_000
return runQuery(ctx, "Use the report tool to generate a project summary.", qoder.Options{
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

`QueryHandle.Mcp()` manages servers for the current query, while `Daemon.Mcp()` manages daemon servers when there is no query session.

## Hooks

Register Go callbacks per event through `Options.Hooks`. `PreToolUse` can inspect a request before tool execution, `PostToolUse` can record results, and `UserPromptSubmit` can record or validate user input. The example below registers a `PreToolUse` callback that matches only `Bash` through `Matcher` and denies it before execution.

```go
matcher := "^Bash$"
return runQuery(ctx, "Read the project documentation and summarize the installation steps.", qoder.Options{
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
					reason := "This query does not allow running shell commands."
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

## Error handling

- Handle errors returned by `Query` and errors returned by `Next` while reading the stream. Use `errors.Is(err, io.EOF)` to detect normal completion.
- Turn failures are also delivered as messages. Handle `SDKResultError` and check `SDKResultSuccess.IsError`.
- Use `errors.As` to inspect `ProtocolVersionMismatchError`, `QoderCliInitializationError`, and authentication environment variable errors. When you see protocol incompatibility, check whether the running CLI matches the SDK.
- Use `Close()` to release query resources. Before the program exits, shut down the default daemon, or stop explicit daemons after all bound queries finish.

The quick start already converts turn failures in messages into Go errors. Applications can also inspect structured errors and tell users how to proceed. Append the function below to `main.go` and call `log.Fatal(explainQueryError(err))` in the error branch of `main`.

```go
func explainQueryError(err error) error {
	var protocolErr *qoder.ProtocolVersionMismatchError
	var tokenErr *qoder.AuthAccessTokenEnvVarError
	var policyErr *qoder.ModelPolicyTimeoutError
	var abortErr *qoder.AbortError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("query timed out: %w", err)
	case errors.Is(err, context.Canceled), errors.As(err, &abortErr):
		return fmt.Errorf("query canceled: %w", err)
	case errors.As(err, &tokenErr):
		return fmt.Errorf("set the personal access token environment variable %s: %w", tokenErr.EnvVar, err)
	case errors.As(err, &protocolErr):
		return fmt.Errorf("check the protocol versions of Qoder CLI and the Go SDK: %w", err)
	case errors.As(err, &policyErr):
		return fmt.Errorf("timed out waiting for the host model policy: %w", err)
	default:
		return err
	}
}
```

## License

Copyright © 2026 Qoder. Licensed under the [Apache License, Version 2.0](LICENSE).
