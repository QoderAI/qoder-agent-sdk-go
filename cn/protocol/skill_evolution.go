package protocol

import "github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"

type SkillEvolutionMode string

const (
	SkillEvolutionModeNative SkillEvolutionMode = "native"
	SkillEvolutionModeCustom SkillEvolutionMode = "custom"
)

type SkillEvolutionGateInput struct {
	SessionID    string  `json:"sessionId"`
	RequestID    *string `json:"requestId,omitempty"`
	RequestSetID *string `json:"requestSetId,omitempty"`
	TurnIndex    int     `json:"turnIndex"`
	CWD          string  `json:"cwd"`
	Prompt       string  `json:"prompt"`
	Response     string  `json:"response"`
}

type SkillEvolutionGateResult struct {
	Run    bool    `json:"run"`
	Reason *string `json:"reason,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/skill-evolution.ts  SerializableSkillEvolutionGenerationOptions.turnComplete.timeoutMs
// -------------------------------------------------------------------------
// Go 使用可选数值表示毫秒数，保留 TS 审查回调超时的小数。
type SerializableSkillEvolutionGenerationOptions struct {
	Enabled        *bool   `json:"enabled,omitempty"`
	Prompt         *string `json:"prompt,omitempty"`
	MaxSuggestions *int    `json:"maxSuggestions,omitempty"`
	TurnComplete   *struct {
		Enabled                *bool                        `json:"enabled,omitempty"`
		ReviewThreshold        *int                         `json:"reviewThreshold,omitempty"`
		ShouldReviewCallbackID *string                      `json:"shouldReviewCallbackId,omitempty"`
		TimeoutMs              *float64                     `json:"timeoutMs,omitempty"`   // TimeoutMs 是审查回调超时的正有限毫秒数。
		OnGateError            *SkillEvolutionGateErrorMode `json:"onGateError,omitempty"` // OnGateError 可为 skip 或 report_failed。
	} `json:"turnComplete,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/skill-evolution.ts  SerializableSkillEvolutionGenerationOptions.turnComplete.onGateError
// -------------------------------------------------------------------------
// SkillEvolutionGateErrorMode 决定如何报告技能审查门控的错误或超时。
type SkillEvolutionGateErrorMode = utils.StringEnum[skillEvolutionGateErrorModeValues]

type skillEvolutionGateErrorModeValues struct{}

func (skillEvolutionGateErrorModeValues) StringEnumValues() []string {
	return []string{"skip", "report_failed"}
}

type SerializableSkillEvolutionConfig struct {
	Requester  utils.Literal[skillEvolutionRequester]       `json:"requester"`
	Mode       SkillEvolutionMode                           `json:"mode"`
	Generation *SerializableSkillEvolutionGenerationOptions `json:"generation,omitempty"`
}

type SerializableEvolutionConfig struct {
	Skill *SerializableSkillEvolutionConfig `json:"skill,omitempty"`
}

type EffectiveSkillEvolutionConfig struct {
	Enabled             bool                                   `json:"enabled"`
	Requester           utils.Literal[skillEvolutionRequester] `json:"requester"`
	Mode                SkillEvolutionMode                     `json:"mode"`
	GenerationEnabled   bool                                   `json:"generationEnabled"`
	TurnCompleteEnabled bool                                   `json:"turnCompleteEnabled"`
	ReviewThreshold     int                                    `json:"reviewThreshold"`
	CooldownMs          int64                                  `json:"cooldownMs"` // CooldownMs 是审查冷却时间，单位毫秒。
	MaxSuggestions      int                                    `json:"maxSuggestions"`
}

type EffectiveEvolutionConfig struct {
	Skill *EffectiveSkillEvolutionConfig `json:"skill,omitempty"`
}

type SkillEvolutionSuggestion struct {
	SkillName  string               `json:"skillName"`
	Action     SkillEvolutionAction `json:"action"` // Action 可为 create 或 update。
	Summary    string               `json:"summary"`
	Confidence float64              `json:"confidence"`
	Rationale  *string              `json:"rationale,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/skill-evolution.ts  SkillEvolutionSuggestion.action
// -------------------------------------------------------------------------
// SkillEvolutionAction 区分创建技能和更新现有技能的建议。
type SkillEvolutionAction = utils.StringEnum[skillEvolutionActionValues]

type skillEvolutionActionValues struct{}

func (skillEvolutionActionValues) StringEnumValues() []string { return []string{"create", "update"} }

func (v *SkillEvolutionSuggestion) UnmarshalJSON(data []byte) error {
	type fields SkillEvolutionSuggestion
	var decoded fields
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &decoded, "action"); err != nil {
		return err
	}
	*v = SkillEvolutionSuggestion(decoded)
	return nil
}

type SkillEvolutionResult struct {
	Status           SkillEvolutionStatus                `json:"status"` // Status 可为 suggested、no_change、skipped 或 failed。
	AttemptID        string                              `json:"attemptId"`
	Reason           *string                             `json:"reason,omitempty"`
	Origin           utils.Literal[skillEvolutionOrigin] `json:"origin"`
	ReviewScore      *float64                            `json:"reviewScore,omitempty"`
	SourceRequestIDs *[]string                           `json:"sourceRequestIds,omitempty"`
	ModelRequestIDs  *[]string                           `json:"modelRequestIds,omitempty"`
	Suggestions      []SkillEvolutionSuggestion          `json:"suggestions"`
	DurationMs       int64                               `json:"durationMs"` // DurationMs 是生成耗时，单位毫秒。
	Usage            *NonNullableUsage                   `json:"usage,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/skill-evolution.ts  SkillEvolutionResult.status
// -------------------------------------------------------------------------
// SkillEvolutionStatus 表示一次技能演进审查的结果。
type SkillEvolutionStatus = utils.StringEnum[skillEvolutionStatusValues]

type skillEvolutionStatusValues struct{}

func (skillEvolutionStatusValues) StringEnumValues() []string {
	return []string{"suggested", "no_change", "skipped", "failed"}
}

func (v *SkillEvolutionResult) UnmarshalJSON(data []byte) error {
	type fields SkillEvolutionResult
	var decoded fields
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &decoded, "status"); err != nil {
		return err
	}
	*v = SkillEvolutionResult(decoded)
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/skill-evolution.ts  SerializableSkillEvolutionConfig, EffectiveSkillEvolutionConfig, SkillEvolutionResult
// -------------------------------------------------------------------------
// 编码固定请求来源与触发来源。
type skillEvolutionRequester struct{}
type skillEvolutionOrigin struct{}

func (skillEvolutionRequester) JSONLiteral() string { return `"sdk"` }
func (skillEvolutionOrigin) JSONLiteral() string    { return `"turn_complete"` }
