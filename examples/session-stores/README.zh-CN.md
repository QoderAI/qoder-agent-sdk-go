# SessionStore 参考适配器

[English](README.md) | 简体中文

将 Redis 或 PostgreSQL 适配器传入 `qoder.Query` 的 `qoder.Options.SessionStore`。
示例使用独立的 Go 模块，使数据库客户端不进入 SDK 模块。
该模块通过本地 `replace` 指令针对当前 SDK 检出构建。若要在应用中使用适配器，请复制所需的 `src` 包，并将对应的客户端依赖添加到应用模块中。

```text
{redis,postgres}/
  src/
  test/
  demo.go
shared/
  conformance.go
go.mod
go.sum
```

在 `examples/session-stores` 下运行 `go build ./...` 和 `go test ./...` 以构建两个示例并测试适配器。Live 测试通过对应的 URL 环境变量选择启用。每个示例使用已登录凭据的本地 Qoder CLI，创建会话，通过同一适配器恢复会话，并检查回复中包含第一轮生成的随机标记。

## Redis

在 `examples/session-stores` 下，使用进程内 Redis 测试服务器测试，或针对 Redis 7 运行相同的兼容性检查。

```bash
go test ./redis/...

# Start Redis in a separate terminal.
docker run --rm --name qoder-session-redis -p 127.0.0.1:6379:6379 redis:7-alpine

QODER_SESSION_STORE_REDIS_URL=redis://127.0.0.1:6379 \
  go test -count=1 -run LiveConformance ./redis/test

QODERCLI_PATH=/absolute/path/to/qodercli \
QODER_SESSION_STORE_REDIS_URL=redis://127.0.0.1:6379 \
  go run ./redis
```

使用 `NewRedisSessionStore` 和由调用方持有的 `go-redis` 客户端创建适配器。设置客户端的 `ContextTimeoutEnabled` 选项，使请求期限作用于 Redis I/O。示例接受 `QODER_SESSION_STORE_REDIS_PREFIX` 来选择命名空间。Go 适配器对会话记录和索引使用不同的 Redis 键前缀，并转义键的组成部分。与 TypeScript 适配器并排运行时，请使用独立的命名空间。

## PostgreSQL

在 `examples/session-stores` 下运行以下命令。

```bash
go test ./postgres/...

# Start PostgreSQL in a separate terminal.
docker run --rm --name qoder-session-postgres \
  -e POSTGRES_USER=qoder \
  -e POSTGRES_PASSWORD=qoder \
  -e POSTGRES_DB=qoder_session_store \
  -p 127.0.0.1:5432:5432 \
  postgres:17-alpine

QODER_SESSION_STORE_POSTGRES_URL=postgresql://qoder:qoder@127.0.0.1:5432/qoder_session_store \
  go test -count=1 -run LiveConformance ./postgres/test

QODERCLI_PATH=/absolute/path/to/qodercli \
QODER_SESSION_STORE_POSTGRES_URL=postgresql://qoder:qoder@127.0.0.1:5432/qoder_session_store \
  go run ./postgres
```

使用 `NewPostgresSessionStore` 和由调用方持有的 `pgxpool` 连接池创建适配器。启动时调用 `EnsureSchema(ctx)` 创建条目表及其覆盖索引。`TableName` 接受最多 55 个 ASCII 字符、匹配 `[A-Za-z_][A-Za-z0-9_]*` 的 SQL 标识符。示例接受 `QODER_SESSION_STORE_POSTGRES_TABLE`。Live 测试会自行创建和删除表，因此其连接池用户需要相应的权限。

## 验证其他适配器

共享测试夹具运行 13 项检查，覆盖追加/读取顺序、项目与子路径隔离、列表和删除。

```go
func TestMySessionStore(t *testing.T) {
    shared.RunSessionStoreConformance(t, func(t *testing.T) qoder.SessionStore {
        return newTestStore(t)
    })
}
```

导入 `github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/shared` 以使用该夹具，或将其复制到测试目录旁。工厂函数为每个用例接收独立的 `*testing.T`。请返回使用唯一 Redis 前缀或 PostgreSQL 表的新存储，并通过 `t.Cleanup` 注册清理。
