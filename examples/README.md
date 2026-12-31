# Examples

English | [简体中文](README.zh-CN.md)

These examples correspond to the `examples/` directory of the pinned TypeScript SDK version. For the basics of queries, permissions, MCP, and session storage, see the [Go SDK README](../README.md).

| Directory | Purpose |
| --- | --- |
| [interactive-chat-demo/](interactive-chat-demo/) | Interactive multi-turn chat with streaming output and tool approval. |
| [list-models-demo/](list-models-demo/) | Show available models, the default model, and their sources in the CLI. |
| [service-account-token-demo/](service-account-token-demo/) | Exchange a service account token in the host and verify the model catalog, reasoning, and queue recovery. |
| [usage-info-demo/](usage-info-demo/) | Show account quota and session credits. |
| [steer-control-demo/](steer-control-demo/) | Verify priority, steering, interruption, and queue cancellation in native CLI input and SDK streaming input. |
| [inprocess-mcp-demo/](inprocess-mcp-demo/) | Register in-process weather and temperature conversion tools. |
| [memory-runtime-state-demo/](memory-runtime-state-demo/) | Verify native CLI Memory configuration, scopes, and consumption results. |
| [byok-validation-demo/](byok-validation-demo/) | List BYOK providers and validate models and keys. |
| [image-input-demo/](image-input-demo/) | Send a local image or an HTTP(S) image URL as a content block. |
| [session-stores/redis/](session-stores/redis/) | Reference Redis `SessionStore` implementation. |
| [session-stores/postgres/](session-stores/postgres/) | Reference PostgreSQL `SessionStore` implementation. |
| [quick-start-demo/](quick-start-demo/) | Run a single query, edit an example README in a temporary directory, and verify the result. |
| [ask-side-question-demo/](ask-side-question-demo/) | Ask a side question while a main-session tool is running and verify the two requests are independent. |
| [mcp-oauth-demo/](mcp-oauth-demo/) | Walk through host-driven MCP OAuth with a mock CLI. |
| [model-policy-demo/](model-policy-demo/) | Use `ResolveModel` to select a runtime-available model per request. |
| [rewind-edit-session-demo/](rewind-edit-session-demo/) | Rewind files and the session, then verify replacement input and restored history. |
| [rewind-edit-web-demo/](rewind-edit-web-demo/) | View, preview, and rewind sessions in a local web page. |
| [skill-demo/](skill-demo/) | Walk through single-turn, multi-turn, in-process tools, permission callbacks, and session resume. |

## Prerequisites

Run from the root of the Go SDK repository. The toolchain version follows [go.mod](../go.mod).

```bash
go mod download
go build ./examples/...
```

Examples that use the real runtime need a working Qoder CLI. Run `qoder` to sign in, then run the example in the same terminal. When using a local build, specify the path explicitly.

```bash
export QODERCLI_PATH=/absolute/path/to/qodercli
"$QODERCLI_PATH" --version
```

```powershell
$env:QODERCLI_PATH = (Get-Command qodercli -CommandType Application).Source
& $env:QODERCLI_PATH --version
```

## Running

Run the following commands from the repository root. Most examples reuse the CLI sign-in; the service account and database examples read credentials as described in their own READMEs.

```bash
go run ./examples/quick-start-demo
go run ./examples/list-models-demo
go run ./examples/usage-info-demo
go run ./examples/steer-control-demo
go run ./examples/inprocess-mcp-demo
go run ./examples/memory-runtime-state-demo
go run ./examples/byok-validation-demo
go run ./examples/image-input-demo
go run ./examples/image-input-demo ./picture.png "Describe this image in one sentence."
go run ./examples/image-input-demo https://example.com/image.png "What is in the image?"
go run ./examples/ask-side-question-demo
go run ./examples/mcp-oauth-demo
go run ./examples/model-policy-demo
go run ./examples/rewind-edit-session-demo
go run ./examples/rewind-edit-web-demo
go run ./examples/skill-demo all
```

Interactive examples ask for tool permissions by default. You can pre-approve a few tools or enable auto-approval for the whole interactive session.

```bash
go run ./examples/interactive-chat-demo
go run ./examples/interactive-chat-demo --allowed Read,Glob
go run ./examples/interactive-chat-demo --auto-approve
```

The interactive UI uses the message types currently exported by the Go SDK. The rate-limit notification display in the TypeScript example requires the Go SDK to provide the corresponding event.

`byok-validation-demo` reads `BYOK_PROVIDER`, `BYOK_MODEL`, `BYOK_API_KEY`, `BYOK_URL`, and `BYOK_STYLE`. When `BYOK_API_KEY` is not set, the example uses test values to demonstrate a failure result. For the rewind web page's port, working directory, and resume options, see [Rewind Edit Web Demo](rewind-edit-web-demo/README.md).

The service account example reads `QODER_SERVICE_ACCOUNT_KEY` or `QODERCN_SERVICE_ACCOUNT_KEY` from the environment. If both are set, choose one with `QODER_SA_DEMO_BRAND=global` or `cn`. You can also select the model with `QODER_SA_DEMO_MODEL`.

```bash
go run ./examples/service-account-token-demo

QODERCLI_PATH=/absolute/path/to/qodercli \
QODER_SA_DEMO_REQUIRE_QUEUE=1 \
QODER_SA_DEMO_ATTEMPTS=5 \
go run ./examples/service-account-token-demo
```

The queue verification requires the runtime and model to actually trigger capacity queuing. The example checks that this sequence of events appears in full.

```text
host SAT callback → model request enters the queue → queued → ready → assistant reply and success result
```

For database startup, adapter usage, and conformance tests, see [SessionStore reference adapters](session-stores/README.md).

Local verification commands use a mock CLI, in-process MCP, HTTP test servers, and temporary files. Before running end-to-end scenarios with the real CLI, prepare the CLI version, authentication, and services as described in each example.

```bash
go test ./examples/... ./tests
```

## Debug Mode

Interactive examples write SDK messages as NDJSON with `--debug`. Each line is one JSON message, and the program prints the log path at startup.

```bash
go run ./examples/interactive-chat-demo --debug

tail -f /path/to/chat.ndjson
jq . /path/to/chat.ndjson
```

Logs may contain session input, tool results, and paths. Review the content before sharing.
