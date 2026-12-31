package redis_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	redis "github.com/redis/go-redis/v9"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
	store "github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/redis/src"
	"github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/shared"
)

func TestRedisSessionStoreLiveConformance(t *testing.T) {
	url := os.Getenv("QODER_SESSION_STORE_REDIS_URL")
	if url == "" {
		t.Skip("set QODER_SESSION_STORE_REDIS_URL to run Redis conformance")
	}
	options, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	options.ContextTimeoutEnabled = true
	client := redis.NewClient(options)
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	shared.RunSessionStoreConformance(t, func(t *testing.T) qoder.SessionStore {
		prefix := "qoder:live:" + uuid.NewString()
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var keys []string
			iter := client.Scan(ctx, 0, prefix+":*", 0).Iterator()
			for iter.Next(ctx) {
				keys = append(keys, iter.Val())
			}
			if err := iter.Err(); err != nil {
				t.Error(err)
				return
			}
			if len(keys) > 0 {
				if err := client.Del(ctx, keys...).Err(); err != nil {
					t.Error(err)
				}
			}
		})
		return store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: client, Prefix: prefix})
	})
}
