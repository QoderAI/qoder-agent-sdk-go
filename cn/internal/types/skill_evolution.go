package types

import (
	"context"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type SkillEvolutionMode = protocol.SkillEvolutionMode

const MAX_SKILL_EVOLUTION_REVIEW_THRESHOLD = 10

type EffectiveEvolutionConfig = protocol.EffectiveEvolutionConfig
type EffectiveSkillEvolutionConfig = protocol.EffectiveSkillEvolutionConfig
type SkillEvolutionGateInput = protocol.SkillEvolutionGateInput
type SkillEvolutionGateResult = protocol.SkillEvolutionGateResult
type SkillEvolutionResult = protocol.SkillEvolutionResult
type SerializableEvolutionConfig = protocol.SerializableEvolutionConfig
type SerializableSkillEvolutionConfig = protocol.SerializableSkillEvolutionConfig
type SkillEvolutionSuggestion = protocol.SkillEvolutionSuggestion

// -------------------------------------------------------------------------
// TS 适配层: src/types/skill-evolution.ts  SkillEvolutionShouldReview
// -------------------------------------------------------------------------
// SkillEvolutionShouldReview 是宿主的技能审查决策。首位 ctx 承接 TS options 中唯一的 signal。
type SkillEvolutionShouldReview func(ctx context.Context, input SkillEvolutionGateInput) (SkillEvolutionGateResult, error)

type SkillEvolutionGenerationOptions struct {
	Enabled        *bool
	Prompt         *string
	MaxSuggestions *int
	TurnComplete   *SkillEvolutionTurnComplete
	OnResult       func(SkillEvolutionResult) error
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/skill-evolution.ts  SkillEvolutionGenerationOptions.turnComplete.timeoutMs
// -------------------------------------------------------------------------
// Go 使用可选整数表示毫秒数。
type SkillEvolutionTurnComplete struct {
	Enabled         *bool
	ReviewThreshold *int // ReviewThreshold 是 1 至 10 的整数，缺省为 5。
	ShouldReview    SkillEvolutionShouldReview
	TimeoutMs       *float64 // TimeoutMs 是审查回调超时的正有限毫秒数。
	OnGateError     *string  // OnGateError 可为 skip 或 report_failed。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/skill-evolution.ts  SkillEvolutionOptions
// -------------------------------------------------------------------------
// 原生分支只暴露 TS Pick 选择的字段，自定义分支支持完整生成选项。
type SkillEvolutionOptions interface {
	isSkillEvolutionOptions()
}

type NativeSkillEvolutionOptions struct {
	Generation *NativeSkillEvolutionGenerationOptions
}

type NativeSkillEvolutionGenerationOptions struct {
	Enabled      *bool
	OnResult     func(SkillEvolutionResult) error
	TurnComplete *NativeSkillEvolutionTurnComplete
}

type NativeSkillEvolutionTurnComplete struct {
	ReviewThreshold *int // ReviewThreshold 是 1 至 10 的整数，缺省为 5。
}

type CustomSkillEvolutionOptions struct {
	Generation *SkillEvolutionGenerationOptions
}

func (NativeSkillEvolutionOptions) isSkillEvolutionOptions() {}
func (CustomSkillEvolutionOptions) isSkillEvolutionOptions() {}

type EvolutionOptions struct {
	Skill SkillEvolutionOptions
}

type SkillEvolutionRuntimeCallbacks struct {
	ShouldReviewCallbacks map[string]SkillEvolutionShouldReview
	OnResult              func(SkillEvolutionResult) error
}

type PreparedSkillEvolutionOptions struct {
	Config    *SerializableSkillEvolutionConfig
	Callbacks *SkillEvolutionRuntimeCallbacks
}
