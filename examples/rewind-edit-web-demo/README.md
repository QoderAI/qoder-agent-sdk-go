# Rewind Edit Web Demo

English | [简体中文](README.zh-CN.md)

This example hosts a long-lived Go SDK query and renders its messages in the
browser over Server-Sent Events.

- Displays user, assistant, tool, system, result, and rewind events.
- Restores visible history across Compact boundaries when reopening a session.
- Keeps rewound messages visible as a dimmed branch.
- Lets you edit any active top-level user input. Preview the rewind before
  applying it, then submit the edited input with a new UUID.

## Run

From the Go SDK repository root, point `QODERCLI_PATH` at a compatible local
Qoder CLI and sign in through the CLI. The CLI must advertise
`session_rewind_v1`. By default the demo also uses file checkpoints.

```bash
QODERCLI_PATH=/absolute/path/to/qodercli go run ./examples/rewind-edit-web-demo
```

Open <http://127.0.0.1:4173>. The demo uses `yolo` permission mode and creates
a temporary workspace with `demo.txt` by default. For example, send a prompt
asking Qoder to overwrite `demo.txt`, wait for it to finish, then edit that
prompt and preview which files and messages the rewind would affect.

| Environment variable | Purpose |
| --- | --- |
| `QODER_REWIND_WEB_CWD` | Use an existing workspace. |
| `QODER_REWIND_WEB_PORT` | Set the local port. The default is `4173`. |
| `QODER_REWIND_WEB_MODEL` | Set the model. The default is `lite`. |
| `QODER_REWIND_WEB_SESSION_ID` | Reopen an existing local session from the workspace. |
| `QODER_REWIND_WEB_SCOPE` | Use `conversation` for transcripts without file checkpoints. The default `both` rewinds the conversation and checkpointed files. |

## Test

```bash
go test ./examples/rewind-edit-web-demo
```

The tests use a controlled query fixture to verify the HTTP and SSE behavior.
