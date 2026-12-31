# Ask Side Question Demo

English | [简体中文](README.zh-CN.md)

The first round of the main session remembers `violet archive 7319`, and the second round calls `hold_then_echo`, whose release is controlled by the host. While the tool is blocked, the host asks a question through `qoder.QuerySideQuestion.AskSideQuestion`, checks the `started` event of `control_request_progress`, and asserts that the real answer repeats the passphrase from the first round. The host then releases the tool and waits for the main turn to finish.

Sign in to the CLI on your machine first, then run from the root of the Go SDK repository.

```bash
QODERCLI_PATH=/absolute/path/to/qodercli go run ./examples/ask-side-question-demo
```

The PowerShell command is as follows.

```powershell
$env:QODERCLI_PATH = 'C:\path\to\qodercli.exe'
go run ./examples/ask-side-question-demo
```

`QODERCLI_PATH` also accepts `.js`, `.cjs`, and `.mjs` entry points and requires `node` in `PATH`. When the path is omitted, the Go SDK locates the CLI. Initialization must advertise `side_question_v1`. `QODER_E2E_MODEL` defaults to `performance` and can be set to a model supported by the local CLI account.
