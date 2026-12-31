package types

import (
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// SDK 入口的控制类型引用协议声明。
type (
	QoderModelPurpose                        = protocol.QoderModelPurpose
	SDKControlRequest                        = protocol.SDKControlRequest
	SDKControlResponse                       = protocol.SDKControlResponse
	SDKControlCancelRequest                  = protocol.SDKControlCancelRequest
	SDKControlInterruptRequest               = protocol.SDKControlInterruptRequest
	SDKControlInterruptResponse              = protocol.SDKControlInterruptResponse
	SDKControlPermissionRequest              = protocol.SDKControlPermissionRequest
	SDKControlInitializeRequest              = protocol.SDKControlInitializeRequest
	SDKControlResolveSessionArtifactsRequest = protocol.SDKControlResolveSessionArtifactsRequest
	SDKControlSetPermissionModeRequest       = protocol.SDKControlSetPermissionModeRequest
	SDKControlSetModelRequest                = protocol.SDKControlSetModelRequest
	SDKPlanModeSnapshot                      = protocol.SDKPlanModeSnapshot
	SDKControlSetPlanModeRequest             = protocol.SDKControlSetPlanModeRequest
	SDKControlSetPlanModeResponse            = protocol.SDKControlSetPlanModeResponse
	SDKControlGetPlanModeRequest             = protocol.SDKControlGetPlanModeRequest
	SDKControlGetPlanModeResponse            = protocol.SDKControlGetPlanModeResponse
	SDKControlResumeGoalRequest              = protocol.SDKControlResumeGoalRequest
	SDKControlResumeGoalResponse             = protocol.SDKControlResumeGoalResponse
	SDKControlSetGoalRequest                 = protocol.SDKControlSetGoalRequest
	SDKControlSetGoalResponse                = protocol.SDKControlSetGoalResponse
	SDKControlSetGoalMaxTurnsRequest         = protocol.SDKControlSetGoalMaxTurnsRequest
	SDKControlSetGoalMaxTurnsResponse        = protocol.SDKControlSetGoalMaxTurnsResponse
	SDKControlGetGoalRequest                 = protocol.SDKControlGetGoalRequest
	SDKControlGetGoalResponse                = protocol.SDKControlGetGoalResponse
	SDKControlClearGoalRequest               = protocol.SDKControlClearGoalRequest
	SDKControlClearGoalResponse              = protocol.SDKControlClearGoalResponse
	SDKGoalSnapshot                          = protocol.SDKGoalSnapshot
	SDKGoalStatus                            = protocol.SDKGoalStatus
	SDKControlGenerateSessionTitleRequest    = protocol.SDKControlGenerateSessionTitleRequest
	SDKControlGenerateSessionTitleResponse   = protocol.SDKControlGenerateSessionTitleResponse
	SideQuestionHistoryEntry                 = protocol.SideQuestionHistoryEntry
	AskSideQuestionOptions                   = protocol.AskSideQuestionOptions
	SideQuestionRefusalFallback              = protocol.SideQuestionRefusalFallback
	SideQuestionResult                       = protocol.SideQuestionResult
	SDKControlSideQuestionRequest            = protocol.SDKControlSideQuestionRequest
	SDKControlSideQuestionResponse           = protocol.SDKControlSideQuestionResponse
	SDKControlAddDirectoriesRequest          = protocol.SDKControlAddDirectoriesRequest
	SDKControlAddDirectoriesResponse         = protocol.SDKControlAddDirectoriesResponse
	// GetModelPolicy 和 BYOK 请求别名由同包的 model_policy_provider.go、byok.go 同时提供。
	SDKControlSetMaxThinkingTokensRequest       = protocol.SDKControlSetMaxThinkingTokensRequest
	SDKControlMcpStatusRequest                  = protocol.SDKControlMcpStatusRequest
	SDKControlGetContextUsageRequest            = protocol.SDKControlGetContextUsageRequest
	SDKControlGetUsageInfoRequest               = protocol.SDKControlGetUsageInfoRequest
	SDKControlGetUsageInfoResponse              = protocol.SDKControlGetUsageInfoResponse
	SDKControlAccountInfoRequest                = protocol.SDKControlAccountInfoRequest
	SDKHookCallbackRequest                      = protocol.SDKHookCallbackRequest
	SDKControlMcpMessageRequest                 = protocol.SDKControlMcpMessageRequest
	SDKControlRewindFilesRequest                = protocol.SDKControlRewindFilesRequest
	SDKControlRewindRequest                     = protocol.SDKControlRewindRequest
	SDKControlCancelAsyncMessageRequest         = protocol.SDKControlCancelAsyncMessageRequest
	SDKControlSeedReadStateRequest              = protocol.SDKControlSeedReadStateRequest
	SDKControlMcpSetServersRequest              = protocol.SDKControlMcpSetServersRequest
	SDKControlReloadPluginsRequest              = protocol.SDKControlReloadPluginsRequest
	SDKControlReloadSkillsRequest               = protocol.SDKControlReloadSkillsRequest
	SDKControlGetSkillsDialogRequest            = protocol.SDKControlGetSkillsDialogRequest
	SDKControlMcpReconnectRequest               = protocol.SDKControlMcpReconnectRequest
	SDKControlMcpToggleRequest                  = protocol.SDKControlMcpToggleRequest
	SDKControlApplyFlagSettingsRequest          = protocol.SDKControlApplyFlagSettingsRequest
	SDKControlGetSettingsRequest                = protocol.SDKControlGetSettingsRequest
	SDKControlElicitationRequest                = protocol.SDKControlElicitationRequest
	SDKControlEndSessionRequest                 = protocol.SDKControlEndSessionRequest
	SDKControlChannelEnableRequest              = protocol.SDKControlChannelEnableRequest
	SDKControlEnableRemoteProjectionRequest     = protocol.SDKControlEnableRemoteProjectionRequest
	SDKControlDisableRemoteProjectionRequest    = protocol.SDKControlDisableRemoteProjectionRequest
	SDKControlMcpInjectTokenRequest             = protocol.SDKControlMcpInjectTokenRequest
	SDKControlMcpAuthenticateRequest            = protocol.SDKControlMcpAuthenticateRequest
	SDKControlMcpOAuthCallbackUrlRequest        = protocol.SDKControlMcpOAuthCallbackUrlRequest
	SDKControlMcpClearAuthRequest               = protocol.SDKControlMcpClearAuthRequest
	SDKControlRequestInner                      = protocol.SDKControlRequestInner
	SDKControlInitializeResponse                = protocol.SDKControlInitializeResponse
	SDKControlGetContextUsageResponse           = protocol.SDKControlGetContextUsageResponse
	SDKControlReloadPluginsResponse             = protocol.SDKControlReloadPluginsResponse
	SDKControlReloadSkillsResponse              = protocol.SDKControlReloadSkillsResponse
	SDKControlGetSkillsDialogResponse           = protocol.SDKControlGetSkillsDialogResponse
	SDKSkillManagementRow                       = protocol.SDKSkillManagementRow
	SkillOverrideState                          = protocol.SkillOverrideState
	SDKControlListPluginsRequest                = protocol.SDKControlListPluginsRequest
	SDKControlListPluginsResponse               = protocol.SDKControlListPluginsResponse
	SDKControlStopTaskRequest                   = protocol.SDKControlStopTaskRequest
	SDKControlBackgroundTasksRequest            = protocol.SDKControlBackgroundTasksRequest
	SDKControlBackgroundTasksResponse           = protocol.SDKControlBackgroundTasksResponse
	SDKControlMemoryShouldGenerateRequest       = protocol.SDKControlMemoryShouldGenerateRequest
	SDKControlFlushMemoryRequest                = protocol.SDKControlFlushMemoryRequest
	SDKControlRefreshMemoryRequest              = protocol.SDKControlRefreshMemoryRequest
	SDKControlSkillEvolutionShouldReviewRequest = protocol.SDKControlSkillEvolutionShouldReviewRequest
	SDKControlFlushSkillEvolutionRequest        = protocol.SDKControlFlushSkillEvolutionRequest
	SDKControlMcpStatusResponse                 = protocol.SDKControlMcpStatusResponse
	SDKControlMcpSetServersResponse             = protocol.SDKControlMcpSetServersResponse
	SDKKeepAliveMessage                         = protocol.SDKKeepAliveMessage
	StdoutMessage                               = protocol.StdoutMessage
	ControlMcpServerConfig                      = protocol.ControlMcpServerConfig
)

// FetchJobTokenWireRequest 是 CLI 发给宿主的一次作业令牌请求。
type FetchJobTokenWireRequest struct {
	Subtype   utils.Literal[FetchJobTokenWireRequest] `json:"subtype"`
	Reason    JobTokenReason                          `json:"reason"`
	SessionID *string                                 `json:"session_id,omitempty"`
}

func (FetchJobTokenWireRequest) JSONLiteral() string { return `"fetch_job_token"` }

type FetchJobTokenWireResponse struct {
	Token     string   `json:"token"`
	ExpiresAt *float64 `json:"expires_at,omitempty"` // Unix 毫秒时间戳。
}

// FetchServiceAccountTokenWireRequest 是 CLI 携带所需权限范围发送的服务账号令牌请求。
type FetchServiceAccountTokenWireRequest struct {
	Subtype        utils.Literal[FetchServiceAccountTokenWireRequest] `json:"subtype"`
	Reason         JobTokenReason                                     `json:"reason"`
	RequiredScopes []string                                           `json:"required_scopes"`
	SessionID      *string                                            `json:"session_id,omitempty"`
}

func (FetchServiceAccountTokenWireRequest) JSONLiteral() string {
	return `"fetch_service_account_token"`
}

type FetchServiceAccountTokenWireResponse struct {
	Token     string   `json:"token"`
	ExpiresAt *float64 `json:"expires_at,omitempty"` // Unix 毫秒时间戳。
}
