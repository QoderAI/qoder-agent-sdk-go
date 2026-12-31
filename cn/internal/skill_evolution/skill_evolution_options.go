package skill_evolution

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/skill-evolution/skill-evolution-options.ts  assertNonEmptyString, assertCallback
// -------------------------------------------------------------------------
// Go 的字段类型约束字符串和回调的类型，运行时只检查 TS 对字符串内容的限制。
func assertNonEmptyString(value, field string) error {
	if strings.Trim(value, utils.ECMAScriptWhitespace) == "" {
		return fmt.Errorf("%s must be a non-empty string", field)
	}
	return nil
}

func prepareReviewThreshold(value *int) (*int, error) {
	if value != nil && (*value < 1 || *value > types.MAX_SKILL_EVOLUTION_REVIEW_THRESHOLD) {
		return nil, fmt.Errorf(
			"options.evolution.skill.generation.turnComplete.reviewThreshold "+
				"must be an integer between 1 and %d",
			types.MAX_SKILL_EVOLUTION_REVIEW_THRESHOLD,
		)
	}
	return utils.ClonePointer(value), nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/skill-evolution/skill-evolution-options.ts  prepareGeneration
// -------------------------------------------------------------------------
// 为已冻结协议结构中的匿名字段命名，方便原生分支和自定义分支构建相同的配置字段。
type serializableTurnComplete = struct {
	Enabled                *bool                                 `json:"enabled,omitempty"`
	ReviewThreshold        *int                                  `json:"reviewThreshold,omitempty"`
	ShouldReviewCallbackID *string                               `json:"shouldReviewCallbackId,omitempty"`
	TimeoutMs              *float64                              `json:"timeoutMs,omitempty"`
	OnGateError            *protocol.SkillEvolutionGateErrorMode `json:"onGateError,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/skill-evolution/skill-evolution-options.ts  prepareGeneration
// -------------------------------------------------------------------------
// TS 返回对象的配置和回调分别交给 Go 调用方，并以 error 传播校验失败。
func prepareGeneration(input *types.SkillEvolutionGenerationOptions) (
	*protocol.SerializableSkillEvolutionGenerationOptions,
	*types.SkillEvolutionRuntimeCallbacks,
	error,
) {
	callbacks := &types.SkillEvolutionRuntimeCallbacks{
		ShouldReviewCallbacks: make(map[string]types.SkillEvolutionShouldReview),
	}
	if input == nil {
		return nil, callbacks, nil
	}

	if input.Prompt != nil {
		if err := assertNonEmptyString(
			*input.Prompt,
			"options.evolution.skill.generation.prompt",
		); err != nil {
			return nil, nil, err
		}
	}
	if input.MaxSuggestions != nil && (*input.MaxSuggestions < 1 || *input.MaxSuggestions > 10) {
		return nil, nil, errors.New(
			"options.evolution.skill.generation.maxSuggestions must be an integer between 1 and 10",
		)
	}

	var turnComplete *serializableTurnComplete
	generationEnabled := input.Enabled == nil || *input.Enabled
	if inputTurnComplete := input.TurnComplete; inputTurnComplete != nil {
		reviewThreshold, err := prepareReviewThreshold(inputTurnComplete.ReviewThreshold)
		if err != nil {
			return nil, nil, err
		}
		if v := inputTurnComplete.TimeoutMs; v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0) || *v <= 0) {
			return nil, nil, errors.New(
				"options.evolution.skill.generation.turnComplete.timeoutMs " +
					"must be a positive finite number",
			)
		}

		var onGateError *protocol.SkillEvolutionGateErrorMode
		if inputTurnComplete.OnGateError != nil {
			mode := protocol.SkillEvolutionGateErrorMode(*inputTurnComplete.OnGateError)
			if mode != "skip" && mode != "report_failed" {
				return nil, nil, errors.New(
					"options.evolution.skill.generation.turnComplete.onGateError " +
						`must be "skip" or "report_failed"`,
				)
			}
			onGateError = &mode
		}
		var callbackID *string
		if inputTurnComplete.ShouldReview != nil {
			id := "skill_evolution_should_review_0"
			callbacks.ShouldReviewCallbacks[id] = inputTurnComplete.ShouldReview
			callbackID = &id
		}

		enabled := inputTurnComplete.Enabled == nil || *inputTurnComplete.Enabled
		turnComplete = &serializableTurnComplete{
			Enabled:                &enabled,
			ReviewThreshold:        reviewThreshold,
			ShouldReviewCallbackID: callbackID,
			TimeoutMs:              utils.ClonePointer(inputTurnComplete.TimeoutMs),
			OnGateError:            onGateError,
		}
		if enabled && !generationEnabled {
			return nil, nil, errors.New(
				"options.evolution.skill.generation.turnComplete " +
					"cannot be enabled when generation.enabled is false",
			)
		}
	}

	callbacks.OnResult = input.OnResult
	return &protocol.SerializableSkillEvolutionGenerationOptions{
		Enabled:        &generationEnabled,
		Prompt:         utils.ClonePointer(input.Prompt),
		MaxSuggestions: utils.ClonePointer(input.MaxSuggestions),
		TurnComplete:   turnComplete,
	}, callbacks, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/skill-evolution/skill-evolution-options.ts  prepareSkillEvolutionOptions
// -------------------------------------------------------------------------
// 用已冻结的具名联合分派原生与自定义模式，静态字段约束替代 JS 形状检查。
func PrepareSkillEvolutionOptions(
	options types.SkillEvolutionOptions,
) (types.PreparedSkillEvolutionOptions, error) {
	switch options := options.(type) {
	case nil:
		return types.PreparedSkillEvolutionOptions{}, nil
	case types.NativeSkillEvolutionOptions:
		return prepareNativeSkillEvolutionOptions(options)
	case *types.NativeSkillEvolutionOptions:
		if options != nil {
			return prepareNativeSkillEvolutionOptions(*options)
		}
	case types.CustomSkillEvolutionOptions:
		return prepareCustomSkillEvolutionOptions(options)
	case *types.CustomSkillEvolutionOptions:
		if options != nil {
			return prepareCustomSkillEvolutionOptions(*options)
		}
	}
	return types.PreparedSkillEvolutionOptions{}, errors.New("options.evolution.skill must be an object")
}

// -------------------------------------------------------------------------
// TS 适配层: src/skill-evolution/skill-evolution-options.ts  prepareSkillEvolutionOptions
// -------------------------------------------------------------------------
// 原生分支单独接收具名类型，值与非空指针共用校验和配置构建。
func prepareNativeSkillEvolutionOptions(
	options types.NativeSkillEvolutionOptions,
) (types.PreparedSkillEvolutionOptions, error) {
	callbacks := &types.SkillEvolutionRuntimeCallbacks{
		ShouldReviewCallbacks: make(map[string]types.SkillEvolutionShouldReview),
	}
	config := &protocol.SerializableSkillEvolutionConfig{Mode: protocol.SkillEvolutionModeNative}
	if generation := options.Generation; generation != nil {
		if turnComplete := generation.TurnComplete; turnComplete != nil {
			reviewThreshold, err := prepareReviewThreshold(turnComplete.ReviewThreshold)
			if err != nil {
				return types.PreparedSkillEvolutionOptions{}, err
			}
			if reviewThreshold != nil {
				config.Generation = &protocol.SerializableSkillEvolutionGenerationOptions{
					TurnComplete: &serializableTurnComplete{ReviewThreshold: reviewThreshold},
				}
			}
		}
		callbacks.OnResult = generation.OnResult
		if generation.Enabled != nil && !*generation.Enabled {
			return types.PreparedSkillEvolutionOptions{Callbacks: callbacks}, nil
		}
	}
	return types.PreparedSkillEvolutionOptions{
		Config:    config,
		Callbacks: callbacks,
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/skill-evolution/skill-evolution-options.ts  prepareSkillEvolutionOptions
// -------------------------------------------------------------------------
// 自定义分支单独接收具名类型，并沿用 prepareGeneration 的返回值。
func prepareCustomSkillEvolutionOptions(
	options types.CustomSkillEvolutionOptions,
) (types.PreparedSkillEvolutionOptions, error) {
	generation, callbacks, err := prepareGeneration(options.Generation)
	if err != nil {
		return types.PreparedSkillEvolutionOptions{}, err
	}
	if generation != nil && !*generation.Enabled {
		return types.PreparedSkillEvolutionOptions{Callbacks: callbacks}, nil
	}
	return types.PreparedSkillEvolutionOptions{
		Config: &protocol.SerializableSkillEvolutionConfig{
			Mode:       protocol.SkillEvolutionModeCustom,
			Generation: generation,
		},
		Callbacks: callbacks,
	}, nil
}
