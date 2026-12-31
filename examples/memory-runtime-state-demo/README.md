# Memory Runtime State Demo

English | [简体中文](README.zh-CN.md)

This demo calls the Go SDK `qoder.Query` directly and covers the following scenarios.

1. `qoder.DisabledMemoryOptions{}` sends no SDK Memory configuration to the CLI.
2. `qoder.NativeMemoryOptions{}` registers USER + PROJECT Root by default.
3. `qoder.NativeMemoryOptions{UserScope: &disabled}` registers only PROJECT Root, where `disabled` is `false`.
4. `qoder.NativeMemoryOptions{ProjectScope: &disabled}` registers only USER Root.
5. In all three Native cases, generation, TurnComplete, and consumption are enabled by default.
6. Native consumption results are returned through `NativeMemoryConsumptionOptions.OnResult`.
7. When Native disables both `ProjectScope` and `UserScope`, the SDK suggests using `DisabledMemoryOptions{}` to turn memory off entirely.

Build the CLI you want to verify first, then run from the root of the Go SDK repository.

```bash
QODERCLI_PATH=/path/to/qodercli/packages/cli/dist/index.js \
  go run ./examples/memory-runtime-state-demo
```

The PowerShell command is as follows.

```powershell
$env:QODERCLI_PATH = 'C:\path\to\qodercli\packages\cli\dist\index.js'
go run ./examples/memory-runtime-state-demo
```

`QODERCLI_PATH` can point to a CLI binary or a local JavaScript entry. When using a JavaScript entry, put Node.js in `PATH`. The default path is `../qodercli/packages/cli/dist/index.js`.

The demo starts the real CLI, reads the initialization protocol, and asserts the native Memory consumption results. An empty input stream sends no model requests. The default Workspace path is as follows.

```text
~/.qoder-test/memory-runtime-states/workspace
```

The SDK initialization protocol does not currently return Dream state. `npm run demo:auto-memory:states` in the CLI repository verifies that Dream is forced off.

The `daemon.initialize` handshake was verified against a local `bundle/qodercli.js` built from CLI `v1.1.107` source. That build reports itself as `1.0.0`, has daemon protocol version `2`, and advertises `multi_session_v2` and `daemon_queries_v1`. Session initialization still requires CLI sign-in state.
