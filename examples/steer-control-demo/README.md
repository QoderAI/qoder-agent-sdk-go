# Steer Control Demo

English | [简体中文](README.zh-CN.md)

This example starts the real qodercli and verifies native streaming input and SDK session control.

| `--scenario` | What it verifies |
| --- | --- |
| `headless-stdin` | After the process starts, write one NDJSON user message to stdin and receive a model result. |
| `headless-priority` | The native CLI receives `priority: "now"` and interrupts a turn that is running Bash. |
| `should-query` | The SDK writes context with `ShouldQuery: false`; the first result has 0 turns, and the next model request can repeat that context. |
| `steer` | `StreamInput` submits `Priority: "now"`, interrupts a turn waiting on an MCP tool, and then runs the new instruction. |
| `cancel` | `Interrupt` returns ordered pending UUIDs. `CancelAsyncMessage` removes one of those messages, and only the remaining message runs its tool. |

Sign in to the CLI first. Run all scenarios from the root of the Go SDK repository.

```bash
QODERCLI_PATH=/absolute/path/to/qodercli go run ./examples/steer-control-demo
```

The following PowerShell command runs a single scenario.

```powershell
$env:QODERCLI_PATH = 'C:\path\to\qodercli.exe'
go run ./examples/steer-control-demo --scenario cancel --verbose
```

`--verbose` prints the full messages received. `QODERCLI_PATH` can point to the native CLI or a local JavaScript entry. The two native scenarios require an explicit path. JavaScript entries and `headless-priority` use Node.js from `PATH`. `QODER_E2E_MODEL` defaults to `performance` and can be set to a model supported by the local CLI account. The `cancel` scenario requires initialization to advertise `interrupt_receipt_v1`.
