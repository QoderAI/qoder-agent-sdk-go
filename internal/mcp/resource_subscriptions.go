package mcp

import (
	"context"
	"fmt"
	"slices"
	"sync"
)

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/resource-subscriptions.ts  ResourceSubscriptionListener, ResourceSubscriptionEntry
// -------------------------------------------------------------------------
// 可选监听函数由 nil 表示。Go 回调可同步返回错误，按 TS 的失败通知路径记录。
type resourceSubscriptionEntry[TEvent any] struct {
	listener func(TEvent) error
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/resource-subscriptions.ts  McpResourceSubscriptionRegistry
// -------------------------------------------------------------------------
// McpResourceSubscriptionRegistry 跟踪同一服务器和 URI 的本地资源订阅。
// 在发送订阅之前注册监听器，失败时只撤销本次注册。最后一个订阅释放时发送退订请求。
type McpResourceSubscriptionRegistry[TEvent any] struct {
	entriesByKey map[resourceSubscriptionKey][]*resourceSubscriptionEntry[TEvent]
	logPrefix    string
	diagnostics  interface{ Record(string, error) }

	// Go 并发保护。submitMu 对本地变更与请求入队排序，等待回执和执行监听器在锁外。
	mu       sync.Mutex
	submitMu sync.Mutex
}

func NewMcpResourceSubscriptionRegistry[TEvent any](logPrefix string, diagnostics interface{ Record(string, error) }) *McpResourceSubscriptionRegistry[TEvent] {
	return &McpResourceSubscriptionRegistry[TEvent]{logPrefix: logPrefix, diagnostics: diagnostics}
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/resource-subscriptions.ts  McpResourceSubscriptionRegistry.keyOf
// -------------------------------------------------------------------------
// Go 用可比较的结构体作为二元键，避免字符串拼接及分隔符歧义。
type resourceSubscriptionKey struct {
	serverID string
	uri      string
}

func (r *McpResourceSubscriptionRegistry[TEvent]) Size() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entriesByKey)
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/resource-subscriptions.ts  McpResourceSubscriptionRegistry.subscribe
// -------------------------------------------------------------------------
// ctx 对应 options.signal，只控制本次订阅请求。清理函数使用独立请求，允许在订阅请求的 ctx 结束后退订。
// 两个发起函数只登记并入队请求，返回等待回执的函数，对应 TS 发起请求后再 await。
func (r *McpResourceSubscriptionRegistry[TEvent]) Subscribe(
	ctx context.Context,
	serverID, uri string,
	listener func(TEvent) error,
	startSubscribe func(context.Context) (func() error, error),
	startUnsubscribe func() (func() error, error),
	canSendUnsubscribe func() bool,
) (func() error, error) {
	key := resourceSubscriptionKey{serverID: serverID, uri: uri}
	r.submitMu.Lock()
	if err := context.Cause(ctx); err != nil {
		r.submitMu.Unlock()
		return nil, err
	}
	entry := &resourceSubscriptionEntry[TEvent]{listener: listener}
	r.mu.Lock()
	if r.entriesByKey == nil {
		r.entriesByKey = make(map[resourceSubscriptionKey][]*resourceSubscriptionEntry[TEvent])
	}
	r.entriesByKey[key] = append(r.entriesByKey[key], entry)
	r.mu.Unlock()
	await, err := startSubscribe(ctx)
	r.submitMu.Unlock()
	if err == nil {
		err = await()
	}
	if err != nil {
		r.deleteEntry(key, entry)
		return nil, err
	}
	return func() error {
		r.submitMu.Lock()
		if !r.deleteEntry(key, entry) || !canSendUnsubscribe() {
			r.submitMu.Unlock()
			return nil
		}
		await, err := startUnsubscribe()
		r.submitMu.Unlock()
		if err != nil {
			return err
		}
		return await()
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/resource-subscriptions.ts  McpResourceSubscriptionRegistry.subscribe
// -------------------------------------------------------------------------
// 唯一条目指针同时表示本次注册的身份和活跃状态。删除时返回是否移除了最后一个条目。
func (r *McpResourceSubscriptionRegistry[TEvent]) deleteEntry(key resourceSubscriptionKey, entry *resourceSubscriptionEntry[TEvent]) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := r.entriesByKey[key]
	i := slices.Index(entries, entry)
	if i < 0 {
		return false
	}
	if len(entries) == 1 {
		delete(r.entriesByKey, key)
		return true
	}
	r.entriesByKey[key] = slices.Delete(entries, i, i+1)
	return false
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/resource-subscriptions.ts  McpResourceSubscriptionRegistry.unsubscribeAll
// -------------------------------------------------------------------------
// ctx 对应 options.signal，只控制本次退订请求。已经取消的请求保留原订阅。
func (r *McpResourceSubscriptionRegistry[TEvent]) UnsubscribeAll(ctx context.Context, serverID, uri string, startUnsubscribe func(context.Context) (func() error, error)) error {
	r.submitMu.Lock()
	if ctx.Err() == nil {
		r.mu.Lock()
		delete(r.entriesByKey, resourceSubscriptionKey{serverID: serverID, uri: uri})
		r.mu.Unlock()
	}
	await, err := startUnsubscribe(ctx)
	r.submitMu.Unlock()
	if err != nil {
		return err
	}
	return await()
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/resource-subscriptions.ts  McpResourceSubscriptionRegistry.dispatch
// -------------------------------------------------------------------------
// Go 的泛型约束不能读取结构体字段，由分发方传入事件键。
func (r *McpResourceSubscriptionRegistry[TEvent]) Dispatch(serverID, uri string, event TEvent) {
	if notify := r.SnapshotDispatch(serverID, uri, event); notify != nil {
		notify()
	}
}

// SnapshotDispatch 捕获事件到达时的监听器。每个监听器独立执行，对应 TS 不等待监听器返回的 Promise。
func (r *McpResourceSubscriptionRegistry[TEvent]) SnapshotDispatch(serverID, uri string, event TEvent) func() {
	r.mu.Lock()
	entries := slices.Clone(r.entriesByKey[resourceSubscriptionKey{serverID: serverID, uri: uri}])
	r.mu.Unlock()
	if len(entries) == 0 {
		return nil
	}
	return func() {
		for _, entry := range entries {
			if entry.listener != nil {
				go r.dispatchEntry(entry, event)
			}
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/resource-subscriptions.ts  McpResourceSubscriptionRegistry.dispatch
// -------------------------------------------------------------------------
// 单独调用每个 Go 监听器，使 panic 与返回错误都按原语义记录且不影响后续监听器。
func (r *McpResourceSubscriptionRegistry[TEvent]) dispatchEntry(entry *resourceSubscriptionEntry[TEvent], event TEvent) {
	defer func() {
		if value := recover(); value != nil && r.diagnostics != nil {
			r.diagnostics.Record(r.logPrefix+" mcp.subscribeResource listener threw:", fmt.Errorf("%v", value))
		}
	}()
	if err := entry.listener(event); err != nil && r.diagnostics != nil {
		r.diagnostics.Record(r.logPrefix+" mcp.subscribeResource listener threw:", err)
	}
}

func (r *McpResourceSubscriptionRegistry[TEvent]) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.entriesByKey)
}
