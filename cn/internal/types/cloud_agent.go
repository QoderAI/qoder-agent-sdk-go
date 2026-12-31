package types

import (
	"encoding/json"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type BetaManagedAgentsModel = string

type BetaManagedAgentsAgentToolName string

const (
	BetaManagedAgentsAgentToolBash      BetaManagedAgentsAgentToolName = "bash"
	BetaManagedAgentsAgentToolWrite     BetaManagedAgentsAgentToolName = "write"
	BetaManagedAgentsAgentToolGlob      BetaManagedAgentsAgentToolName = "glob"
	BetaManagedAgentsAgentToolWebFetch  BetaManagedAgentsAgentToolName = "web_fetch"
	BetaManagedAgentsAgentToolRead      BetaManagedAgentsAgentToolName = "read"
	BetaManagedAgentsAgentToolEdit      BetaManagedAgentsAgentToolName = "edit"
	BetaManagedAgentsAgentToolGrep      BetaManagedAgentsAgentToolName = "grep"
	BetaManagedAgentsAgentToolWebSearch BetaManagedAgentsAgentToolName = "web_search"
)

// BetaManagedAgentsAgentToolset20260401Params 配置 Cloud API 支持的内置工具集。
type BetaManagedAgentsAgentToolset20260401Params struct {
	Type         utils.Literal[cloudToolsetType]   `json:"type"`
	EnabledTools *[]BetaManagedAgentsAgentToolName `json:"enabled_tools,omitempty"`
}

// BetaManagedAgentsURLMCPServerParams 配置基于 URL 的 MCP 服务连接。
type BetaManagedAgentsURLMCPServerParams struct {
	Name string                      `json:"name"` // Name 是服务的唯一名称。
	Type utils.Literal[cloudURLType] `json:"type"`
	URL  string                      `json:"url"` // URL 是服务的端点。
}

type BetaManagedAgentsCustomSkillParams struct {
	SkillID string                        `json:"skill_id"` // SkillID 是带标签的自定义技能标识。
	Type    utils.Literal[cloudSkillType] `json:"type"`
}

// BetaManagedAgentsSkillParams 指定会话容器加载的技能。
type BetaManagedAgentsSkillParams = BetaManagedAgentsCustomSkillParams

// -------------------------------------------------------------------------
// TS 适配层: src/types/cloud-agent.ts  AgentCreateParams, SessionCreateParams
// -------------------------------------------------------------------------
// 允许 null 的可选字符串以原始 JSON 保留缺省、null、空串三种状态。
type CloudNullableString json.RawMessage

func (value CloudNullableString) MarshalJSON() ([]byte, error) {
	if len(value) == 0 {
		return []byte("null"), nil
	}
	var text *string
	if err := json.Unmarshal(value, &text); err != nil {
		return nil, err
	}
	return value, nil
}

func (value *CloudNullableString) UnmarshalJSON(data []byte) error {
	var text *string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	*value = append(CloudNullableString(nil), data...)
	return nil
}

type AgentCreateParams struct {
	Model       BetaManagedAgentsModel                         `json:"model"`                 // Model 是模型标识。
	Name        string                                         `json:"name"`                  // Name 是 agent 显示名称。
	Description CloudNullableString                            `json:"description,omitempty"` // Description 是可选描述，接受 JSON 字符串或 null。
	McpServers  *[]BetaManagedAgentsURLMCPServerParams         `json:"mcp_servers,omitempty"`
	Metadata    *map[string]string                             `json:"metadata,omitempty"`
	Skills      *[]BetaManagedAgentsSkillParams                `json:"skills,omitempty"`
	System      CloudNullableString                            `json:"system,omitempty"` // System 是系统提示词，接受 JSON 字符串或 null。
	Tools       *[]BetaManagedAgentsAgentToolset20260401Params `json:"tools,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/cloud-agent.ts  CloudAgentReference, CloudSessionReference, CloudAgentOptions
// -------------------------------------------------------------------------
// 将互斥的复用和创建参数放入各自分支。
type CloudAgentReference interface {
	isCloudAgentReference()
}

type CloudAgentExistingReference struct {
	ID string `json:"id"`
}

type CloudAgentCreateReference struct {
	Create AgentCreateParams `json:"create"`
}

func (CloudAgentExistingReference) isCloudAgentReference() {}
func (CloudAgentCreateReference) isCloudAgentReference()   {}

// BetaManagedAgentsFileResourceParams 将 Files API 上传的文件挂载到会话容器中。
type BetaManagedAgentsFileResourceParams struct {
	FileID string                       `json:"file_id"`
	Type   utils.Literal[cloudFileType] `json:"type"`
	Path   *string                      `json:"path,omitempty"` // Path 是容器内挂载路径。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/cloud-agent.ts  BetaManagedAgentsAgentToolset20260401Params, BetaManagedAgentsURLMCPServerParams, BetaManagedAgentsCustomSkillParams, BetaManagedAgentsFileResourceParams
// -------------------------------------------------------------------------
// 固定判别值由具体类型编码。
type cloudToolsetType struct{}
type cloudURLType struct{}
type cloudSkillType struct{}
type cloudFileType struct{}

func (cloudToolsetType) JSONLiteral() string { return `"agent_toolset_20260401"` }
func (cloudURLType) JSONLiteral() string     { return `"url"` }
func (cloudSkillType) JSONLiteral() string   { return `"custom"` }
func (cloudFileType) JSONLiteral() string    { return `"file"` }

type CloudSessionResource = BetaManagedAgentsFileResourceParams

type SessionCreateParams struct {
	Agent          string                  `json:"agent"`          // Agent 是 agent 标识。
	EnvironmentID  string                  `json:"environment_id"` // EnvironmentID 选择容器配置。
	Resources      *[]CloudSessionResource `json:"resources,omitempty"`
	Title          CloudNullableString     `json:"title,omitempty"`     // Title 是会话标题，接受 JSON 字符串或 null。
	VaultIDs       *[]string               `json:"vault_ids,omitempty"` // VaultIDs 指向存储的凭据。
	MemoryStoreIDs *[]string               `json:"memory_store_ids,omitempty"`
}

// CloudSessionCreateParams 对应 SessionCreateParams 省去 agent 后的参数。
type CloudSessionCreateParams struct {
	EnvironmentID  string                  `json:"environment_id"`
	Resources      *[]CloudSessionResource `json:"resources,omitempty"`
	Title          CloudNullableString     `json:"title,omitempty"` // Title 接受 JSON 字符串或 null。
	VaultIDs       *[]string               `json:"vault_ids,omitempty"`
	MemoryStoreIDs *[]string               `json:"memory_store_ids,omitempty"`
}

type CloudSessionExistingReference struct {
	ID string `json:"id"`
}

type CloudSessionCreateReference struct {
	Create CloudSessionCreateParams `json:"create"`
}

type CloudSessionReference interface {
	isCloudSessionReference()
}

func (CloudSessionExistingReference) isCloudSessionReference() {}
func (CloudSessionCreateReference) isCloudSessionReference()   {}

type CloudAgentStreamOptions struct {
	AfterID              *string // AfterID 用 Last-Event-ID 指定 SSE 重放的起点。
	DeltaFlushIntervalMs *int    // Deprecated: Cloud API 拒绝此选项。
}

type CloudAgentOptions interface {
	isCloudAgentOptions()
}

type CloudAgentExistingSessionOptions struct {
	Session CloudSessionExistingReference // Session 已选定使用的 agent。
	Stream  *CloudAgentStreamOptions
}

type CloudAgentNewSessionOptions struct {
	Agent   CloudAgentReference         // Agent 可复用或在启动会话前创建。
	Session CloudSessionCreateReference // Session 的创建参数必须包含环境 ID。
	Stream  *CloudAgentStreamOptions
}

func (CloudAgentExistingSessionOptions) isCloudAgentOptions() {}
func (CloudAgentNewSessionOptions) isCloudAgentOptions()      {}
