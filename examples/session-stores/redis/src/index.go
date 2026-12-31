// Package redis provides a Redis-backed implementation of qoder.SessionStore.
package redis

import qoder "github.com/QoderAI/qoder-agent-sdk-go"

// -------------------------------------------------------------------------
// TS 适配层: redis/src/index.ts  RedisSessionStore, RedisSessionStoreOptions
// -------------------------------------------------------------------------
// Go 同包公开声明直接构成入口，在此检查存储及其可选能力。
var (
	_ qoder.SessionStore             = (*RedisSessionStore)(nil)
	_ qoder.SessionStoreLister       = (*RedisSessionStore)(nil)
	_ qoder.SessionStoreDeleter      = (*RedisSessionStore)(nil)
	_ qoder.SessionStoreSubkeyLister = (*RedisSessionStore)(nil)
)
