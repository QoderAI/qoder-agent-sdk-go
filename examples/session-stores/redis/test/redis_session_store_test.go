package redis_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	redis "github.com/redis/go-redis/v9"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
	store "github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/redis/src"
	"github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/shared"
)

// -------------------------------------------------------------------------
// TS 适配层: redis/test/RedisSessionStore.test.ts  makeMockRedis
// -------------------------------------------------------------------------
// 使用进程内 Redis 测试服务，覆盖实际客户端命令及事务。
func makeMockRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return server, client
}

func TestRedisSessionStoreConformance(t *testing.T) {
	shared.RunSessionStoreConformance(t, func(t *testing.T) qoder.SessionStore {
		_, client := makeMockRedis(t)
		return store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: client, Prefix: "test"})
	})
}

func TestRedisSessionStoreSubpathOnly(t *testing.T) {
	_, client := makeMockRedis(t)
	sessionStore := store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: client, Prefix: "test"})
	ctx := context.Background()
	subpath := "subagents/worker"
	key := qoder.SessionKey{
		ProjectKey: "project",
		SessionID:  "session",
		Subpath:    &subpath,
	}
	if err := sessionStore.Append(ctx, key, []qoder.SessionStoreEntry{{Type: "assistant"}}); err != nil {
		t.Fatal(err)
	}
	sessions, err := sessionStore.ListSessions(ctx, key.ProjectKey)
	if err != nil || len(sessions) != 0 {
		t.Fatalf("ListSessions = %v, %v, want empty", sessions, err)
	}
	subpaths, err := sessionStore.ListSubkeys(ctx, qoder.SessionMainKey{ProjectKey: key.ProjectKey, SessionID: key.SessionID})
	if err != nil || !slices.Equal(subpaths, []string{subpath}) {
		t.Fatalf("ListSubkeys = %v, %v, want [%s]", subpaths, err, subpath)
	}
}

func TestRedisSessionStoreSkipsMalformedJSON(t *testing.T) {
	server, client := makeMockRedis(t)
	if _, err := server.RPush("test:entries:project:session", `{"type":"user"}`, "{broken"); err != nil {
		t.Fatal(err)
	}
	sessionStore := store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: client, Prefix: "test"})
	key := qoder.SessionKey{ProjectKey: "project", SessionID: "session"}
	entries, err := sessionStore.Load(context.Background(), key)
	if err != nil || !reflect.DeepEqual(entries, []qoder.SessionStoreEntry{{Type: "user"}}) {
		t.Fatalf("Load = %v, %v, want a user entry", entries, err)
	}
}

func TestRedisSessionStoreNormalizesPrefix(t *testing.T) {
	for _, prefix := range []string{"", "prefix", "prefix:", "prefix:::"} {
		t.Run(prefix, func(t *testing.T) {
			server, client := makeMockRedis(t)
			sessionStore := store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: client, Prefix: prefix})
			key := qoder.SessionKey{ProjectKey: "project", SessionID: "session"}
			if err := sessionStore.Append(context.Background(), key, []qoder.SessionStoreEntry{{Type: "user"}}); err != nil {
				t.Fatal(err)
			}
			for _, redisKey := range server.Keys() {
				if strings.HasPrefix(redisKey, ":") || strings.Contains(redisKey, "::") {
					t.Errorf("malformed Redis key %q", redisKey)
				}
			}
		})
	}
}

func TestRedisSessionStoreKeepsOpaqueKeysDistinct(t *testing.T) {
	_, client := makeMockRedis(t)
	sessionStore := store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: client, Prefix: "test"})
	ctx := context.Background()
	empty, reserved := "", "__subkeys"
	keys := []qoder.SessionKey{
		{ProjectKey: "a:b", SessionID: "c"},
		{ProjectKey: "a", SessionID: "b:c"},
		{
			ProjectKey: "a:b",
			SessionID:  "c",
			Subpath:    &empty,
		},
		{
			ProjectKey: "a:b",
			SessionID:  "c",
			Subpath:    &reserved,
		},
		{ProjectKey: "a", SessionID: "__sessions"},
	}
	for i, key := range keys {
		if err := sessionStore.Append(ctx, key, []qoder.SessionStoreEntry{{Type: string(rune('a' + i))}}); err != nil {
			t.Fatal(err)
		}
	}
	for i, key := range keys {
		entries, err := sessionStore.Load(ctx, key)
		if want := []qoder.SessionStoreEntry{{Type: string(rune('a' + i))}}; err != nil || !reflect.DeepEqual(entries, want) {
			t.Errorf("Load key %d = %v, %v, want %v", i, entries, err, want)
		}
	}
}

func TestRedisSessionStoreCascadeIncludesConcurrentSubpath(t *testing.T) {
	server, client := makeMockRedis(t)
	writerClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = writerClient.Close() })
	sessionStore := store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: client})
	writer := store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: writerClient})
	ctx := context.Background()
	main := qoder.SessionKey{ProjectKey: "project", SessionID: "session"}
	subpath := "subagents/new"
	child := main
	child.Subpath = &subpath
	wroteChild := false
	client.AddHook(afterSubkeysReadHook{after: sync.OnceFunc(func() {
		if err := writer.Append(ctx, child, []qoder.SessionStoreEntry{{Type: "assistant"}}); err != nil {
			t.Fatal(err)
		}
		wroteChild = true
	})})
	if err := sessionStore.Delete(ctx, main); err != nil {
		t.Fatal(err)
	}
	if !wroteChild {
		t.Fatal("test did not append a child during deletion")
	}
	if keys := server.Keys(); len(keys) != 0 {
		t.Errorf("Redis keys after cascading delete = %v, want empty", keys)
	}
}

type afterSubkeysReadHook struct {
	after func()
}

func (h afterSubkeysReadHook) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

func (h afterSubkeysReadHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if err := next(ctx, cmd); err != nil {
			return err
		}
		if cmd.Name() == "smembers" {
			h.after()
		}
		return nil
	}
}

func (h afterSubkeysReadHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
