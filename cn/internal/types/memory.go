package types

import (
	"context"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type EffectiveMemoryConfig = protocol.EffectiveMemoryConfig
type MemoryConsumptionFile = protocol.MemoryConsumptionFile
type MemoryConsumptionResult = protocol.MemoryConsumptionResult
type MemoryGenerationGateInput = protocol.MemoryGenerationGateInput
type MemoryGenerationGateResult = protocol.MemoryGenerationGateResult
type MemoryGenerationResult = protocol.MemoryGenerationResult
type MemoryGenerationFailedFile = protocol.MemoryGenerationFailedFile
type MemoryMode = protocol.MemoryMode
type MemoryRoot = protocol.MemoryRoot
type MemoryRootAccess = protocol.MemoryRootAccess
type SerializableMemoryConfig = protocol.SerializableMemoryConfig
type SerializableMemoryConsumptionOptions = protocol.SerializableMemoryConsumptionOptions
type SerializableMemoryGenerationOptions = protocol.SerializableMemoryGenerationOptions

// -------------------------------------------------------------------------
// TS 适配层: src/types/memory.ts  MemoryShouldGenerate
// -------------------------------------------------------------------------
// MemoryShouldGenerate 由宿主在 TurnComplete 生成开始前决定。首位 ctx 承接 TS options 中唯一的 signal。
type MemoryShouldGenerate func(ctx context.Context, input MemoryGenerationGateInput) (MemoryGenerationGateResult, error)

type MemoryGenerationOptions struct {
	Enabled      *bool                              // Enabled 缺省为 true，启用自动和主动生成。
	Roots        *[]MemoryRoot                      // Roots 为主 agent 和后台 agent 提供记忆目录。省略时使用 CLI 默认值。
	Prompt       *string                            // Prompt 缺省时使用 CLI 的生成提示。
	TurnComplete *MemoryGenerationTurnComplete      // TurnComplete 控制由实际 TurnComplete 触发的生成。
	OnResult     func(MemoryGenerationResult) error // OnResult 接收每次已完成的生成结果和相应状态。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/memory.ts  MemoryGenerationOptions.turnComplete.timeoutMs
// -------------------------------------------------------------------------
// Go 使用可选整数表示毫秒数。
type MemoryGenerationTurnComplete struct {
	Enabled        *bool                // Enabled 在生成开启时缺省为 true。
	ShouldGenerate MemoryShouldGenerate // ShouldGenerate 缺省时只使用 CLI 内置判断。
	TimeoutMs      *float64             // TimeoutMs 是宿主回调超时的正有限毫秒数。CLI 默认 10 秒。
	OnGateError    *string              // OnGateError 可为 skip 或 report_failed，缺省为 skip。
}

type MemoryConsumptionOptions struct {
	Enabled     *bool                               // Enabled 缺省为 true。
	Files       *[]MemoryConsumptionFile            // Files 按顺序注入以替换 CLI 自动记忆，保留静态指令。省略时使用 CLI 原生行为。
	MaxTokens   *int                                // MaxTokens 是显式文件共用的 token 预算，省略时由 CLI 决定。
	Overflow    *string                             // Overflow 可为 truncate 或 fail_query，缺省为 truncate。
	FailureMode *string                             // FailureMode 缺省为 best_effort，fail_query 仅在必需文件失败时终止查询。
	OnResult    func(MemoryConsumptionResult) error // OnResult 接收初始化或刷新后的文件级状态。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/memory.ts  MemoryOptions
// -------------------------------------------------------------------------
// 以具名分支区分关闭、原生和自定义模式。原生模式只允许范围开关和结果回调。
type MemoryOptions interface {
	isMemoryOptions()
}

type DisabledMemoryOptions struct{}

type NativeMemoryOptions struct {
	ProjectScope *bool // ProjectScope 缺省为 true。
	UserScope    *bool // UserScope 缺省为 true。
	Generation   *NativeMemoryGenerationOptions
	Consumption  *NativeMemoryConsumptionOptions
}

type NativeMemoryGenerationOptions struct {
	OnResult func(MemoryGenerationResult) error
}

type NativeMemoryConsumptionOptions struct {
	OnResult func(MemoryConsumptionResult) error
}

type CustomMemoryOptions struct {
	ProjectScope *bool                     // ProjectScope 缺省为 true。
	UserScope    *bool                     // UserScope 缺省为 true。
	Generation   *MemoryGenerationOptions  // Generation 省略时沿用 CLI 生成默认值。
	Consumption  *MemoryConsumptionOptions // Consumption 省略时沿用 CLI 加载默认值。
}

func (DisabledMemoryOptions) isMemoryOptions() {}
func (NativeMemoryOptions) isMemoryOptions()   {}
func (CustomMemoryOptions) isMemoryOptions()   {}

type MemoryRuntimeCallbacks struct {
	ShouldGenerateCallbacks map[string]MemoryShouldGenerate
	OnGenerationResult      func(MemoryGenerationResult) error
	OnConsumptionResult     func(MemoryConsumptionResult) error
}
