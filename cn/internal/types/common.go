package types

import "github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"

// 与 src/types/common.ts 一致，SDK 与协议使用同一组线格式类型。
type (
	UUID                      = protocol.UUID
	Base64ImageSource         = protocol.Base64ImageSource
	UrlImageSource            = protocol.UrlImageSource
	URLImageSource            = protocol.URLImageSource
	ImageSource               = protocol.ImageSource
	ImageContentBlock         = protocol.ImageContentBlock
	ImageBlockParam           = protocol.ImageBlockParam
	ContentBlock              = protocol.ContentBlock
	BetaMessage               = protocol.BetaMessage
	BetaRawMessageStreamEvent = protocol.BetaRawMessageStreamEvent
	BetaUsage                 = protocol.BetaUsage
	BetaStopReason            = protocol.BetaStopReason
	MessageParam              = protocol.MessageParam
	NonNullableUsage          = protocol.NonNullableUsage
	AccountInfo               = protocol.AccountInfo
	UsageAddOnQuotaBucket     = protocol.UsageAddOnQuotaBucket
	UsageInfo                 = protocol.UsageInfo
	UsageOrgResourcePackage   = protocol.UsageOrgResourcePackage
	UsageQuotaBucket          = protocol.UsageQuotaBucket
	SessionCreditsUsage       = protocol.SessionCreditsUsage
	APIKeySource              = protocol.ApiKeySource
	ExitReason                = protocol.ExitReason
	FastModeState             = protocol.FastModeState
	ConfigScope               = protocol.ConfigScope
	SettingSource             = protocol.SettingSource
	SDKAssistantMessageError  = protocol.SDKAssistantMessageError
	SDKStatus                 = protocol.SDKStatus
	EffortLevel               = protocol.EffortLevel
	ThinkingAdaptive          = protocol.ThinkingAdaptive
	ThinkingEnabled           = protocol.ThinkingEnabled
	ThinkingDisabled          = protocol.ThinkingDisabled
	ThinkingConfig            = protocol.ThinkingConfig
	ModelInfo                 = protocol.ModelInfo
	ModelSource               = protocol.ModelSource
	ServerModelJson           = protocol.ServerModelJson
	ServerModelJsonValue      = protocol.ServerModelJsonValue
	ModelStrategy             = protocol.ModelStrategy
	ModelPromotion            = protocol.ModelPromotion
	LocalizedModelText        = protocol.LocalizedModelText
	ModelContextConfig        = protocol.ModelContextConfig
	ModelContextWindowEntry   = protocol.ModelContextWindowEntry
	ModelEffortEntry          = protocol.ModelEffortEntry
	ModelThinkingConfig       = protocol.ModelThinkingConfig
	ModelThinkingDisabled     = protocol.ModelThinkingDisabled
	ModelThinkingEnabled      = protocol.ModelThinkingEnabled
	PluginInfo                = protocol.PluginInfo
	ModelUsage                = protocol.ModelUsage
	SlashCommand              = protocol.SlashCommand
	ToolConfig                = protocol.ToolConfig
	SdkPluginConfig           = protocol.SdkPluginConfig
)

const (
	SettingSourceUser    = protocol.SettingSourceUser
	SettingSourceProject = protocol.SettingSourceProject
	SettingSourceLocal   = protocol.SettingSourceLocal
)
