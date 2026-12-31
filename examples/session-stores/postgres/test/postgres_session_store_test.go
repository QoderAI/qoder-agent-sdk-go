package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/postgres/src"
)

func TestPostgresSessionStoreConstructor(t *testing.T) {
	pool := &pgxpool.Pool{}
	for _, name := range []string{"", "qoder_sessions_v2", "_MixedCase", strings.Repeat("a", 55)} {
		if _, err := postgres.NewPostgresSessionStore(postgres.PostgresSessionStoreOptions{Pool: pool, TableName: name}); err != nil {
			t.Errorf("NewPostgresSessionStore(%q): %v", name, err)
		}
	}
	for _, name := range []string{"entries; DROP TABLE users", "schema.entries", "12entries", strings.Repeat("a", 56)} {
		if _, err := postgres.NewPostgresSessionStore(postgres.PostgresSessionStoreOptions{Pool: pool, TableName: name}); err == nil || !strings.Contains(err.Error(), "invalid tableName") {
			t.Errorf("NewPostgresSessionStore(%q) error = %v, want invalid tableName", name, err)
		}
	}
}

// Verify the pgx parameter and row encodings used by Append and Load.
func TestPostgresSessionStoreJSONBEncoding(t *testing.T) {
	want := []qoder.SessionStoreEntry{
		{Type: "user", Extra: map[string]json.RawMessage{"message": json.RawMessage(`{"text":"记住 {this}, \"please\"","values":[1,null]}`)}},
		{Type: "assistant", Extra: map[string]json.RawMessage{"value": json.RawMessage(`9007199254740993`)}},
	}
	values := make([]json.RawMessage, len(want))
	for i, entry := range want {
		data, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		values[i] = data
	}
	for _, format := range []struct {
		name string
		code int16
	}{
		{"text", pgtype.TextFormatCode},
		{"binary", pgtype.BinaryFormatCode},
	} {
		t.Run(format.name, func(t *testing.T) {
			types := pgtype.NewMap()
			parameter, err := types.Encode(pgtype.JSONBArrayOID, format.code, values, nil)
			if err != nil {
				t.Fatalf("encode batch: %v", err)
			}
			var storedValues []json.RawMessage
			if err := types.Scan(pgtype.JSONBArrayOID, format.code, parameter, &storedValues); err != nil {
				t.Fatalf("decode batch: %v", err)
			}
			if len(storedValues) != len(values) {
				t.Fatalf("decoded batch has %d entries, want %d", len(storedValues), len(values))
			}
			for i, value := range storedValues {
				row, err := types.Encode(pgtype.JSONBOID, format.code, value, nil)
				if err != nil {
					t.Fatalf("encode row %d: %v", i, err)
				}
				var got qoder.SessionStoreEntry
				if err := types.Scan(pgtype.JSONBOID, format.code, row, &got); err != nil {
					t.Fatalf("scan row %d: %v", i, err)
				}
				data, err := json.Marshal(got)
				if err != nil || !bytes.Equal(data, values[i]) {
					t.Fatalf("row %d = %s, %v, want %s", i, data, err, values[i])
				}
			}
		})
	}
}

func TestPostgresSessionStoreRequestErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig("postgresql://qoder@127.0.0.1:5432/qoder?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	unavailable := errors.New("database unavailable")
	config.ConnConfig.DialFunc = func(context.Context, string, string) (net.Conn, error) {
		return nil, unavailable
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store, err := postgres.NewPostgresSessionStore(postgres.PostgresSessionStoreOptions{Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	key := qoder.SessionKey{ProjectKey: "project", SessionID: "session"}
	if err := store.Append(ctx, key, nil); err != nil {
		t.Errorf("empty append: %v", err)
	}
	entries := []qoder.SessionStoreEntry{
		{Type: "user"},
		{Type: "assistant", Extra: map[string]json.RawMessage{"value": json.RawMessage(`{broken`)}},
	}
	var syntaxError *json.SyntaxError
	if err := store.Append(ctx, key, entries); !errors.As(err, &syntaxError) {
		t.Errorf("append malformed batch = %v, want JSON syntax error before contacting the database", err)
	}
	if err := store.Append(ctx, key, entries[:1]); !errors.Is(err, unavailable) {
		t.Errorf("append = %v, want database error", err)
	}
	if got, err := store.Load(ctx, key); got != nil || !errors.Is(err, unavailable) {
		t.Errorf("load = %v, %v, want nil and database error", got, err)
	}
	if err := store.Delete(ctx, key); !errors.Is(err, unavailable) {
		t.Errorf("delete = %v, want database error", err)
	}
}
