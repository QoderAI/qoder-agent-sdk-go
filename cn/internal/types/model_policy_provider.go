package types

import (
	"encoding/json"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type SDKControlGetModelPolicyRequest = protocol.SDKControlGetModelPolicyRequest
type SDKControlGetModelPolicyResponse = protocol.SDKControlGetModelPolicyResponse

// SDKCapabilities 宣告 SDK 支持的能力。ModelPolicy 为 pull 时 CLI 会在每次 LLM 调用前请求策略。
type SDKCapabilities struct {
	ModelPolicy *ModelPolicyPull `json:"modelPolicy,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/model-policy-provider.ts  SDKCapabilities.modelPolicy
// -------------------------------------------------------------------------
// 用固定判别值表示 pull，nil 表示未宣告该能力。
type ModelPolicyPull = utils.Literal[modelPolicyPull]
type modelPolicyPull struct{}

func (modelPolicyPull) JSONLiteral() string { return `"pull"` }

// ModelPolicyContext 是 CLI 发来模型策略请求时交给宿主的元数据与最新的实时模型列表。
type ModelPolicyContext struct {
	Purpose         QoderModelPurpose
	SessionID       string
	TurnIndex       int     // TurnIndex 是从 0 开始的当前会话轮次。
	AgentID         *string // AgentID 在主会话及旧版 CLI 中可缺省。
	AgentType       *string // AgentType 是稳定的子 agent 类型。
	ResolvedModel   *string // ResolvedModel 是 CLI 调用宿主前已选出的模型。
	AvailableModels []ModelInfo
}

// ModelPolicyParameters 接收已知的模型参数和宿主添加的参数。
type ModelPolicyParameters struct {
	ContextWindow   *int                       `json:"contextWindow,omitempty"`   // ContextWindow 是所选模型的上下文窗口 token 数。
	ReasoningEffort *string                    `json:"reasoningEffort,omitempty"` // ReasoningEffort 是所选模型声明的推理级别。
	OuterProvider   *string                    `json:"outerProvider,omitempty"`   // OuterProvider 必须匹配所选模型的目录条目。
	Extra           map[string]json.RawMessage `json:"-"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/model-policy-provider.ts  ModelPolicyParameters
// -------------------------------------------------------------------------
// 将 Record 的动态参数和具名字段编解码为同层的 JSON 对象。
var modelPolicyParameterKeys = [...]string{"contextWindow", "reasoningEffort", "outerProvider"}

func (parameters ModelPolicyParameters) MarshalJSON() ([]byte, error) {
	type fields ModelPolicyParameters
	return utils.MarshalJSONObjectWithExtra(fields(parameters), parameters.Extra, modelPolicyParameterKeys[:]...)
}

func (parameters *ModelPolicyParameters) UnmarshalJSON(data []byte) error {
	type fields ModelPolicyParameters
	var decoded fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &decoded, modelPolicyParameterKeys[:]...)
	if err != nil {
		return err
	}
	decoded.Extra = extra
	*parameters = ModelPolicyParameters(decoded)
	return nil
}

type ModelPolicyResult struct {
	Model      ModelPolicyModel       // Model 是平台模型标识或带凭据的 BYOK 配置。
	Parameters *ModelPolicyParameters // Parameters 只作用于当前模型请求。
	TaskID     *string                // TaskID 作为推理请求的 task_id，用于模型路由。CLI 内部任务保留各自原值。
	SubTask    *string                // SubTask 作为 business.sub_task，用于计费与分析。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/model-policy-provider.ts  ModelPolicyResult.model
// -------------------------------------------------------------------------
// 平台标识与自定义配置各自成分支，自定义配置必须有模型标识。
type ModelPolicyModel interface {
	isModelPolicyModel()
}

type ModelPolicyModelID string

type ModelPolicyCustomModel struct {
	CustomModel
	Model string `json:"model"`
}

func (ModelPolicyModelID) isModelPolicyModel()     {}
func (ModelPolicyCustomModel) isModelPolicyModel() {}

// ModelPolicyProvider 在每次 LLM 调用前提供宿主策略。nil 结果表示宿主没有提供策略。
// 回调错误和 SDK 等待超时会交付给 SDK 调用方。
type ModelPolicyProvider func(request ModelPolicyContext) (*ModelPolicyResult, error)
