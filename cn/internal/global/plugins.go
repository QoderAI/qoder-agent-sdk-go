package global

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/daemon"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type pluginValidationDaemon = types.PluginValidationDaemon[daemon.DaemonState, *daemon.ValidatePluginsOptions]
type validatePluginOptions = types.ValidatePluginOptions[daemon.DaemonState, *daemon.ValidatePluginsOptions]

var _ pluginValidationDaemon = daemon.Daemon(nil)

// ListPlugins 从运行时读取有效插件及资源。ctx 约束本次 CLI 任务。
func ListPlugins(ctx context.Context, opts *types.ListPluginsOptions) ([]types.PluginDetails, error) {
	if opts == nil {
		opts = &types.ListPluginsOptions{}
	}
	args := []string{"plugins", "list", "--json"}
	if opts.OrgID != nil && *opts.OrgID != "" {
		args = append(args, "--org-id", *opts.OrgID)
	}
	result, err := runPluginCommand(ctx, args, opts.CWD, opts.CLIPath, opts.Env)
	if err != nil {
		return nil, err
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/global/plugins.ts  listPlugins
	// -------------------------------------------------------------------------
	// 读取 CLI 别名和可空字段，再填入冻结的 SDK 类型。仅字符串 projectPath 会保留。
	var rows []*struct {
		types.PluginDetails
		InstallPath *string         `json:"installPath"`
		Version     *string         `json:"version"`
		ProjectPath json.RawMessage `json:"projectPath"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, errors.New("qodercli returned a non-array plugin list")
	}
	plugins := make([]types.PluginDetails, len(rows))
	for i, row := range rows {
		if row == nil {
			return nil, errors.New("qodercli returned a null plugin list entry")
		}
		plugin := row.PluginDetails
		if row.InstallPath != nil {
			plugin.Path = *row.InstallPath
		}
		plugin.Version = "unknown"
		if row.Version != nil {
			plugin.Version = *row.Version
		}
		var projectPath *string
		if len(row.ProjectPath) != 0 && json.Unmarshal(row.ProjectPath, &projectPath) == nil {
			plugin.ProjectPath = projectPath
		}
		plugins[i] = plugin
	}
	return plugins, nil
}

// EnablePlugin 启用指定 ID 的插件。ctx 约束本次 CLI 任务。
func EnablePlugin(ctx context.Context, id string, opts *types.PluginToggleOptions) error {
	if opts == nil {
		opts = &types.PluginToggleOptions{}
	}
	args := []string{"plugins", "enable", id}
	if opts.Scope != nil && *opts.Scope != "" {
		args = append(args, "--scope", string(*opts.Scope))
	}
	result, err := runPluginCommand(ctx, args, opts.CWD, opts.CLIPath, opts.Env)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return throwPluginError(result)
	}
	return nil
}

// DisablePlugin 禁用指定 ID 的插件。ctx 约束本次 CLI 任务。
func DisablePlugin(ctx context.Context, id string, opts *types.PluginToggleOptions) error {
	if opts == nil {
		opts = &types.PluginToggleOptions{}
	}
	args := []string{"plugins", "disable", id}
	if opts.Scope != nil && *opts.Scope != "" {
		args = append(args, "--scope", string(*opts.Scope))
	}
	result, err := runPluginCommand(ctx, args, opts.CWD, opts.CLIPath, opts.Env)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return throwPluginError(result)
	}
	return nil
}

// InstallPlugin 从本地路径安装插件。ctx 约束本次 CLI 任务。
func InstallPlugin(ctx context.Context, path string, opts *types.InstallPluginOptions) (types.InstallPluginResult, error) {
	if opts == nil {
		opts = &types.InstallPluginOptions{}
	}
	scope := types.PluginScopeUser
	if opts.Scope != nil {
		scope = *opts.Scope
	}
	args := []string{"plugins", "install", path, "--scope", string(scope), "--json"}
	result, err := runPluginCommand(ctx, args, opts.CWD, opts.CLIPath, opts.Env)
	if err != nil {
		return types.InstallPluginResult{}, err
	}
	if result.ExitCode != 0 {
		return types.InstallPluginResult{}, throwPluginError(result)
	}
	var parsed *struct {
		types.InstallPluginResult
		Version *string `json:"version"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &parsed); err != nil {
		return types.InstallPluginResult{}, err
	}
	if parsed == nil {
		return types.InstallPluginResult{}, errors.New("qodercli returned a null plugin install result")
	}
	parsed.InstallPluginResult.Version = "local"
	if parsed.Version != nil {
		parsed.InstallPluginResult.Version = *parsed.Version
	}
	return parsed.InstallPluginResult, nil
}

// UninstallPlugin 卸载指定 ID 的插件。ctx 约束本次 CLI 任务。
func UninstallPlugin(ctx context.Context, id string, opts *types.UninstallPluginOptions) (types.UninstallPluginResult, error) {
	if opts == nil {
		opts = &types.UninstallPluginOptions{}
	}
	scope := types.PluginScopeUser
	if opts.Scope != nil {
		scope = *opts.Scope
	}
	args := []string{"plugins", "uninstall", id, "--scope", string(scope), "--json"}
	if opts.KeepData != nil && *opts.KeepData {
		args = append(args, "--keep-data")
	}
	result, err := runPluginCommand(ctx, args, opts.CWD, opts.CLIPath, opts.Env)
	if err != nil {
		return types.UninstallPluginResult{}, err
	}
	if result.ExitCode != 0 {
		return types.UninstallPluginResult{}, throwPluginError(result)
	}
	var parsed *types.UninstallPluginResult
	if err := json.Unmarshal([]byte(result.Stdout), &parsed); err != nil {
		return types.UninstallPluginResult{}, err
	}
	if parsed == nil {
		return types.UninstallPluginResult{}, errors.New("qodercli returned a null plugin uninstall result")
	}
	if parsed.ReverseDependents == nil {
		parsed.ReverseDependents = []string{}
	}
	return *parsed, nil
}

// ValidatePlugin 静态校验本地插件。校验无需会话、插件钩子、MCP 服务或插件二进制。
// 无效插件会收到结构化报告，传输失败和能力缺失通过 error 返回。
//
// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  validatePlugin
// -------------------------------------------------------------------------
// ctx 对应 TS 的 signal，约束本次校验及下游 daemon 请求或 CLI 任务。
func ValidatePlugin(ctx context.Context, path string, opts *validatePluginOptions) (types.PluginValidationReport, error) {
	if opts == nil {
		opts = &validatePluginOptions{}
	}
	if d := opts.Daemon; d != nil && d.State() == daemon.DaemonStateReady && d.SupportsCapability(daemon.DAEMON_VALIDATE_PLUGINS_CAPABILITY) {
		return validatePluginViaDaemon(ctx, path, d, opts)
	}
	result, err := runPluginCommand(ctx, []string{"plugins", "validate", path, "--json"}, nil, opts.CLIPath, opts.Env)
	if err != nil {
		return types.PluginValidationReport{}, pluginValidationFailure(ctx, err)
	}
	var parsed any
	if err := json.Unmarshal([]byte(result.Stdout), &parsed); err != nil {
		if isPluginValidationUnsupported(result.Stderr + "\n" + result.Stdout) {
			return types.PluginValidationReport{}, createPluginError("plugin_validation_unsupported", "The selected qodercli does not support structured plugin validation.")
		}
		return types.PluginValidationReport{}, createPluginError("plugin_validation_protocol_error", "qodercli returned an invalid plugin validation response.")
	}
	if object, ok := parsed.(map[string]any); ok {
		if _, present := object["ok"]; present && object["schemaVersion"] != float64(1) {
			return types.PluginValidationReport{}, createPluginError("plugin_validation_schema_unsupported", "qodercli returned an unsupported plugin validation schema version.")
		}
		if flag, ok := object["ok"].(bool); ok {
			if flag && utils.JSONTruthy(object["report"]) {
				if report, ok := decodePluginValidationReport(object["report"]); ok {
					return report, nil
				}
				return types.PluginValidationReport{}, malformedPluginValidationReport()
			}
			if !flag {
				operation, _ := object["error"].(map[string]any)
				code, codeOK := operation["code"].(string)
				message, messageOK := operation["message"].(string)
				if !codeOK || !messageOK {
					return types.PluginValidationReport{}, createPluginError("plugin_validation_protocol_error", "qodercli returned a malformed plugin validation error.")
				}
				return types.PluginValidationReport{}, createPluginError(code, message)
			}
		}
	}
	if result.ExitCode != 0 {
		return types.PluginValidationReport{}, throwPluginError(result)
	}
	return types.PluginValidationReport{}, createPluginError("plugin_validation_protocol_error", "qodercli returned an unrecognized plugin validation response.")
}

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  validatePluginViaDaemon
// -------------------------------------------------------------------------
// ctx 对应 opts.signal，并传给唯一的 daemon 校验请求。
func validatePluginViaDaemon(ctx context.Context, path string, d pluginValidationDaemon, opts *validatePluginOptions) (types.PluginValidationReport, error) {
	if err := context.Cause(ctx); err != nil {
		return types.PluginValidationReport{}, pluginValidationFailure(ctx, err)
	}
	configDir, present := opts.Env[core.SDK_CONFIG_DIR_ENV]
	if !present {
		alternate := "QODERCN_CONFIG_DIR"
		if core.SDK_CONFIG_DIR_ENV == alternate {
			alternate = "QODER_CONFIG_DIR"
		}
		configDir = opts.Env[alternate]
	}
	var daemonOpts *daemon.ValidatePluginsOptions
	if configDir != "" {
		daemonOpts = &daemon.ValidatePluginsOptions{ConfigDir: &configDir}
	}
	reports, err := d.ValidatePlugins(ctx, []string{path}, daemonOpts)
	if err != nil {
		return types.PluginValidationReport{}, pluginValidationFailure(ctx, err)
	}
	if err := context.Cause(ctx); err != nil {
		return types.PluginValidationReport{}, pluginValidationFailure(ctx, err)
	}
	if len(reports) != 1 || !isPluginValidationReport(reports[0]) {
		return types.PluginValidationReport{}, malformedPluginValidationReport()
	}
	return reports[0], nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  isPluginValidationUnsupported
// -------------------------------------------------------------------------
// 将 TS 函数中的正则提升为包变量，避免每次判别都重新编译。
var unknownJSONOption = regexp.MustCompile(`(?i)unknown option[^\n]*--json`)
var unknownValidateCommand = regexp.MustCompile(`(?i)unknown command[^\n]*validate`)

func isPluginValidationUnsupported(output string) bool {
	return unknownJSONOption.MatchString(output) || unknownValidateCommand.MatchString(output)
}

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  COMMAND_TIMEOUT_MS
// -------------------------------------------------------------------------
// Go 使用 time.Duration 表达超时，保留原 30 秒的默认值。
const commandTimeout = 30 * time.Second

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  runPluginCommand
// -------------------------------------------------------------------------
// ctx 约束本次 CLI 任务。具体调用的选项结构字段不同，只传入共享的 cwd、cliPath 和 env。
func runPluginCommand(ctx context.Context, args []string, cwd, cliPath *string, env map[string]string) (core.RuntimeCommandResult, error) {
	return core.RunRuntimeCommand(ctx, args, core.RuntimeCommandOptions{
		PathToQoderCLIExecutable: cliPath,
		CWD:                      cwd,
		Env:                      env,
		Timeout:                  commandTimeout,
	})
}

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  throwPluginError
// -------------------------------------------------------------------------
// 返回 Go error，将 TS 错误码和 CLI 消息交给调用方传播。
func throwPluginError(result core.RuntimeCommandResult) error {
	code := "plugin_operation_failed"
	message := result.Stderr
	if message == "" {
		message = result.Stdout
	}
	var parsed map[string]any
	if json.Unmarshal([]byte(result.Stdout), &parsed) == nil && utils.JSONTruthy(parsed["error"]) {
		if operationCode, ok := parsed["code"].(string); ok && operationCode != "" {
			code = operationCode
			if operationMessage, ok := parsed["message"].(string); ok {
				message = operationMessage
			}
		} else if parsed["ok"] == false {
			if operation, ok := parsed["error"].(map[string]any); ok {
				if operationCode, ok := operation["code"].(string); ok {
					code = operationCode
				}
				if operationMessage, ok := operation["message"].(string); ok {
					message = operationMessage
				}
			}
		}
	}
	return createPluginError(code, message)
}

func createPluginError(code, message string) error {
	return &pluginError{code: code, message: message}
}

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  createPluginError
// -------------------------------------------------------------------------
// 用 Code 方法公开 TS Error.code，使 Go 调用方可通过 errors.As 读取错误码。
type pluginError struct {
	code    string
	message string
}

func (e *pluginError) Error() string { return e.message }
func (e *pluginError) Code() string  { return e.code }

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  isPluginValidationReport
// -------------------------------------------------------------------------
// daemon 在解码时检查必填字段。此处校验具名报告的版本、品牌和诊断值域。
func isPluginValidationReport(report types.PluginValidationReport) bool {
	if report.SchemaVersion != 1 || report.Validator.Name != "qodercli" || report.Diagnostics == nil {
		return false
	}
	for _, diagnostic := range report.Diagnostics {
		if !isPluginValidationDiagnostic(diagnostic.Severity, diagnostic.Phase) {
			return false
		}
	}
	return true
}

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  isPluginValidationReport
// -------------------------------------------------------------------------
// 原诊断值域检查由 CLI JSON 解码和具名报告验证共用。
func isPluginValidationDiagnostic(severity types.PluginValidationSeverity, phase types.PluginValidationPhase) bool {
	if severity != types.PluginValidationSeverityError && severity != types.PluginValidationSeverityWarning {
		return false
	}
	switch phase {
	case types.PluginValidationPhaseTarget, types.PluginValidationPhaseManifest, types.PluginValidationPhaseComponent,
		types.PluginValidationPhaseLoadSimulation, types.PluginValidationPhaseInstallability:
		return true
	default:
		return false
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  isPluginValidationReport
// -------------------------------------------------------------------------
// CLI 输出需先检查必填字段的类型，保留缺省和 Go 字段零值的区别。
func decodePluginValidationReport(value any) (types.PluginValidationReport, bool) {
	var report types.PluginValidationReport
	object, _ := value.(map[string]any)
	validator, _ := object["validator"].(map[string]any)
	target, _ := object["target"].(map[string]any)
	summary, _ := object["summary"].(map[string]any)
	diagnostics, diagnosticsOK := object["diagnostics"].([]any)
	_, validOK := object["valid"].(bool)
	_, versionOK := validator["version"].(string)
	_, inputPathOK := target["inputPath"].(string)
	_, resolvedPathOK := target["resolvedPath"].(string)
	_, errorCountOK := summary["errorCount"].(float64)
	_, warningCountOK := summary["warningCount"].(float64)
	_, componentCountOK := summary["componentCount"].(float64)
	if object["schemaVersion"] != float64(1) || validator["name"] != "qodercli" || !validOK || !versionOK ||
		!inputPathOK || !resolvedPathOK || !diagnosticsOK || !errorCountOK || !warningCountOK || !componentCountOK {
		return report, false
	}
	for _, value := range diagnostics {
		diagnostic, _ := value.(map[string]any)
		severity, _ := diagnostic["severity"].(string)
		phase, _ := diagnostic["phase"].(string)
		_, codeOK := diagnostic["code"].(string)
		_, messageOK := diagnostic["message"].(string)
		if !isPluginValidationDiagnostic(types.PluginValidationSeverity(severity), types.PluginValidationPhase(phase)) || !codeOK || !messageOK {
			return report, false
		}
		if value, exists := diagnostic["location"]; exists {
			location, _ := value.(map[string]any)
			if _, ok := location["path"].(string); !ok {
				return report, false
			}
		}
	}
	data, err := json.Marshal(value)
	if err != nil || json.Unmarshal(data, &report) != nil || !isPluginValidationReport(report) {
		return types.PluginValidationReport{}, false
	}
	return report, true
}

func malformedPluginValidationReport() error {
	return createPluginError("plugin_validation_protocol_error", "qodercli returned a malformed plugin validation report.")
}

func pluginValidationFailure(ctx context.Context, err error) error {
	var abort *core.AbortError
	if context.Cause(ctx) != nil || errors.As(err, &abort) || errors.Is(err, context.Canceled) {
		message := "Plugin validation was aborted"
		return core.NewAbortError(&message)
	}
	var rpcError *daemon.DaemonRpcError
	if errors.As(err, &rpcError) {
		return createPluginError(rpcError.Code, rpcError.Message)
	}
	return createPluginError("plugin_validation_failed", fmt.Sprintf("Failed to run qodercli plugin validation: %s", err))
}
