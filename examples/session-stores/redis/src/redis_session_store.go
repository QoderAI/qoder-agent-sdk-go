package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	redis "github.com/redis/go-redis/v9"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
)

// -------------------------------------------------------------------------
// TS 适配层: redis/src/RedisSessionStore.ts  RedisSessionStoreOptions, RedisSessionStore
// -------------------------------------------------------------------------
// 用 go-redis 的客户端和事务承接 ioredis。ctx 约束单次存储请求。
type RedisSessionStoreOptions struct {
	Client *redis.Client // Client is a configured Redis client owned by the caller.
	Prefix string        // Prefix is an optional namespace. Trailing colons are normalized.
}

const subkeys = "__subkeys"
const sessions = "__sessions"

// RedisSessionStore stores transcript lists and lightweight indexes in Redis.
type RedisSessionStore struct {
	client *redis.Client
	prefix string
}

func NewRedisSessionStore(options RedisSessionStoreOptions) *RedisSessionStore {
	prefix := strings.TrimRight(options.Prefix, ":")
	if prefix != "" {
		prefix += ":"
	}
	return &RedisSessionStore{client: options.Client, prefix: prefix}
}

func (s *RedisSessionStore) Append(ctx context.Context, key qoder.SessionKey, entries []qoder.SessionStoreEntry) error {
	if len(entries) == 0 {
		return nil
	}
	values := make([]any, len(entries))
	for i, entry := range entries {
		encoded, err := json.Marshal(entry)
		if err != nil {
			return fmt.Errorf("encode Redis session entry %d: %w", i, err)
		}
		values[i] = encoded
	}
	_, err := s.client.TxPipelined(ctx, func(pipeline redis.Pipeliner) error {
		pipeline.RPush(ctx, s.entryKey(key), values...)
		if key.Subpath != nil {
			pipeline.SAdd(ctx, s.subkeysKey(key.ProjectKey, key.SessionID), *key.Subpath)
		} else {
			pipeline.ZAdd(ctx, s.sessionsKey(key.ProjectKey), redis.Z{
				Score:  float64(time.Now().UnixMilli()),
				Member: key.SessionID,
			})
		}
		return nil
	})
	return err
}

func (s *RedisSessionStore) Load(ctx context.Context, key qoder.SessionKey) ([]qoder.SessionStoreEntry, error) {
	values, err := s.client.LRange(ctx, s.entryKey(key), 0, -1).Result()
	if err != nil {
		return nil, err
	}
	var entries []qoder.SessionStoreEntry
	for _, value := range values {
		var entry qoder.SessionStoreEntry
		// Ignore malformed stored lines, matching transcript replay behavior.
		if err := json.Unmarshal([]byte(value), &entry); err == nil {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func (s *RedisSessionStore) ListSessions(ctx context.Context, projectKey string) ([]qoder.SessionStoreSession, error) {
	values, err := s.client.ZRangeWithScores(ctx, s.sessionsKey(projectKey), 0, -1).Result()
	if err != nil {
		return nil, err
	}
	sessions := make([]qoder.SessionStoreSession, 0, len(values))
	for _, value := range values {
		member, ok := value.Member.(string)
		if !ok {
			return nil, fmt.Errorf("decode Redis session index member: expected string, got %T", value.Member)
		}
		sessions = append(sessions, qoder.SessionStoreSession{SessionID: member, Mtime: value.Score})
	}
	return sessions, nil
}

// -------------------------------------------------------------------------
// TS 适配层: redis/src/RedisSessionStore.ts  RedisSessionStore.delete
// -------------------------------------------------------------------------
// 删除主记录时监视子路径索引；并发写入新增子路径时重新读取索引后重试事务。
func (s *RedisSessionStore) Delete(ctx context.Context, key qoder.SessionKey) error {
	subkeysKey := s.subkeysKey(key.ProjectKey, key.SessionID)
	if key.Subpath != nil {
		_, err := s.client.TxPipelined(ctx, func(pipeline redis.Pipeliner) error {
			pipeline.Del(ctx, s.entryKey(key))
			pipeline.SRem(ctx, subkeysKey, *key.Subpath)
			return nil
		})
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.client.Watch(ctx, func(tx *redis.Tx) error {
			subpaths, err := tx.SMembers(ctx, subkeysKey).Result()
			if err != nil {
				return err
			}
			keys := []string{s.entryKey(key), subkeysKey}
			for _, subpath := range subpaths {
				child := key
				child.Subpath = &subpath
				keys = append(keys, s.entryKey(child))
			}
			_, err = tx.TxPipelined(ctx, func(pipeline redis.Pipeliner) error {
				pipeline.Del(ctx, keys...)
				pipeline.ZRem(ctx, s.sessionsKey(key.ProjectKey), key.SessionID)
				return nil
			})
			return err
		}, subkeysKey)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
	}
}

func (s *RedisSessionStore) ListSubkeys(ctx context.Context, key qoder.SessionMainKey) ([]string, error) {
	return s.client.SMembers(ctx, s.subkeysKey(key.ProjectKey, key.SessionID)).Result()
}

// -------------------------------------------------------------------------
// TS 适配层: redis/src/RedisSessionStore.ts  RedisSessionStore.entryKey, subkeysKey, sessionsKey
// -------------------------------------------------------------------------
// 类型前缀隔离索引和记录，编码冒号和百分号以保留不透明键的边界。
// nil 表示主记录，指向空字符串的子路径仍有独立键。
func (s *RedisSessionStore) entryKey(key qoder.SessionKey) string {
	entryKey := s.prefix + "entries:" + keyComponent.Replace(key.ProjectKey) + ":" + keyComponent.Replace(key.SessionID)
	if key.Subpath != nil {
		entryKey += ":" + keyComponent.Replace(*key.Subpath)
	}
	return entryKey
}

func (s *RedisSessionStore) subkeysKey(projectKey, sessionID string) string {
	return s.prefix + subkeys + ":" + keyComponent.Replace(projectKey) + ":" + keyComponent.Replace(sessionID)
}

func (s *RedisSessionStore) sessionsKey(projectKey string) string {
	return s.prefix + sessions + ":" + keyComponent.Replace(projectKey)
}

var keyComponent = strings.NewReplacer("%", "%25", ":", "%3A")
