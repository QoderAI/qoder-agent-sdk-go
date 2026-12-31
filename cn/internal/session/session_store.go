package session

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// SessionStoreEntry 是一条原始会话记录，包括未声明的记录专用字段。
type SessionStoreEntry struct {
	Type      string                     `json:"type"`
	UUID      *string                    `json:"uuid,omitempty"`
	Timestamp *string                    `json:"timestamp,omitempty"`
	Extra     map[string]json.RawMessage `json:"-"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  SessionStoreEntry
// -------------------------------------------------------------------------
// transcript 的索引签名与具名字段处在同一层，额外字段以原始 JSON 往返。
var sessionStoreEntryKeys = [...]string{"type", "uuid", "timestamp"}

func (entry SessionStoreEntry) MarshalJSON() ([]byte, error) {
	type fields SessionStoreEntry
	return utils.MarshalJSONObjectWithExtra(fields(entry), entry.Extra, sessionStoreEntryKeys[:]...)
}

func (entry *SessionStoreEntry) UnmarshalJSON(data []byte) error {
	type fields SessionStoreEntry
	var decoded fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &decoded, sessionStoreEntryKeys[:]...)
	if err != nil {
		return err
	}
	decoded.Extra = extra
	*entry = SessionStoreEntry(decoded)
	return nil
}

type SessionKey struct {
	ProjectKey string  `json:"projectKey"`
	SessionID  string  `json:"sessionId"`
	Subpath    *string `json:"subpath,omitempty"` // Subpath 是不含 .jsonl 的不透明后缀，如 subagents/agent-<id>。nil 表示主记录。
}

// SessionStoreFlush 控制查询镜像写入 SessionStore 的时机。
type SessionStoreFlush string

const (
	SessionStoreFlushBatched SessionStoreFlush = "batched"
	SessionStoreFlushEager   SessionStoreFlush = "eager"
)

// SessionStore 是宿主可以提供的会话记录存储。ctx 约束每次存储请求。
// Load 用 nil slice 表示记录不存在，空的非 nil slice 表示已存在但没有条目。
type SessionStore interface {
	Append(ctx context.Context, key SessionKey, entries []SessionStoreEntry) error
	Load(ctx context.Context, key SessionKey) ([]SessionStoreEntry, error)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  SessionStore.listSessions
// -------------------------------------------------------------------------
// 用独立接口表达可选的列表操作。ctx 约束本次存储请求。
type SessionStoreLister interface {
	ListSessions(ctx context.Context, projectKey string) ([]SessionStoreSession, error)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  SessionStore.listSessions
// -------------------------------------------------------------------------
// 由具名结构承载 TS 匿名结果的会话 ID 和修改时间。
type SessionStoreSession struct {
	SessionID string  `json:"sessionId"`
	Mtime     float64 `json:"mtime"` // Mtime 是最后一次修改的 Unix 毫秒，可带小数。
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  SessionStore.delete
// -------------------------------------------------------------------------
// 用独立接口表达可选的删除操作。ctx 约束本次存储请求。
type SessionStoreDeleter interface {
	Delete(ctx context.Context, key SessionKey) error
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  SessionStore.listSubkeys
// -------------------------------------------------------------------------
// 用独立接口表达可选的子记录列表操作。ctx 约束本次存储请求。
type SessionStoreSubkeyLister interface {
	ListSubkeys(ctx context.Context, key SessionMainKey) ([]string, error)
}

// SessionMainKey 指定主记录，是 SessionKey 省去 Subpath 后的形状。
// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  SessionStore.listSubkeys
// -------------------------------------------------------------------------
// 用具名结构表达 TS 的 Omit 参数类型。
type SessionMainKey struct {
	ProjectKey string `json:"projectKey"`
	SessionID  string `json:"sessionId"`
}

func serializeKey(key SessionKey) string {
	serialized, _ := json.Marshal([3]any{key.ProjectKey, key.SessionID, key.Subpath})
	return string(serialized)
}

// InMemorySessionStore 是用于测试、示例及进程内集成的参考存储。
// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  InMemorySessionStore
// -------------------------------------------------------------------------
// 私有状态保留 TS 类的字段和顺序，维持公开 Go 类型可比较及零值可用。
// 状态内另设互斥锁。初始化后复制值会共享状态和锁，复制操作需避开首次初始化。
type InMemorySessionStore struct {
	state *inMemorySessionStoreState
}

type inMemorySessionStoreState struct {
	entries        map[string][]SessionStoreEntry
	keys           map[string]SessionKey
	modifiedAt     map[string]int64
	lastModifiedAt int64

	// 各存储实例的并发读写由其状态锁保护。
	mu sync.RWMutex
}

// sessionStoreStateMu 仅保护零值实例的惰性初始化，读写记录时不持有该锁。
var sessionStoreStateMu sync.Mutex

var (
	_ SessionStore             = (*InMemorySessionStore)(nil)
	_ SessionStoreLister       = (*InMemorySessionStore)(nil)
	_ SessionStoreDeleter      = (*InMemorySessionStore)(nil)
	_ SessionStoreSubkeyLister = (*InMemorySessionStore)(nil)
)

// Append 向指定记录追加条目。空切片不会创建记录。ctx 约束本次写入。
func (s *InMemorySessionStore) Append(ctx context.Context, key SessionKey, entries []SessionStoreEntry) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	key = cloneSessionKey(key)
	serialized := serializeKey(key)
	state := s.storeState()
	state.mu.Lock()
	defer state.mu.Unlock()
	state.entries[serialized] = append(state.entries[serialized], entries...)
	state.keys[serialized] = key
	modifiedAt := max(time.Now().UnixMilli(), state.lastModifiedAt+1)
	state.lastModifiedAt = modifiedAt
	state.modifiedAt[serialized] = modifiedAt
	return nil
}

// Load 读取指定记录的条目。ctx 约束本次读取。
func (s *InMemorySessionStore) Load(ctx context.Context, key SessionKey) ([]SessionStoreEntry, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	state := s.storeState()
	state.mu.RLock()
	defer state.mu.RUnlock()
	return slices.Clone(state.entries[serializeKey(key)]), nil
}

// ListSessions 按修改时间从近到远返回项目的主记录。ctx 约束本次列表请求。
func (s *InMemorySessionStore) ListSessions(ctx context.Context, projectKey string) ([]SessionStoreSession, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	state := s.storeState()
	state.mu.RLock()
	defer state.mu.RUnlock()
	sessions := []SessionStoreSession{}
	for serialized, key := range state.keys {
		if key.ProjectKey == projectKey && key.Subpath == nil {
			sessions = append(sessions, SessionStoreSession{SessionID: key.SessionID, Mtime: float64(state.modifiedAt[serialized])})
		}
	}
	slices.SortFunc(sessions, func(a, b SessionStoreSession) int {
		return cmp.Compare(b.Mtime, a.Mtime)
	})
	return sessions, nil
}

// Delete 删除指定记录。若未指定子路径，一并删除该会话的所有子记录。ctx 约束本次删除。
func (s *InMemorySessionStore) Delete(ctx context.Context, key SessionKey) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	state := s.storeState()
	state.mu.Lock()
	defer state.mu.Unlock()
	if key.Subpath != nil {
		state.deleteSerialized(serializeKey(key))
		return nil
	}
	for serialized, storedKey := range state.keys {
		if storedKey.ProjectKey == key.ProjectKey && storedKey.SessionID == key.SessionID {
			state.deleteSerialized(serialized)
		}
	}
	return nil
}

// ListSubkeys 返回指定会话中排序后的子记录后缀。ctx 约束本次列表请求。
func (s *InMemorySessionStore) ListSubkeys(ctx context.Context, key SessionMainKey) ([]string, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	state := s.storeState()
	state.mu.RLock()
	defer state.mu.RUnlock()
	subkeys := []string{}
	for _, storedKey := range state.keys {
		if storedKey.ProjectKey == key.ProjectKey && storedKey.SessionID == key.SessionID && storedKey.Subpath != nil {
			subkeys = append(subkeys, *storedKey.Subpath)
		}
	}
	// JavaScript 的无参数 sort 按 UTF-16 编码单元排序。
	slices.SortFunc(subkeys, func(a, b string) int {
		return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
	})
	return subkeys, nil
}

// GetEntries 读取指定记录的全部条目，供测试和本地开发使用。
func (s *InMemorySessionStore) GetEntries(key SessionKey) ([]SessionStoreEntry, error) {
	state := s.storeState()
	state.mu.RLock()
	defer state.mu.RUnlock()
	return append([]SessionStoreEntry{}, state.entries[serializeKey(key)]...), nil
}

// Size 返回已存储的主记录数。
func (s *InMemorySessionStore) Size() (int, error) {
	state := s.storeState()
	state.mu.RLock()
	defer state.mu.RUnlock()
	count := 0
	for _, key := range state.keys {
		if key.Subpath == nil {
			count++
		}
	}
	return count, nil
}

// Clear 清除所有已存储的记录。
func (s *InMemorySessionStore) Clear() error {
	state := s.storeState()
	state.mu.Lock()
	defer state.mu.Unlock()
	clear(state.entries)
	clear(state.keys)
	clear(state.modifiedAt)
	state.lastModifiedAt = 0
	return nil
}

func (state *inMemorySessionStoreState) deleteSerialized(serialized string) {
	delete(state.entries, serialized)
	delete(state.keys, serialized)
	delete(state.modifiedAt, serialized)
}

func (s *InMemorySessionStore) storeState() *inMemorySessionStoreState {
	sessionStoreStateMu.Lock()
	defer sessionStoreStateMu.Unlock()
	if s.state == nil {
		s.state = &inMemorySessionStoreState{
			entries:    make(map[string][]SessionStoreEntry),
			keys:       make(map[string]SessionKey),
			modifiedAt: make(map[string]int64),
		}
	}
	return s.state
}

func cloneSessionKey(key SessionKey) SessionKey {
	if key.Subpath != nil {
		subpath := *key.Subpath
		key.Subpath = &subpath
	}
	return key
}
