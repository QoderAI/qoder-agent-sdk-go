package types

import "github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"

// BYOK 目录、保存的配置及每次推理的凭证与 CLI 共用同一套线格式。
type (
	SDKControlGetByokConfigRequest              = protocol.SDKControlGetByokConfigRequest
	SDKControlGetByokConfigResponse             = protocol.SDKControlGetByokConfigResponse
	SDKControlValidateByokModelRequest          = protocol.SDKControlValidateByokModelRequest
	SDKControlValidateByokModelResponse         = protocol.SDKControlValidateByokModelResponse
	SDKControlListByokConfigsRequest            = protocol.SDKControlListByokConfigsRequest
	SDKControlListByokConfigsResponse           = protocol.SDKControlListByokConfigsResponse
	SDKControlCreateByokConfigRequest           = protocol.SDKControlCreateByokConfigRequest
	SDKControlCreateByokConfigResponse          = protocol.SDKControlCreateByokConfigResponse
	SDKControlUpdateByokConfigRequest           = protocol.SDKControlUpdateByokConfigRequest
	SDKControlDeleteByokConfigRequest           = protocol.SDKControlDeleteByokConfigRequest
	SDKControlCheckByokConfigRequest            = protocol.SDKControlCheckByokConfigRequest
	SDKControlCheckByokConfigResponse           = protocol.SDKControlCheckByokConfigResponse
	BYOKModelValidationInput                    = protocol.BYOKModelValidationInput
	CustomModel                                 = protocol.CustomModel
	BYOKLocalizedName                           = protocol.BYOKLocalizedName
	BYOKProviderInfo                            = protocol.BYOKProviderInfo
	BYOKFieldInfo                               = protocol.BYOKFieldInfo
	BYOKModelTypeInfo                           = protocol.BYOKModelTypeInfo
	BYOKModelInfo                               = protocol.BYOKModelInfo
	ByokProtocol                                = protocol.ByokProtocol
	ByokModelConfigInfo                         = protocol.ByokModelConfigInfo
	CustomByokProviderConfigInfo                = protocol.CustomByokProviderConfigInfo
	ByokConfigInfo                              = protocol.ByokConfigInfo
	ByokModelConfigInput                        = protocol.ByokModelConfigInput
	CustomByokProviderThinkingMode              = protocol.CustomByokProviderThinkingMode
	CustomByokProviderReasoningEffortLevel      = protocol.CustomByokProviderReasoningEffortLevel
	CustomByokProviderThinkingCapabilitiesInput = protocol.CustomByokProviderThinkingCapabilitiesInput
	CustomByokProviderModelCapabilitiesInput    = protocol.CustomByokProviderModelCapabilitiesInput
	CustomByokProviderModelInput                = protocol.CustomByokProviderModelInput
	CustomByokProviderConfigInput               = protocol.CustomByokProviderConfigInput
	CreateByokConfigInput                       = protocol.CreateByokConfigInput
	UpdateByokModelConfigInput                  = protocol.UpdateByokModelConfigInput
	UpdateCustomByokProviderConfigInput         = protocol.UpdateCustomByokProviderConfigInput
	UpdateByokConfigInput                       = protocol.UpdateByokConfigInput
	DeleteByokConfigInput                       = protocol.DeleteByokConfigInput
	SetModelPreferencesInput                    = protocol.SetModelPreferencesInput
	CheckByokConfigInput                        = protocol.CheckByokConfigInput
	ByokConfigReference                         = protocol.ByokConfigReference
	ByokConfigCheckResult                       = protocol.ByokConfigCheckResult
)
