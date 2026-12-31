package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
)

// -------------------------------------------------------------------------
// TS 适配层: postgres/src/PostgresSessionStore.ts  PostgresSessionStoreOptions, PostgresSessionStore
// -------------------------------------------------------------------------
// 用 pgxpool 承接 pg.Pool；构造时以 error 返回标识符校验失败。ctx 约束单次数据库请求。
type PostgresSessionStoreOptions struct {
	Pool      *pgxpool.Pool // Pool is a configured connection pool owned by the caller.
	TableName string        // TableName selects the entry table. The zero value uses qoder_session_entries.
}

// PostgresSessionStore stores one row per transcript entry.
type PostgresSessionStore struct {
	pool      *pgxpool.Pool
	tableName string
}

var tableIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

const indexSuffix = "_key_idx"

func NewPostgresSessionStore(options PostgresSessionStoreOptions) (*PostgresSessionStore, error) {
	tableName := options.TableName
	if tableName == "" {
		tableName = "qoder_session_entries"
	}
	// Leave room for the index suffix within PostgreSQL's identifier limit.
	if !tableIdentifier.MatchString(tableName) || len(tableName)+len(indexSuffix) > 63 {
		return nil, fmt.Errorf("invalid tableName: %q", tableName)
	}
	return &PostgresSessionStore{pool: options.Pool, tableName: tableName}, nil
}

// EnsureSchema creates the entry table and covering index if they are missing.
func (s *PostgresSessionStore) EnsureSchema(ctx context.Context) error {
	table := pgx.Identifier{s.tableName}.Sanitize()
	_, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS `+table+` (
			id BIGSERIAL PRIMARY KEY,
			project_key TEXT NOT NULL,
			session_id TEXT NOT NULL,
			subpath TEXT,
			entry JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`)
	if err != nil {
		return err
	}
	index := pgx.Identifier{s.tableName + indexSuffix}.Sanitize()
	_, err = s.pool.Exec(ctx, `
		CREATE INDEX IF NOT EXISTS `+index+`
		ON `+table+` (project_key, session_id, subpath, id)`)
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: postgres/src/PostgresSessionStore.ts  PostgresSessionStore.append
// -------------------------------------------------------------------------
// 用有序 JSONB 数组承接批量参数，以单条语句按原顺序写入，避免逐条参数的数量上限。
func (s *PostgresSessionStore) Append(ctx context.Context, key qoder.SessionKey, entries []qoder.SessionStoreEntry) error {
	if len(entries) == 0 {
		return nil
	}
	values := make([]json.RawMessage, len(entries))
	for i, entry := range entries {
		encoded, err := json.Marshal(entry)
		if err != nil {
			return fmt.Errorf("encode PostgreSQL session entry %d: %w", i, err)
		}
		values[i] = encoded
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO `+pgx.Identifier{s.tableName}.Sanitize()+` (project_key, session_id, subpath, entry)
		SELECT $1::text, $2::text, $3::text, entry
		FROM unnest($4::jsonb[]) WITH ORDINALITY AS batch(entry, entry_index)
		ORDER BY entry_index`, key.ProjectKey, key.SessionID, key.Subpath, values)
	return err
}

func (s *PostgresSessionStore) Load(ctx context.Context, key qoder.SessionKey) ([]qoder.SessionStoreEntry, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT entry
		FROM `+pgx.Identifier{s.tableName}.Sanitize()+`
		WHERE project_key = $1 AND session_id = $2 AND subpath IS NOT DISTINCT FROM $3
		ORDER BY id`, key.ProjectKey, key.SessionID, key.Subpath)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []qoder.SessionStoreEntry
	for rows.Next() {
		var entry qoder.SessionStoreEntry
		if err := rows.Scan(&entry); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *PostgresSessionStore) ListSessions(ctx context.Context, projectKey string) ([]qoder.SessionStoreSession, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT session_id, MAX(created_at) AS mtime
		FROM `+pgx.Identifier{s.tableName}.Sanitize()+`
		WHERE project_key = $1 AND subpath IS NULL
		GROUP BY session_id
		ORDER BY mtime DESC`, projectKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []qoder.SessionStoreSession{}
	for rows.Next() {
		var sessionID string
		var mtime time.Time
		if err := rows.Scan(&sessionID, &mtime); err != nil {
			return nil, err
		}
		sessions = append(sessions, qoder.SessionStoreSession{SessionID: sessionID, Mtime: float64(mtime.UnixMicro()) / 1000})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sessions, nil
}

func (s *PostgresSessionStore) Delete(ctx context.Context, key qoder.SessionKey) error {
	table := pgx.Identifier{s.tableName}.Sanitize()
	if key.Subpath == nil {
		_, err := s.pool.Exec(ctx, `DELETE FROM `+table+` WHERE project_key = $1 AND session_id = $2`, key.ProjectKey, key.SessionID)
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM `+table+` WHERE project_key = $1 AND session_id = $2 AND subpath = $3`, key.ProjectKey, key.SessionID, *key.Subpath)
	return err
}

func (s *PostgresSessionStore) ListSubkeys(ctx context.Context, key qoder.SessionMainKey) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT subpath
		FROM `+pgx.Identifier{s.tableName}.Sanitize()+`
		WHERE project_key = $1 AND session_id = $2 AND subpath IS NOT NULL`, key.ProjectKey, key.SessionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
