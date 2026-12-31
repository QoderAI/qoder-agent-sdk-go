# Rewind Edit Web Demo

[English](README.md) | 简体中文

这个示例托管一个长生命周期的 Go SDK 查询，并通过 Server-Sent Events 在浏览器中渲染消息。

- 显示用户、助手、工具、系统、结果和回退事件。
- 重新打开会话时，跨 Compact 边界恢复可见历史。
- 将被回退的消息以暗色分支保留显示。
- 可编辑任意活跃的顶层用户输入。先预览回退影响，再应用回退，并以新的 UUID 提交编辑后的输入。

## 运行

在 Go SDK 仓库根目录执行，将 `QODERCLI_PATH` 指向兼容的本地 Qoder CLI，并通过 CLI 完成登录。CLI 必须公告 `session_rewind_v1`。默认情况下，示例还会使用文件检查点。

```bash
QODERCLI_PATH=/absolute/path/to/qodercli go run ./examples/rewind-edit-web-demo
```

打开 <http://127.0.0.1:4173>。示例使用 `yolo` 权限模式，并默认创建一个包含 `demo.txt` 的临时工作区。例如，发送一条要求 Qoder 覆盖 `demo.txt` 的提示词，等待其完成后，再编辑该提示词并预览回退会影响哪些文件和消息。

| 环境变量 | 用途 |
| --- | --- |
| `QODER_REWIND_WEB_CWD` | 使用已有的工作区。 |
| `QODER_REWIND_WEB_PORT` | 设置本地端口，默认为 `4173`。 |
| `QODER_REWIND_WEB_MODEL` | 设置模型，默认为 `lite`。 |
| `QODER_REWIND_WEB_SESSION_ID` | 从工作区重新打开已有的本地会话。 |
| `QODER_REWIND_WEB_SCOPE` | 设为 `conversation` 时只处理不带文件检查点的会话记录。默认值 `both` 同时回退会话和带检查点的文件。 |

## 测试

```bash
go test ./examples/rewind-edit-web-demo
```

测试使用受控的查询夹具验证 HTTP 和 SSE 行为。
