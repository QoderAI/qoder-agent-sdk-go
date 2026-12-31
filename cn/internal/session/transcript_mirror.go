package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  KeyState
// -------------------------------------------------------------------------
// tail 表示已提交的最后一批。Go 用单个消费者和 FIFO 顺序处理同一 key
// 的 pending 批次，避免为尚不能执行的工作创建等待 goroutine。
type keyState struct {
	key     SessionKey
	entries []SessionStoreEntry
	bytes   int
	tail    *utils.Future[struct{}]

	pending []mirrorBatch
	running bool
}

type mirrorBatch struct {
	entries  []SessionStoreEntry
	complete func(struct{}, error) bool
}

const (
	maxBatchEntries = 500
	maxBatchBytes   = 1024 * 1024
	appendTimeoutMs = 60_000
)

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  TranscriptMirrorBatcher
// -------------------------------------------------------------------------
// 具名选项保留构造函数的匿名参数形状。镜像只需 core.DiagnosticsSink 的
// Record 方法，*core.SdkDiagnostics 通过隐式接口实现提供该方法。
type TranscriptMirrorBatcherOptions struct {
	Store           SessionStore
	FlushMode       SessionStoreFlush
	OnMirrorError   func(types.SDKMirrorErrorMessage)
	Diagnostics     interface{ Record(string, error) }
	AppendTimeoutMs *int
	HoldUntilFlush  bool // 首次严格 flush 成功前保留启动过程收到的记录。
}

type TranscriptMirrorFlushOptions struct {
	ThrowOnError bool
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  TranscriptMirrorBatcher
// -------------------------------------------------------------------------
// 保留声明字段和构造参数属性的相对顺序。锁与插入顺序索引单独保存。
type TranscriptMirrorBatcher struct {
	states             map[string]*keyState
	failures           []error
	holding            bool
	receivedEntryCount int
	options            TranscriptMirrorBatcherOptions

	// mu 保护 Go 同一批次的收集与调度，以及并行写入的失败记录。
	// stateOrder 对应 JS Map.values() 的插入顺序。
	mu         sync.Mutex
	stateOrder []*keyState
}

func NewTranscriptMirrorBatcher(options TranscriptMirrorBatcherOptions) *TranscriptMirrorBatcher {
	return &TranscriptMirrorBatcher{
		states:  make(map[string]*keyState),
		holding: options.HoldUntilFlush,
		options: options,
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  TranscriptMirrorMessage, isTranscriptMirrorMessage, TranscriptMirrorBatcher.enqueue
// -------------------------------------------------------------------------
// 查询侧以协议帧类型完成路由。这里沿用协议帧作为入参，校验路径和条目，
// 并将条目转换为 session.SessionStoreEntry，供批处理和宿主存储使用。
func (b *TranscriptMirrorBatcher) Enqueue(message protocol.TranscriptMirrorMessage) error {
	key, err := SessionKeyFromTranscriptPath(message.FilePath)
	if err != nil {
		return err
	}
	entries, err := validateEntries(message.Entries)
	if err != nil {
		return err
	}
	bytes, err := estimateEntriesBytes(entries)
	if err != nil {
		return err
	}
	serialized := serializeSessionKey(key)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.receivedEntryCount += len(entries)
	state := b.states[serialized]
	if state == nil {
		state = &keyState{key: key, tail: utils.CompletedFuture(struct{}{}, nil)}
		b.states[serialized] = state
		b.stateOrder = append(b.stateOrder, state)
	}
	state.entries = append(state.entries, entries...)
	state.bytes += bytes
	if !b.holding && (b.options.FlushMode == SessionStoreFlushEager || len(state.entries) >= maxBatchEntries || state.bytes >= maxBatchBytes) {
		b.drain(state)
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  TranscriptMirrorBatcher.flush
// -------------------------------------------------------------------------
// ctx 只控制本次等待，已提交的写入由批处理器完成。
func (b *TranscriptMirrorBatcher) Flush(ctx context.Context, options TranscriptMirrorFlushOptions) error {
	b.mu.Lock()
	tails := make([]*utils.Future[struct{}], 0, len(b.stateOrder))
	for _, state := range b.stateOrder {
		b.drain(state)
		tails = append(tails, state.tail)
	}
	b.mu.Unlock()
	// 所有 key 的工作已启动，尾任务一律完成而不拒绝；写入失败单独聚合。
	for _, tail := range tails {
		if _, err := tail.Await(ctx); err != nil {
			return err
		}
	}
	if options.ThrowOnError {
		b.mu.Lock()
		defer b.mu.Unlock()
		if len(b.failures) > 0 {
			return &mirrorBatchErrors{failures: slices.Clone(b.failures)}
		}
	}
	return nil
}

// CompleteBarrier 提交启动阶段保留的记录，再恢复调用方配置的写入模式。
//
// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  TranscriptMirrorBatcher.completeBarrier
// -------------------------------------------------------------------------
// ctx 约束等待启动批次写入的过程，沿用 Flush 的取消语义。
func (b *TranscriptMirrorBatcher) CompleteBarrier(ctx context.Context) error {
	b.mu.Lock()
	received := b.receivedEntryCount
	b.mu.Unlock()
	if received == 0 {
		return errors.New("SessionStore Fork persistence barrier received no transcript entries.")
	}
	if err := b.Flush(ctx, TranscriptMirrorFlushOptions{ThrowOnError: true}); err != nil {
		return err
	}
	b.mu.Lock()
	b.holding = false
	b.mu.Unlock()
	return nil
}

func (b *TranscriptMirrorBatcher) DiscardPending() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, state := range b.stateOrder {
		state.entries = nil
		state.bytes = 0
	}
}

// drain 由持有 b.mu 的调度方调用。
func (b *TranscriptMirrorBatcher) drain(state *keyState) {
	if len(state.entries) == 0 {
		return
	}
	tail, complete := utils.NewFuture[struct{}]()
	state.pending = append(state.pending, mirrorBatch{entries: state.entries, complete: complete})
	state.entries = nil
	state.bytes = 0
	state.tail = tail
	if !state.running {
		state.running = true
		go b.runBatches(state)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  TranscriptMirrorBatcher.drain
// -------------------------------------------------------------------------
// 原 tail.then 的异步工作由单消费者执行。事件在批次完成前投递，
// 以便查询在 flush 后交付结果或关闭输入流。
func (b *TranscriptMirrorBatcher) runBatches(state *keyState) {
	timeoutMs := appendTimeoutMs
	if b.options.AppendTimeoutMs != nil {
		timeoutMs = *b.options.AppendTimeoutMs
	}
	for {
		b.mu.Lock()
		if len(state.pending) == 0 {
			state.pending = nil
			state.running = false
			b.mu.Unlock()
			return
		}
		batch := state.pending[0]
		state.pending[0] = mirrorBatch{}
		state.pending = state.pending[1:]
		b.mu.Unlock()
		if err := appendOnce(b.options.Store, state.key, batch.entries, timeoutMs); err != nil {
			b.mu.Lock()
			b.failures = append(b.failures, err)
			b.mu.Unlock()
			if b.options.Diagnostics != nil {
				b.options.Diagnostics.Record("[SessionStore] append failed for "+serializeSessionKey(state.key), err)
			}
			if b.options.OnMirrorError != nil {
				b.options.OnMirrorError(types.SDKMirrorErrorMessage{
					Error:     err.Error(),
					Key:       cloneSessionKey(state.key),
					UUID:      uuid.NewString(),
					SessionID: state.key.SessionID,
				})
			}
		}
		batch.complete(struct{}{}, nil)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  sessionKeyFromTranscriptPath
// -------------------------------------------------------------------------
// 将匹配主转录路径的正则提升到文件作用域，供多次解析复用。
var mainTranscriptRE = regexp.MustCompile(`(?i)^([0-9a-f-]{36})\.jsonl$`)

func SessionKeyFromTranscriptPath(filePath string) (SessionKey, error) {
	segments := strings.FieldsFunc(filePath, func(r rune) bool { return r == '/' || r == '\\' })
	projectsIndex := len(segments) - 1
	for projectsIndex >= 0 && segments[projectsIndex] != "projects" {
		projectsIndex--
	}
	if projectsIndex == -1 || len(segments)-projectsIndex < 3 {
		return SessionKey{}, fmt.Errorf("Invalid transcript mirror path: %s", filePath)
	}
	relative := segments[projectsIndex+1:]
	key := SessionKey{ProjectKey: relative[0], SessionID: relative[1]}
	if mainMatch := mainTranscriptRE.FindStringSubmatch(relative[1]); len(relative) == 2 && mainMatch != nil {
		key.SessionID = mainMatch[1]
		if err := validateSessionID(key.SessionID); err != nil {
			return SessionKey{}, err
		}
		return key, nil
	}
	if err := validateSessionID(key.SessionID); err != nil {
		return SessionKey{}, err
	}
	subpath := strings.TrimSuffix(strings.Join(relative[2:], "/"), ".jsonl")
	if err := validateSubpath(subpath); err != nil {
		return SessionKey{}, err
	}
	key.Subpath = &subpath
	return key, nil
}

func validateEntries(entries []map[string]json.RawMessage) ([]SessionStoreEntry, error) {
	if entries == nil {
		return nil, errors.New("Transcript mirror entries must be an array")
	}
	validated := make([]SessionStoreEntry, 0, len(entries))
	for i, entry := range entries {
		var entryType *string
		if err := json.Unmarshal(entry["type"], &entryType); err != nil || entryType == nil {
			return nil, fmt.Errorf("Transcript mirror entry %d is not a typed object", i)
		}
		// JSON 往返将原始字段转换为已声明的协议类型，并与传输缓冲解耦。
		data, err := json.Marshal(entry)
		if err != nil {
			return nil, err
		}
		var decoded SessionStoreEntry
		if err := json.Unmarshal(data, &decoded); err != nil {
			return nil, err
		}
		validated = append(validated, decoded)
	}
	return validated, nil
}

func validateSessionID(sessionID string) error {
	if !sessionIDRE.MatchString(sessionID) {
		return fmt.Errorf("Invalid transcript session id: %s", sessionID)
	}
	return nil
}

func validateSubpath(subpath string) error {
	if subpath != "" && !strings.ContainsRune(subpath, 0) && !driveLetterRE.MatchString(subpath) {
		valid := true
		for _, segment := range strings.Split(subpath, "/") {
			if segment == "" || segment == "." || segment == ".." {
				valid = false
				break
			}
		}
		if valid {
			return nil
		}
	}
	return fmt.Errorf("Invalid transcript subpath: %s", subpath)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  serializeSessionKey
// -------------------------------------------------------------------------
// 与 SessionStore 使用同一个 JSON 元组键。
func serializeSessionKey(key SessionKey) string {
	return serializeKey(key)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  estimateEntriesBytes
// -------------------------------------------------------------------------
// TS 用 JSON.stringify 的 UTF-8 长度加一个换行计量。扣除 Go JSON 编码
// 额外转义的 HTML 字符与行分隔符，保留字符串中的字面反斜杠。
func estimateEntriesBytes(entries []SessionStoreEntry) (int, error) {
	total := 0
	for _, entry := range entries {
		data, err := json.Marshal(entry)
		if err != nil {
			return 0, err
		}
		total += len(data) + 1
		for {
			escape := bytes.IndexByte(data, '\\')
			if escape < 0 {
				break
			}
			data = data[escape+1:]
			if data[0] == 'u' {
				switch string(data[1:5]) {
				case "003c", "003C", "003e", "003E", "0026":
					total -= 5
				case "2028", "2029":
					total -= 3
				}
				data = data[5:]
			} else {
				data = data[1:]
			}
		}
	}
	return total, nil
}

func appendOnce(store SessionStore, key SessionKey, entries []SessionStoreEntry, timeoutMs int) error {
	future := utils.StartFuture(context.Background(), func(ctx context.Context) (_ struct{}, err error) {
		// TS append 的同步异常与拒绝都进入同一失败路径。
		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf("SessionStore append: %v", recovered)
			}
		}()
		return struct{}{}, store.Append(ctx, cloneSessionKey(key), cloneSessionStoreEntries(entries))
	})
	return withTimeout(future, timeoutMs)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  withTimeout
// -------------------------------------------------------------------------
// Future 等待超时后返回具名错误，已提交的写入继续由批处理器完成。
func withTimeout(operation *utils.Future[struct{}], timeoutMs int) error {
	delay := timeoutMs
	if delay <= 0 || delay > 2_147_483_647 {
		delay = 1 // Node 定时器将超界的延迟归一为 1ms。
	}
	_, err := utils.AwaitWithTimeout(context.Background(), operation, time.Duration(delay)*time.Millisecond,
		&sessionStoreTimeoutError{timeoutMs: timeoutMs})
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  SessionStoreTimeoutError
// -------------------------------------------------------------------------
// 保存构造参数供 Error 格式化消息，由 Go 的具体类型表示错误类别。
type sessionStoreTimeoutError struct {
	timeoutMs int
}

func (e *sessionStoreTimeoutError) Error() string {
	return fmt.Sprintf("SessionStore append timed out after %dms", e.timeoutMs)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-mirror.ts  TranscriptMirrorBatcher.flush, appendOnce
// -------------------------------------------------------------------------
// 具名聚合错误保留原失败及显示文本。写入前深复制附加 JSON 和指针字段，
// 让宿主可以持有或改变传入数据。
type mirrorBatchErrors struct {
	failures []error
}

func (e *mirrorBatchErrors) Error() string {
	return fmt.Sprintf("SessionStore failed to persist %d transcript mirror batch(es).", len(e.failures))
}

func (e *mirrorBatchErrors) Unwrap() []error {
	return e.failures
}

func cloneSessionStoreEntries(entries []SessionStoreEntry) []SessionStoreEntry {
	snapshot := slices.Clone(entries)
	for i, entry := range snapshot {
		if entry.UUID != nil {
			id := *entry.UUID
			entry.UUID = &id
		}
		if entry.Timestamp != nil {
			timestamp := *entry.Timestamp
			entry.Timestamp = &timestamp
		}
		entry.Extra = maps.Clone(entry.Extra)
		for name, value := range entry.Extra {
			entry.Extra[name] = slices.Clone(value)
		}
		snapshot[i] = entry
	}
	return snapshot
}
