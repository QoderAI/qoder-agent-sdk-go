# SessionStore reference adapters

English | [简体中文](README.zh-CN.md)

Pass a Redis or PostgreSQL adapter to `qoder.Query` in `qoder.Options.SessionStore`.
The examples use their own Go module so the database clients stay out of the SDK
module. The module uses a local `replace` directive to build against this SDK
checkout. To use the adapters in an application, copy the desired `src` package
and add its client dependency to the application module.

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

Run `go build ./...` and `go test ./...` from `examples/session-stores` to build
both demos and test the adapters. The live tests use the corresponding URL
environment variable to opt in. Each demo uses a local Qoder CLI with existing
credentials. It creates a session, resumes it through the same adapter, and
checks that the response contains a random marker from the first turn.

## Redis

From `examples/session-stores`, test with an in-process Redis test server or
run the same conformance checks against Redis 7.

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

Create the adapter with `NewRedisSessionStore` and a caller-owned `go-redis`
client. Set the client's `ContextTimeoutEnabled` option to apply request
deadlines to Redis I/O. The demo accepts `QODER_SESSION_STORE_REDIS_PREFIX` to
select a namespace. The Go adapter uses separate Redis key prefixes for
transcripts and indexes and escapes key components. Use its own namespace when
running beside the TypeScript adapter.

## PostgreSQL

Run these commands from `examples/session-stores`.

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

Create the adapter with `NewPostgresSessionStore` and a caller-owned `pgxpool`
pool. Call `EnsureSchema(ctx)` during startup to create the entry table and its
covering index. `TableName` accepts SQL identifiers of up to 55 ASCII characters
matching `[A-Za-z_][A-Za-z0-9_]*`. The demo accepts
`QODER_SESSION_STORE_POSTGRES_TABLE`. The live test creates and drops its own
tables, so its pool user needs those permissions.

## Validating another adapter

The shared harness runs 13 checks covering append/load order, project and
subpath isolation, listings, and deletion.

```go
func TestMySessionStore(t *testing.T) {
    shared.RunSessionStoreConformance(t, func(t *testing.T) qoder.SessionStore {
        return newTestStore(t)
    })
}
```

Import `github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/shared` for the harness, or copy
it alongside your tests. The factory receives a separate `*testing.T` for each
case. Return a fresh store using a unique Redis prefix or PostgreSQL table and
register cleanup with `t.Cleanup`.
