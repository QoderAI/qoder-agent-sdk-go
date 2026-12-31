package protocol

import "github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"

// MemoryMode 选择 CLI 原生行为或 SDK 覆盖项。
type MemoryMode string

const (
	MemoryModeNative MemoryMode = "native"
	MemoryModeCustom MemoryMode = "custom"
)

type MemoryRootAccess string

const (
	MemoryRootRead      MemoryRootAccess = "read"
	MemoryRootReadWrite MemoryRootAccess = "read-write"
)

type MemoryRoot struct {
	ID        string            `json:"id"`                  // ID 是提示、初始化和生成结果使用的稳定标识。
	Path      string            `json:"path"`                // Path 位于 qodercli 所在机器。
	Access    *MemoryRootAccess `json:"access,omitempty"`    // Access 缺省为 read-write。
	IndexFile *string           `json:"indexFile,omitempty"` // IndexFile 相对根目录。省略时每个文件均作为内容。
}

type MemoryGenerationGateInput struct {
	SessionID    string  `json:"sessionId"`              // SessionID 是当前 CLI 会话标识。
	RequestID    *string `json:"requestId,omitempty"`    // RequestID 是当前模型请求标识。
	RequestSetID *string `json:"requestSetId,omitempty"` // RequestSetID 是本轮逻辑请求集标识。
	TurnIndex    int     `json:"turnIndex"`              // TurnIndex 是从 1 开始的 TurnComplete 序号。
	CWD          string  `json:"cwd"`                    // CWD 是当前 CLI 工作目录。
	Prompt       string  `json:"prompt"`                 // Prompt 是已完成轮次的用户输入。
	Response     string  `json:"response"`               // Response 是该轮最终助手回复。
}

type MemoryGenerationGateResult struct {
	Run    bool    `json:"run"`              // Run 为 true 时启动生成，否则报告跳过。
	Reason *string `json:"reason,omitempty"` // Reason 可作为面向产品的决策说明。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/memory.ts  SerializableMemoryGenerationOptions.turnComplete.timeoutMs
// -------------------------------------------------------------------------
// Go 使用可选数值表示毫秒数，保留 TS 回调超时的小数。
type SerializableMemoryGenerationOptions struct {
	Enabled      *bool         `json:"enabled,omitempty"` // Enabled 缺省为 true。
	Roots        *[]MemoryRoot `json:"roots,omitempty"`
	Prompt       *string       `json:"prompt,omitempty"`
	TurnComplete *struct {
		Enabled                  *bool                          `json:"enabled,omitempty"`                  // Enabled 在生成启用时缺省为 true。
		ShouldGenerateCallbackID *string                        `json:"shouldGenerateCallbackId,omitempty"` // ShouldGenerateCallbackID 由 SDK 注册并供 CLI 控制协议使用。
		TimeoutMs                *float64                       `json:"timeoutMs,omitempty"`                // TimeoutMs 是回调超时的正有限毫秒数。
		OnGateError              *MemoryGenerationGateErrorMode `json:"onGateError,omitempty"`              // OnGateError 可为 skip 或 report_failed。
	} `json:"turnComplete,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/memory.ts  SerializableMemoryGenerationOptions.turnComplete.onGateError
// -------------------------------------------------------------------------
// MemoryGenerationGateErrorMode 决定如何报告记忆生成门控的错误或超时。
type MemoryGenerationGateErrorMode = utils.StringEnum[memoryGenerationGateErrorModeValues]

type memoryGenerationGateErrorModeValues struct{}

func (memoryGenerationGateErrorModeValues) StringEnumValues() []string {
	return []string{"skip", "report_failed"}
}

type MemoryConsumptionFile struct {
	ID       string `json:"id"`                 // ID 用作注入章节名和结果标识。
	Path     string `json:"path"`               // Path 位于 qodercli 所在机器。
	Required *bool  `json:"required,omitempty"` // Required 缺省为 false。failureMode 为 fail_query 时必需文件读取失败会终止查询。
}

type SerializableMemoryConsumptionOptions struct {
	Enabled     *bool                         `json:"enabled,omitempty"` // Enabled 缺省为 true。
	Files       *[]MemoryConsumptionFile      `json:"files,omitempty"`
	MaxTokens   *int                          `json:"maxTokens,omitempty"`
	Overflow    *MemoryConsumptionOverflow    `json:"overflow,omitempty"`    // Overflow 可为 truncate 或 fail_query。
	FailureMode *MemoryConsumptionFailureMode `json:"failureMode,omitempty"` // FailureMode 可为 best_effort 或 fail_query。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/memory.ts  SerializableMemoryConsumptionOptions.overflow, SerializableMemoryConsumptionOptions.failureMode
// -------------------------------------------------------------------------
// MemoryConsumptionOverflow 决定达到记忆加载预算时如何处理。
type MemoryConsumptionOverflow = utils.StringEnum[memoryConsumptionOverflowValues]

// MemoryConsumptionFailureMode 决定记忆加载失败时是否终止查询。
type MemoryConsumptionFailureMode = utils.StringEnum[memoryConsumptionFailureModeValues]

type memoryConsumptionOverflowValues struct{}
type memoryConsumptionFailureModeValues struct{}

func (memoryConsumptionOverflowValues) StringEnumValues() []string {
	return []string{"truncate", "fail_query"}
}

func (memoryConsumptionFailureModeValues) StringEnumValues() []string {
	return []string{"best_effort", "fail_query"}
}

type SerializableMemoryConfigBase struct {
	Requester    utils.Literal[memoryRequester] `json:"requester"`
	ProjectScope *bool                          `json:"projectScope,omitempty"` // ProjectScope 缺省使用 SDK 原生默认值 true。
	UserScope    *bool                          `json:"userScope,omitempty"`    // UserScope 缺省使用 SDK 原生默认值 true。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/memory.ts  SerializableMemoryConfig
// -------------------------------------------------------------------------
// 用独立的原生和自定义分支保留原生模式不接受生成及加载配置的约束。
type SerializableMemoryConfig interface {
	isSerializableMemoryConfig()
}

type SerializableNativeMemoryConfig struct {
	SerializableMemoryConfigBase
	Mode utils.Literal[nativeMemoryMode] `json:"mode"`
}

type SerializableCustomMemoryConfig struct {
	SerializableMemoryConfigBase
	Mode        utils.Literal[customMemoryMode]       `json:"mode"`
	Generation  *SerializableMemoryGenerationOptions  `json:"generation,omitempty"`
	Consumption *SerializableMemoryConsumptionOptions `json:"consumption,omitempty"`
}

func (SerializableNativeMemoryConfig) isSerializableMemoryConfig() {}
func (SerializableCustomMemoryConfig) isSerializableMemoryConfig() {}

type memoryRequester struct{}
type nativeMemoryMode struct{}
type customMemoryMode struct{}

func (memoryRequester) JSONLiteral() string  { return `"sdk"` }
func (nativeMemoryMode) JSONLiteral() string { return `"native"` }
func (customMemoryMode) JSONLiteral() string { return `"custom"` }

type EffectiveMemoryConfig struct {
	Enabled             bool                           `json:"enabled"`
	Requester           utils.Literal[memoryRequester] `json:"requester"`
	Mode                *MemoryMode                    `json:"mode,omitempty"`
	GenerationEnabled   bool                           `json:"generationEnabled"`
	TurnCompleteEnabled bool                           `json:"turnCompleteEnabled"`
	ConsumptionEnabled  bool                           `json:"consumptionEnabled"`
	Roots               []struct {
		ID     string           `json:"id"`
		Access MemoryRootAccess `json:"access"`
	} `json:"roots"`
}

type MemoryGenerationFailedFile struct {
	RootID string  `json:"rootId"`
	Path   string  `json:"path"`
	Error  *string `json:"error,omitempty"`
}

type MemoryGenerationResult struct {
	Status           MemoryGenerationStatus `json:"status"` // Status 的 saved 表示全部写入成功，partial 表示部分失败。其余值为 no_change、skipped、failed。
	AttemptID        string                 `json:"attemptId"`
	Reason           *string                `json:"reason,omitempty"` // Reason 是可读诊断信息。
	Origin           MemoryGenerationOrigin `json:"origin"`           // Origin 可为 main_session、turn_complete 或 dream。
	SourceRequestIDs *[]string              `json:"sourceRequestIds,omitempty"`
	ModelRequestIDs  *[]string              `json:"modelRequestIds,omitempty"`
	WrittenFiles     []struct {
		RootID string `json:"rootId"`
		Path   string `json:"path"`
	} `json:"writtenFiles"`
	FailedFiles    []MemoryGenerationFailedFile `json:"failedFiles"`              // FailedFiles 记录未成功写入的文件。
	IndexUpdated   *bool                        `json:"indexUpdated,omitempty"`   // IndexUpdated 表示原生或指定索引文件发生变更。
	ContentUpdated *bool                        `json:"contentUpdated,omitempty"` // ContentUpdated 表示至少一项非索引内容发生变更。
	DurationMs     int64                        `json:"durationMs"`               // DurationMs 是生成耗时，单位毫秒。
	Usage          *NonNullableUsage            `json:"usage,omitempty"`
	Credits        *float64                     `json:"credits,omitempty"` // Credits 缺省时服务端无此用量信息。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/memory.ts  MemoryGenerationResult.status, MemoryGenerationResult.origin
// -------------------------------------------------------------------------
// MemoryGenerationStatus 表示一次记忆生成的结果。
type MemoryGenerationStatus = utils.StringEnum[memoryGenerationStatusValues]

// MemoryGenerationOrigin 表示触发记忆生成的来源。
type MemoryGenerationOrigin = utils.StringEnum[memoryGenerationOriginValues]

type memoryGenerationStatusValues struct{}
type memoryGenerationOriginValues struct{}

func (memoryGenerationStatusValues) StringEnumValues() []string {
	return []string{"saved", "partial", "no_change", "skipped", "failed"}
}

func (memoryGenerationOriginValues) StringEnumValues() []string {
	return []string{"main_session", "turn_complete", "dream"}
}

func (v *MemoryGenerationResult) UnmarshalJSON(data []byte) error {
	type fields MemoryGenerationResult
	var decoded fields
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &decoded, "status", "origin"); err != nil {
		return err
	}
	*v = MemoryGenerationResult(decoded)
	return nil
}

type MemoryConsumptionResult struct {
	Status MemoryConsumptionStatus       `json:"status"` // Status 可为 success、partial 或 failed。
	Files  []MemoryConsumptionFileResult `json:"files"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/memory.ts  MemoryConsumptionResult.status, MemoryConsumptionResult.files
// -------------------------------------------------------------------------
// MemoryConsumptionStatus 表示整次记忆加载的结果。
type MemoryConsumptionStatus = utils.StringEnum[memoryConsumptionStatusValues]

// MemoryConsumptionFileResult 是单个文件的加载结果。具名类型在解码时校验必填状态。
type MemoryConsumptionFileResult struct {
	ID     string                      `json:"id"`
	Path   string                      `json:"path"`
	Status MemoryConsumptionFileStatus `json:"status"`          // Status 可为 loaded、missing、failed 或 truncated。
	Error  *string                     `json:"error,omitempty"` // Error 是可读诊断信息。
}

// MemoryConsumptionFileStatus 表示单个记忆文件的加载状态。
type MemoryConsumptionFileStatus = utils.StringEnum[memoryConsumptionFileStatusValues]

type memoryConsumptionStatusValues struct{}
type memoryConsumptionFileStatusValues struct{}

func (memoryConsumptionStatusValues) StringEnumValues() []string {
	return []string{"success", "partial", "failed"}
}

func (memoryConsumptionFileStatusValues) StringEnumValues() []string {
	return []string{"loaded", "missing", "failed", "truncated"}
}

func (v *MemoryConsumptionResult) UnmarshalJSON(data []byte) error {
	type fields MemoryConsumptionResult
	var decoded fields
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &decoded, "status"); err != nil {
		return err
	}
	*v = MemoryConsumptionResult(decoded)
	return nil
}

func (v *MemoryConsumptionFileResult) UnmarshalJSON(data []byte) error {
	type fields MemoryConsumptionFileResult
	var decoded fields
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &decoded, "status"); err != nil {
		return err
	}
	*v = MemoryConsumptionFileResult(decoded)
	return nil
}
