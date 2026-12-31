package query

import (
	"context"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/daemon"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/query/daemon-account-queries.ts  DaemonAccountQueryPlane
// -------------------------------------------------------------------------
// daemonAccountQueryPlane 是 daemon 绑定查询的账号级请求入口。
// daemon.Daemon 的具体实现隐式满足此接口。调用方传入请求 context 约束下游 RPC。
// ListPlugins 和 GetUsageInfo 始终经会话控制请求取得，以保留会话插件和用量。
type daemonAccountQueryPlane interface {
	GetModels(context.Context, *daemon.DaemonGetModelsParams) ([]protocol.ModelInfo, error)
	GetByokConfig(context.Context) ([]protocol.BYOKProviderInfo, error)
	ValidateByokModel(context.Context, daemon.DaemonValidateByokModelParams) (bool, error)
	ListByokConfigs(context.Context) ([]protocol.ByokConfigInfo, error)
	CreateByokConfig(context.Context, protocol.CreateByokConfigInput) (protocol.ByokConfigReference, error)
	UpdateByokConfig(context.Context, protocol.UpdateByokConfigInput) error
	DeleteByokConfig(context.Context, protocol.DeleteByokConfigInput) error
	CheckByokConfig(context.Context, protocol.CheckByokConfigInput) (protocol.ByokConfigCheckResult, error)
	AccountInfo(context.Context) (protocol.AccountInfo, error)
}
