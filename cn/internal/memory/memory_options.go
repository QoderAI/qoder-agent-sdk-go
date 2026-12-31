package memory

import (
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type PreparedMemoryOptions struct {
	Config    protocol.SerializableMemoryConfig
	Callbacks *types.MemoryRuntimeCallbacks
}

// -------------------------------------------------------------------------
// TS 适配层: src/memory/memory-options.ts  assertNonEmptyString, assertCallback
// -------------------------------------------------------------------------
// Go 的字段类型约束字符串和回调的类型，运行时只检查 TS 对字符串内容的限制。
func assertNonEmptyString(value, field string) error {
	if strings.Trim(value, utils.ECMAScriptWhitespace) == "" {
		return fmt.Errorf("%s must be a non-empty string", field)
	}
	return nil
}

func validateRoots(roots *[]types.MemoryRoot) error {
	if roots == nil {
		return nil
	}
	if len(*roots) == 0 {
		return errors.New("options.memory.generation.roots must be a non-empty array")
	}
	ids := make(map[string]struct{}, len(*roots))
	for index, root := range *roots {
		field := fmt.Sprintf("options.memory.generation.roots[%d]", index)
		if err := assertNonEmptyString(root.ID, field+".id"); err != nil {
			return err
		}
		if err := assertNonEmptyString(root.Path, field+".path"); err != nil {
			return err
		}
		if _, exists := ids[root.ID]; exists {
			return fmt.Errorf("options.memory.generation.roots contains duplicate id %q", root.ID)
		}
		ids[root.ID] = struct{}{}
		if root.Access != nil && *root.Access != protocol.MemoryRootRead && *root.Access != protocol.MemoryRootReadWrite {
			return fmt.Errorf(`%s.access must be "read" or "read-write"`, field)
		}
		if root.IndexFile != nil {
			if err := assertNonEmptyString(*root.IndexFile, field+".indexFile"); err != nil {
				return err
			}
			// TS 同时检查 POSIX 和 Windows 绝对路径，与 SDK 宿主的操作系统无关。
			normalized := strings.ReplaceAll(*root.IndexFile, `\`, "/")
			driveAbsolute := len(normalized) >= 3 && normalized[1:3] == ":/" &&
				('a' <= normalized[0] && normalized[0] <= 'z' || 'A' <= normalized[0] && normalized[0] <= 'Z')
			if path.IsAbs(normalized) || driveAbsolute || slices.Contains(strings.Split(normalized, "/"), "..") {
				return fmt.Errorf("%s.indexFile must stay within its root", field)
			}
		}
	}
	return nil
}

func validateConsumptionFiles(files *[]types.MemoryConsumptionFile) error {
	if files == nil {
		return nil
	}
	if len(*files) == 0 {
		return errors.New("options.memory.consumption.files must be a non-empty array")
	}
	ids := make(map[string]struct{}, len(*files))
	for index, file := range *files {
		field := fmt.Sprintf("options.memory.consumption.files[%d]", index)
		if err := assertNonEmptyString(file.ID, field+".id"); err != nil {
			return err
		}
		if err := assertNonEmptyString(file.Path, field+".path"); err != nil {
			return err
		}
		if _, exists := ids[file.ID]; exists {
			return fmt.Errorf("options.memory.consumption.files contains duplicate id %q", file.ID)
		}
		ids[file.ID] = struct{}{}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/memory/memory-options.ts  prepareMemoryOptions
// -------------------------------------------------------------------------
// 用已冻结的具名联合分派原生、自定义和关闭分支。各分支的静态字段类型取代了 JS 形状检查。
func PrepareMemoryOptions(memory types.MemoryOptions) (PreparedMemoryOptions, error) {
	switch memory := memory.(type) {
	case nil, types.DisabledMemoryOptions:
		return PreparedMemoryOptions{}, nil
	case *types.DisabledMemoryOptions:
		if memory != nil {
			return PreparedMemoryOptions{}, nil
		}
	case types.NativeMemoryOptions:
		return prepareNativeMemoryOptions(memory)
	case *types.NativeMemoryOptions:
		if memory != nil {
			return prepareNativeMemoryOptions(*memory)
		}
	case types.CustomMemoryOptions:
		return prepareCustomMemoryOptions(memory)
	case *types.CustomMemoryOptions:
		if memory != nil {
			return prepareCustomMemoryOptions(*memory)
		}
	}
	return PreparedMemoryOptions{}, errors.New("options.memory must be an object")
}

// -------------------------------------------------------------------------
// TS 适配层: src/memory/memory-options.ts  prepareMemoryOptions
// -------------------------------------------------------------------------
// 原生分支单独接收具名类型，值与非空指针共用校验和配置构建。
func prepareNativeMemoryOptions(memory types.NativeMemoryOptions) (PreparedMemoryOptions, error) {
	if memory.ProjectScope != nil && !*memory.ProjectScope && memory.UserScope != nil && !*memory.UserScope {
		return PreparedMemoryOptions{}, errors.New("options.memory native mode requires at least one enabled scope; use memory: {} to disable SDK memory")
	}
	callbacks := &types.MemoryRuntimeCallbacks{ShouldGenerateCallbacks: make(map[string]types.MemoryShouldGenerate)}
	if memory.Generation != nil {
		callbacks.OnGenerationResult = memory.Generation.OnResult
	}
	if memory.Consumption != nil {
		callbacks.OnConsumptionResult = memory.Consumption.OnResult
	}
	return PreparedMemoryOptions{
		Config: protocol.SerializableNativeMemoryConfig{SerializableMemoryConfigBase: protocol.SerializableMemoryConfigBase{
			ProjectScope: utils.ClonePointer(memory.ProjectScope),
			UserScope:    utils.ClonePointer(memory.UserScope),
		}},
		Callbacks: callbacks,
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/memory/memory-options.ts  prepareMemoryOptions
// -------------------------------------------------------------------------
// 自定义分支单独接收具名类型，配置快照隔离 Go 的可变指针和切片。
func prepareCustomMemoryOptions(memory types.CustomMemoryOptions) (PreparedMemoryOptions, error) {
	callbacks := &types.MemoryRuntimeCallbacks{ShouldGenerateCallbacks: make(map[string]types.MemoryShouldGenerate)}
	var generation *protocol.SerializableMemoryGenerationOptions
	if inputGeneration := memory.Generation; inputGeneration != nil {
		if err := validateRoots(inputGeneration.Roots); err != nil {
			return PreparedMemoryOptions{}, err
		}
		if inputGeneration.Prompt != nil {
			if err := assertNonEmptyString(*inputGeneration.Prompt, "options.memory.generation.prompt"); err != nil {
				return PreparedMemoryOptions{}, err
			}
		}
		generationEnabled := inputGeneration.Enabled == nil || *inputGeneration.Enabled
		generation = &protocol.SerializableMemoryGenerationOptions{
			Enabled: &generationEnabled,
			Prompt:  utils.ClonePointer(inputGeneration.Prompt),
		}
		if inputTurnComplete := inputGeneration.TurnComplete; inputTurnComplete != nil {
			if v := inputTurnComplete.TimeoutMs; v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0) || *v <= 0) {
				return PreparedMemoryOptions{}, errors.New("options.memory.generation.turnComplete.timeoutMs must be a positive finite number")
			}
			var onGateError *protocol.MemoryGenerationGateErrorMode
			if inputTurnComplete.OnGateError != nil {
				mode := protocol.MemoryGenerationGateErrorMode(*inputTurnComplete.OnGateError)
				if mode != "skip" && mode != "report_failed" {
					return PreparedMemoryOptions{}, errors.New(`options.memory.generation.turnComplete.onGateError must be "skip" or "report_failed"`)
				}
				onGateError = &mode
			}
			var shouldGenerateCallbackID *string
			if inputTurnComplete.ShouldGenerate != nil {
				id := "memory_should_generate_0"
				callbacks.ShouldGenerateCallbacks[id] = inputTurnComplete.ShouldGenerate
				shouldGenerateCallbackID = &id
			}
			enabled := inputTurnComplete.Enabled == nil || *inputTurnComplete.Enabled
			generation.TurnComplete = &struct {
				Enabled                  *bool                                   `json:"enabled,omitempty"`
				ShouldGenerateCallbackID *string                                 `json:"shouldGenerateCallbackId,omitempty"`
				TimeoutMs                *float64                                `json:"timeoutMs,omitempty"`
				OnGateError              *protocol.MemoryGenerationGateErrorMode `json:"onGateError,omitempty"`
			}{
				Enabled:                  &enabled,
				ShouldGenerateCallbackID: shouldGenerateCallbackID,
				TimeoutMs:                utils.ClonePointer(inputTurnComplete.TimeoutMs),
				OnGateError:              onGateError,
			}
			if inputTurnComplete.Enabled != nil && *inputTurnComplete.Enabled && !generationEnabled {
				return PreparedMemoryOptions{}, errors.New("options.memory.generation.turnComplete cannot be enabled when generation.enabled is false")
			}
		}
		if inputGeneration.Roots != nil {
			roots := slices.Clone(*inputGeneration.Roots)
			for i := range roots {
				roots[i].Access = utils.ClonePointer(roots[i].Access)
				roots[i].IndexFile = utils.ClonePointer(roots[i].IndexFile)
			}
			generation.Roots = &roots
		}
		callbacks.OnGenerationResult = inputGeneration.OnResult
	}

	var consumption *protocol.SerializableMemoryConsumptionOptions
	if inputConsumption := memory.Consumption; inputConsumption != nil {
		if err := validateConsumptionFiles(inputConsumption.Files); err != nil {
			return PreparedMemoryOptions{}, err
		}
		if inputConsumption.MaxTokens != nil && *inputConsumption.MaxTokens <= 0 {
			return PreparedMemoryOptions{}, errors.New("options.memory.consumption.maxTokens must be a positive integer")
		}
		var overflow *protocol.MemoryConsumptionOverflow
		if inputConsumption.Overflow != nil {
			mode := protocol.MemoryConsumptionOverflow(*inputConsumption.Overflow)
			if mode != "truncate" && mode != "fail_query" {
				return PreparedMemoryOptions{}, errors.New(`options.memory.consumption.overflow must be "truncate" or "fail_query"`)
			}
			overflow = &mode
		}
		var failureMode *protocol.MemoryConsumptionFailureMode
		if inputConsumption.FailureMode != nil {
			mode := protocol.MemoryConsumptionFailureMode(*inputConsumption.FailureMode)
			if mode != "best_effort" && mode != "fail_query" {
				return PreparedMemoryOptions{}, errors.New(`options.memory.consumption.failureMode must be "best_effort" or "fail_query"`)
			}
			failureMode = &mode
		}
		var files *[]protocol.MemoryConsumptionFile
		if inputConsumption.Files != nil {
			copied := slices.Clone(*inputConsumption.Files)
			for i := range copied {
				required := copied[i].Required != nil && *copied[i].Required
				copied[i].Required = &required
			}
			files = &copied
		}
		enabled := inputConsumption.Enabled == nil || *inputConsumption.Enabled
		consumption = &protocol.SerializableMemoryConsumptionOptions{
			Enabled:     &enabled,
			Files:       files,
			MaxTokens:   utils.ClonePointer(inputConsumption.MaxTokens),
			Overflow:    overflow,
			FailureMode: failureMode,
		}
		callbacks.OnConsumptionResult = inputConsumption.OnResult
	}
	return PreparedMemoryOptions{
		Config: protocol.SerializableCustomMemoryConfig{
			SerializableMemoryConfigBase: protocol.SerializableMemoryConfigBase{
				ProjectScope: utils.ClonePointer(memory.ProjectScope),
				UserScope:    utils.ClonePointer(memory.UserScope),
			},
			Generation:  generation,
			Consumption: consumption,
		},
		Callbacks: callbacks,
	}, nil
}
