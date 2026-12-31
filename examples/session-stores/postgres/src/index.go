// Package postgres provides a PostgreSQL-backed implementation of qoder.SessionStore.
package postgres

import qoder "github.com/QoderAI/qoder-agent-sdk-go"

// -------------------------------------------------------------------------
// TS 适配层: postgres/src/index.ts  PostgresSessionStore, PostgresSessionStoreOptions
// -------------------------------------------------------------------------
// Go 同包公开声明直接构成入口，在此检查存储及其可选能力。
var (
	_ qoder.SessionStore             = (*PostgresSessionStore)(nil)
	_ qoder.SessionStoreLister       = (*PostgresSessionStore)(nil)
	_ qoder.SessionStoreDeleter      = (*PostgresSessionStore)(nil)
	_ qoder.SessionStoreSubkeyLister = (*PostgresSessionStore)(nil)
)
