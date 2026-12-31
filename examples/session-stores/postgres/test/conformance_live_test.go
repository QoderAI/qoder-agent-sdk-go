package postgres_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/postgres/src"
	"github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/shared"
)

func TestPostgresSessionStoreLiveConformance(t *testing.T) {
	url := os.Getenv("QODER_SESSION_STORE_POSTGRES_URL")
	if url == "" {
		t.Skip("set QODER_SESSION_STORE_POSTGRES_URL to run PostgreSQL conformance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	shared.RunSessionStoreConformance(t, func(t *testing.T) qoder.SessionStore {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tableName := "qoder_live_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS "+pgx.Identifier{tableName}.Sanitize()); err != nil {
				t.Error(err)
			}
		})
		store, err := postgres.NewPostgresSessionStore(postgres.PostgresSessionStoreOptions{Pool: pool, TableName: tableName})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		return store
	})
}
