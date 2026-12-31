package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/daemon"
	internal_mcp "github.com/QoderAI/qoder-agent-sdk-go/cn/internal/mcp"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/post_install"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// AuthAccessTokenEnvVarError 表示配置的个人令牌环境变量缺失。
type AuthAccessTokenEnvVarError struct{ EnvVar string }

func (e *AuthAccessTokenEnvVarError) Code() string { return "auth_access_token_env_var_not_configured" }
func (e *AuthAccessTokenEnvVarError) Error() string {
	return fmt.Sprintf("The auth access token environment variable \"%s\" is not set; set it or pass auth.accessToken directly.", e.EnvVar)
}

// AuthServiceAccountEnvVarError 表示配置的服务账号密钥环境变量缺失。
type AuthServiceAccountEnvVarError struct{ EnvVar string }

func (e *AuthServiceAccountEnvVarError) Code() string {
	return "auth_service_account_env_var_not_configured"
}
func (e *AuthServiceAccountEnvVarError) Error() string {
	return fmt.Sprintf("The Service Account key environment variable \"%s\" is not set; set it or pass auth.serviceAccountKey directly.", e.EnvVar)
}

// RuntimeLaunchOptions 是创建运行时会话时提供给启动器的配置。
type RuntimeLaunchOptions struct {
	Business    *types.BusinessOptions
	CWD         *string
	Env         map[string]*string
	Proxy       *string
	VPCEndpoint *string
	Auth        types.InternalAuthOptions
	Model       *string
	Debug       *bool

	Agent                           *string
	SessionID                       *string
	SessionOpenTimeoutMs            *int
	Continue                        *bool
	Resume                          *string
	ResumeSessionAt                 *string
	ResumeDropsTurn                 *string
	ForkSession                     *bool
	PersistSession                  *bool
	MaxTurns                        *int
	PermissionMode                  *types.PermissionMode
	AllowDangerouslySkipPermissions *bool
	PermissionPromptToolName        *string
	CanUseTool                      *bool
	AsyncUserInteraction            *bool
	IncludePartialMessages          *bool
	IncludeHookEvents               *bool
	SessionMirror                   *bool

	AllowedTools          []string
	DisallowedTools       []string
	Tools                 ToolsOption
	ToolConfig            *protocol.ToolConfig
	Extensions            []string
	McpServers            map[string]types.McpServerConfigForProcessTransport
	McpClientCapabilities *types.McpClientCapabilities
	McpToolPolicies       map[string][]types.McpServerToolPolicy
	AllowedMcpServerNames []string
	StrictMcpConfig       *bool

	Settings                ProcessTransportSettings
	SecurityScan            *types.SecurityScanOptions
	SettingSources          []types.SettingSourceFromOptions
	AdditionalDirectories   []string
	Plugins                 []protocol.SdkPluginConfig
	EnableFileCheckpointing *bool
	ExtraArgs               map[string]*string
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  resolveRuntimeTools
// -------------------------------------------------------------------------
// Go 通过具名联合分支区分缺省工具、显式空列表与 qodercli 预设。
func ResolveRuntimeTools(options RuntimeLaunchOptions) (ToolsOption, error) {
	async := options.AsyncUserInteraction != nil && *options.AsyncUserInteraction
	tools := options.Tools
	switch value := tools.(type) {
	case nil:
		env := options.Env
		if env == nil {
			if tasks, set := os.LookupEnv("QODER_FEATURE_TASKS"); set {
				env = map[string]*string{"QODER_FEATURE_TASKS": &tasks}
			}
		}
		tools = ToolNames(resolveSdkDefaultTools(env, async))
	case *ToolNames:
		if value == nil {
			return nil, errors.New("options.tools must be a tool list or the qodercli preset")
		}
		tools = *value
	case *PresetTools:
		if value == nil {
			return nil, errors.New("options.tools must be a tool list or the qodercli preset")
		}
		tools = *value
	}
	if async {
		if (options.CanUseTool == nil || !*options.CanUseTool) &&
			(options.PermissionPromptToolName == nil || *options.PermissionPromptToolName == "") {
			return nil, errors.New("asyncUserInteraction requires canUseTool or an external permissionPromptToolName; plain headless sessions hide question tools")
		}
		asyncTools := []string{"AskUserQuestionAsync", "Sleep"}
		for _, name := range asyncTools {
			for _, rule := range options.DisallowedTools {
				if rule == name || rule == "*" || strings.HasPrefix(rule, name+"(") {
					return nil, fmt.Errorf("asyncUserInteraction conflicts with disallowed tool %s", name)
				}
			}
		}
		if names, ok := tools.(ToolNames); ok {
			unique := make([]string, 0, len(names)+len(asyncTools))
			addUnique(&unique, slices.Concat(names, asyncTools))
			tools = ToolNames(unique)
		}
	}
	return tools, nil
}

// IsScriptFile reports whether the CLI entry needs the Node interpreter.
func IsScriptFile(path string) bool {
	switch filepath.Ext(path) {
	case ".js", ".mjs", ".ts", ".tsx", ".jsx":
		return true
	default:
		return false
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  resolveDefaultCliPath
// -------------------------------------------------------------------------
// Go 在解析 CLI 路径时使用 post_install 提供的锁定制品。ctx 约束本次运行时获取。
func ResolveProcessCLI(ctx context.Context, explicitPath *string, cwd string, env []string) (string, error) {
	return resolveProcessCLI(ctx, explicitPath, cwd, env, nil)
}

func resolveProcessCLI(ctx context.Context, explicitPath *string, cwd string, env []string, diagnostics DiagnosticsSink) (string, error) {
	if err := context.Cause(ctx); err != nil {
		return "", err
	}
	if explicitPath != nil {
		return resolveConfiguredRuntime(*explicitPath, cwd, env)
	}
	if override := runtimeCLIOverride(); override != "" {
		return resolveConfiguredRuntime(override, cwd, env)
	}
	path, err := post_install.InstallManagedRuntime(ctx, post_install.ManagedRuntimeInstallOptions{
		Brand:         SDKRuntimeBrand,
		ConfigDirName: SDK_CONFIG_DIR_NAME,
		CacheDir:      os.Getenv(SDKRuntimeCacheDirEnv),
		Diagnostics:   diagnostics,
	})
	if !errors.Is(err, post_install.ErrUnsupportedTarget) {
		return path, err
	}
	if installed := findUnmanagedRuntime(cwd, env); installed != "" {
		return installed, nil
	}
	return "", fmt.Errorf("%w; install a local %s executable or set %s", err, SDKRuntimeCLIName, SDKRuntimeCLIPathEnv)
}

func runtimeCLIOverride() string {
	if value := os.Getenv(SDKRuntimeCLIPathEnv); value != "" {
		return value
	}
	return os.Getenv("QODERCLI_PATH")
}

func resolveConfiguredRuntime(candidate, cwd string, env []string) (string, error) {
	if candidate == "" {
		return "", errors.New("configured Qoder CLI path is empty")
	}
	resolved := candidate
	var err error
	if filepath.Base(candidate) == candidate && !IsScriptFile(candidate) {
		resolved, err = utils.ChildProcessExecutable(candidate, cwd, env)
		if err == nil && !filepath.IsAbs(resolved) {
			resolved, err = exec.LookPath(resolved)
		}
	} else if !filepath.IsAbs(candidate) {
		resolved, err = filepath.Abs(filepath.Join(cwd, candidate))
	}
	if err == nil {
		if IsScriptFile(resolved) {
			var info os.FileInfo
			info, err = os.Stat(resolved)
			if err == nil && !info.Mode().IsRegular() {
				err = errors.New("CLI script must be a regular file")
			}
		} else {
			resolved, err = exec.LookPath(resolved)
		}
	}
	if err != nil {
		return "", fmt.Errorf("configured Qoder CLI %q is not usable: %w", candidate, err)
	}
	return resolved, nil
}

func findUnmanagedRuntime(cwd string, env []string) string {
	if installed := resolveUserInstalledCliPath(); installed != "" {
		if executable, err := exec.LookPath(installed); err == nil {
			return executable
		}
	}
	for _, command := range cliCommandNames() {
		if executable, err := resolveConfiguredRuntime(command, cwd, env); err == nil {
			return executable
		}
	}
	return ""
}

func cliCommandNames() []string {
	if runtime.GOOS == "windows" {
		return []string{SDKRuntimeCLIName + ".exe", SDKRuntimeCLIAlias + ".exe"}
	}
	return []string{SDKRuntimeCLIName, SDKRuntimeCLIAlias}
}

func resolveUserInstalledCliPath() string {
	home, ok := os.LookupEnv(SDK_CLI_HOME_ENV)
	if !ok {
		home, _ = os.UserHomeDir()
	}
	for _, command := range cliCommandNames() {
		if candidate, err := resolveConfiguredRuntime(filepath.Join(home, SDK_CONFIG_DIR_NAME, "local", command), "", nil); err == nil {
			return candidate
		}
	}
	return ""
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  normalizeMcpSegment
// -------------------------------------------------------------------------
// 在包初始化时编译 TS 在字符串替换时使用的表达式，供每次调用复用。
var invalidMcpSegment = regexp.MustCompile(`[^a-zA-Z0-9_-]`)
var repeatedMcpUnderscores = regexp.MustCompile(`_+`)

func normalizeMcpSegment(segment string) string {
	return strings.Trim(repeatedMcpUnderscores.ReplaceAllString(invalidMcpSegment.ReplaceAllString(segment, "_"), "_"), "_")
}

func buildMcpRuleName(serverName, toolName string) (string, error) {
	if strings.HasPrefix(toolName, "mcp__") {
		return toolName, nil
	}
	server := normalizeMcpSegment(serverName)
	tool := toolName
	if toolName != "*" {
		tool = normalizeMcpSegment(toolName)
	}
	if server == "" || tool == "" {
		return "", fmt.Errorf("Invalid MCP tool policy name for server %q and tool %q", serverName, toolName)
	}
	return "mcp__" + server + "__" + tool, nil
}

func addUnique(target *[]string, values []string) {
	seen := make(map[string]bool, len(*target)+len(values))
	for _, value := range *target {
		seen[value] = true
	}
	for _, value := range values {
		if !seen[value] {
			*target = append(*target, value)
			seen[value] = true
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  withFileCheckpointingSetting
// -------------------------------------------------------------------------
// buildSettingsArg 持有当前查询的设置副本，原地覆盖开关并保留同组其他设置。
func withFileCheckpointingSetting(settings map[string]any) {
	general, ok := settings["general"].(map[string]any)
	if !ok || general == nil {
		general = make(map[string]any)
		settings["general"] = general
	}
	checkpointing, ok := general["fileCheckpointing"].(map[string]any)
	if !ok || checkpointing == nil {
		checkpointing = make(map[string]any)
		general["fileCheckpointing"] = checkpointing
	}
	checkpointing["enabled"] = true
}

type runtimeLaunchOptionsBuilder struct {
	options              RuntimeLaunchOptions
	diagnostics          DiagnosticsSink
	logPrefix            string
	authPayloadPath      string
	generatedSettingsDir string
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.cleanupGeneratedSettings
// -------------------------------------------------------------------------
// 生成目录由 writeGeneratedSettingsFile 创建，移动其所有权后由会话关闭路径调用一次。
func (b *runtimeLaunchOptionsBuilder) cleanupGeneratedSettings() {
	if b.generatedSettingsDir != "" {
		_ = os.RemoveAll(b.generatedSettingsDir)
		b.generatedSettingsDir = ""
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.cleanupAuthPayload
// -------------------------------------------------------------------------
// Go 删除已知的载荷文件及其目录，清理失败由启动产物的所有者尽力处理。
func (b *runtimeLaunchOptionsBuilder) CleanupAuthPayload() {
	if b.authPayloadPath == "" {
		return
	}
	_ = os.Remove(b.authPayloadPath)
	if err := os.Remove(filepath.Dir(b.authPayloadPath)); err == nil && b.diagnostics != nil {
		b.diagnostics.Record(b.logPrefix+" Auth payload cleaned up", nil)
	}
	b.authPayloadPath = ""
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.buildEnv
// -------------------------------------------------------------------------
// 显式 Env 替换宿主环境。最终生成 os/exec 接受的 KEY=value 序列。
func (b runtimeLaunchOptionsBuilder) buildEnv() (map[string]string, error) {
	env := make(map[string]string)
	if b.options.Env == nil {
		for _, item := range os.Environ() {
			// Windows 的 =C:=drive 环境条目从第二个等号分隔。
			if idx := strings.IndexByte(item[1:], '='); idx >= 0 {
				env[item[:idx+1]] = item[idx+2:]
			}
		}
	} else {
		for name, value := range b.options.Env {
			if value != nil {
				env[name] = *value
			}
		}
	}
	deleteVar := func(name string) {
		if runtime.GOOS == "windows" {
			for k := range env {
				if strings.EqualFold(k, name) {
					delete(env, k)
				}
			}
		} else {
			delete(env, name)
		}
	}
	for _, name := range []string{"QODER_AGENT_SDK_ENTRYPOINT", "QODER_AGENT_SDK_VERSION", "QODER_SDK_AUTH_PAYLOAD_FILE", "QODER_MCP_CLIENT_CAPABILITIES", "NODE_OPTIONS"} {
		deleteVar(name)
	}
	for _, name := range b.serviceAccountCredentialEnvVars() {
		deleteVar(name)
	}
	env["QODER_AGENT_SDK_ENTRYPOINT"] = "sdk-ts"
	env["QODER_AGENT_SDK_VERSION"] = SDK_VERSION
	if b.authPayloadPath != "" {
		env["QODER_SDK_AUTH_PAYLOAD_FILE"] = b.authPayloadPath
	}
	if b.options.McpClientCapabilities != nil {
		// -------------------------------------------------------------------------
		// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.buildEnv
		// -------------------------------------------------------------------------
		// JSON 动态字段可能无法编码，原 stringify 异常由 error 向启动方传播。
		data, err := json.Marshal(b.options.McpClientCapabilities)
		if err != nil {
			return nil, fmt.Errorf("encode MCP client capabilities: %w", err)
		}
		env["QODER_MCP_CLIENT_CAPABILITIES"] = string(data)
	}
	if b.options.VPCEndpoint != nil {
		deleteVar(SDK_VPC_ENDPOINT_ENV)
		if endpoint := strings.Trim(*b.options.VPCEndpoint, utils.ECMAScriptWhitespace); endpoint != "" {
			env[SDK_VPC_ENDPOINT_ENV] = endpoint
		}
	}
	return env, nil
}

func (b runtimeLaunchOptionsBuilder) serviceAccountCredentialEnvVars() []string {
	var source types.ServiceAccountCredentials
	switch auth := b.options.Auth.(type) {
	case types.ServiceAccountAuthOptions:
		source = auth.ServiceAccountCredentials
	case *types.ServiceAccountAuthOptions:
		if auth != nil {
			source = auth.ServiceAccountCredentials
		}
	default:
		return nil
	}
	names := []string{SDK_SERVICE_ACCOUNT_ENV}
	var key types.ServiceAccountKeyInput
	switch cred := source.(type) {
	case types.ServiceAccountKeyCredentials:
		key = cred.ServiceAccountKey
	case *types.ServiceAccountKeyCredentials:
		if cred != nil {
			key = cred.ServiceAccountKey
		}
	}
	switch cred := key.(type) {
	case types.EnvVarCredential:
		names = append(names, cred.EnvVar)
	case *types.EnvVarCredential:
		if cred != nil {
			names = append(names, cred.EnvVar)
		}
	}
	return names
}

func environmentList(env map[string]string) []string {
	items := make([]string, 0, len(env))
	for key, value := range env {
		items = append(items, key+"="+value)
	}
	sort.Strings(items)
	return items
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.buildArgs
// -------------------------------------------------------------------------
// 保留构建顺序。extraArgs 使用排序后的键以便重试时生成相同参数。
func (b *runtimeLaunchOptionsBuilder) buildArgs() ([]string, error) {
	opts := b.options
	if _, exists := opts.ExtraArgs["proxy"]; exists {
		return nil, errors.New("extraArgs.proxy is reserved; use the dedicated proxy option instead.")
	}
	args := []string{"--print", "--output-format", "stream-json", "--input-format", "stream-json"}
	if opts.SessionMirror != nil && *opts.SessionMirror {
		args = append(args, "--session-mirror")
	}
	if opts.PersistSession != nil && !*opts.PersistSession {
		args = append(args, "--no-session-persistence")
	}
	if opts.Model != nil && *opts.Model != "" {
		args = append(args, "--model", *opts.Model)
	}
	if opts.Proxy != nil {
		args = append(args, "--proxy", *opts.Proxy)
	}
	if opts.Agent != nil && *opts.Agent != "" {
		args = append(args, "--agent", *opts.Agent)
	}
	if opts.Debug != nil && *opts.Debug {
		args = append(args, "--debug")
	}
	if opts.Resume != nil && *opts.Resume != "" {
		args = append(args, "--resume", *opts.Resume)
	} else if opts.Continue != nil && *opts.Continue {
		args = append(args, "--continue")
	}
	if opts.ResumeSessionAt != nil && *opts.ResumeSessionAt != "" {
		args = append(args, "--resume-session-at="+*opts.ResumeSessionAt)
	}
	if opts.ResumeDropsTurn != nil {
		args = append(args, "--resume-drops-turn="+*opts.ResumeDropsTurn)
	}
	if opts.SessionID != nil && *opts.SessionID != "" {
		args = append(args, "--session-id", *opts.SessionID)
	}
	yolo := false
	if opts.PermissionMode != nil && *opts.PermissionMode != "" {
		yolo = *opts.PermissionMode == types.PermissionModeYolo
		if yolo {
			args = append(args, "--yolo")
		} else {
			args = append(args, "--permission-mode", string(*opts.PermissionMode))
		}
	}
	if opts.AllowDangerouslySkipPermissions != nil && *opts.AllowDangerouslySkipPermissions && !yolo {
		args = append(args, "--dangerously-skip-permissions")
	}
	if opts.IncludePartialMessages != nil && *opts.IncludePartialMessages {
		args = append(args, "--include-partial-messages")
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query.ts  Options.includeHookEvents
	// -------------------------------------------------------------------------
	// 固定 CLI v1.1.107 通过会话启动参数公告 Hook 生命周期帧。
	if opts.IncludeHookEvents != nil && *opts.IncludeHookEvents {
		args = append(args, "--include-hook-events")
	}
	for _, tool := range opts.AllowedTools {
		args = append(args, "--allowed-tools", tool)
	}
	for _, tool := range opts.DisallowedTools {
		args = append(args, "--disallowed-tools", tool)
	}
	tools, err := ResolveRuntimeTools(opts)
	if err != nil {
		return nil, err
	}
	if names, ok := tools.(ToolNames); ok {
		args = append(args, "--tools", strings.Join(names, ","))
	} else {
		args = append(args, "--tools", "default")
	}

	promptTool := ""
	if opts.PermissionPromptToolName != nil {
		promptTool = *opts.PermissionPromptToolName
	}
	if opts.CanUseTool != nil && *opts.CanUseTool {
		if promptTool != "" {
			return nil, errors.New("canUseTool callback cannot be used with permissionPromptToolName. Please use one or the other.")
		}
		args = append(args, "--permission-prompt-tool", "stdio")
	} else if promptTool != "" {
		args = append(args, "--permission-prompt-tool", promptTool)
	}
	for _, extension := range opts.Extensions {
		args = append(args, "--extensions", extension)
	}
	if len(opts.McpServers) > 0 {
		servers, err := b.buildCliMcpServers()
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(struct {
			McpServers map[string]json.RawMessage `json:"mcpServers"`
		}{McpServers: servers})
		if err != nil {
			return nil, err
		}
		args = append(args, "--mcp-config", string(data))
	}
	for _, name := range opts.AllowedMcpServerNames {
		args = append(args, "--allowed-mcp-server-names", name)
	}
	if opts.StrictMcpConfig != nil && *opts.StrictMcpConfig {
		args = append(args, "--strict-mcp-config")
	}
	settings, err := b.buildSettingsArg()
	if err != nil {
		return nil, err
	}
	if settings != "" {
		args = append(args, "--settings", settings)
	}
	if opts.SettingSources != nil {
		sources := make([]string, len(opts.SettingSources))
		for i, source := range opts.SettingSources {
			sources[i] = string(source)
		}
		args = append(args, "--setting-sources", strings.Join(sources, ","))
	}
	args = append(args, "--disable-builtin-skills")
	for _, dir := range opts.AdditionalDirectories {
		args = append(args, "--add-dir", dir)
	}
	if opts.MaxTurns != nil {
		args = append(args, "--max-turns", strconv.Itoa(*opts.MaxTurns))
	}
	if opts.ForkSession != nil && *opts.ForkSession {
		args = append(args, "--fork-session")
	}
	for _, plugin := range opts.Plugins {
		if plugin.Type == "local" {
			args = append(args, "--plugin-dir", plugin.Path)
		}
	}
	names := make([]string, 0, len(opts.ExtraArgs))
	for name := range opts.ExtraArgs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		args = append(args, "--"+name)
		if value := opts.ExtraArgs[name]; value != nil {
			args = append(args, *value)
		}
	}
	return args, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.buildSettingsArg
// -------------------------------------------------------------------------
// 对象分支先排除将被显式 securityScan 整组覆盖的值，再通过 JSON 统一其余嵌套
// map/slice 的形态。合并发生在会话副本上，空字符串代表缺省参数。
func (b *runtimeLaunchOptionsBuilder) buildSettingsArg() (string, error) {
	var path *SettingsString
	var object SettingsObject
	switch settings := b.options.Settings.(type) {
	case SettingsString:
		path = &settings
	case *SettingsString:
		path = settings
	case SettingsObject:
		object = settings
	case *SettingsObject:
		if settings != nil {
			object = *settings
		}
	}
	mcpPolicyRules, err := b.collectMcpPolicyPermissionRules()
	if err != nil {
		return "", err
	}
	checkpointing := b.options.EnableFileCheckpointing != nil && *b.options.EnableFileCheckpointing
	merged := make(map[string]any)
	if path != nil {
		if *path == "" || (len(mcpPolicyRules) == 0 && !checkpointing && b.options.SecurityScan == nil && len(b.options.AdditionalDirectories) == 0) {
			return string(*path), nil
		}
		settings, err := b.readSettingsFile(string(*path))
		if err != nil {
			return "", err
		}
		merged = settings
	} else if object != nil {
		if _, exists := object["securityScan"]; b.options.SecurityScan != nil && exists {
			object = maps.Clone(object)
			delete(object, "securityScan")
		}
		data, err := json.Marshal(object)
		if err != nil {
			return "", err
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if err = decoder.Decode(&merged); err != nil {
			return "", err
		}
	}
	b.applySettingsCompatibility(merged)
	b.applyAdditionalDirectories(merged)
	b.applyMcpPolicyRules(merged, mcpPolicyRules)
	b.applySecurityScanSetting(merged)
	b.applyFileCheckpointingSetting(merged)
	if len(merged) == 0 {
		return "", nil
	}
	if path != nil {
		return b.writeGeneratedSettingsFile(merged)
	}
	data, err := json.Marshal(merged)
	return string(data), err
}

func (b *runtimeLaunchOptionsBuilder) applyFileCheckpointingSetting(settings map[string]any) {
	if b.options.EnableFileCheckpointing != nil && *b.options.EnableFileCheckpointing {
		withFileCheckpointingSetting(settings)
	}
}

func (b *runtimeLaunchOptionsBuilder) applySecurityScanSetting(settings map[string]any) {
	if scan := b.options.SecurityScan; scan != nil {
		settings["securityScan"] = normalizeSecurityScanOptions(*scan)
	}
}

func (b *runtimeLaunchOptionsBuilder) applySettingsCompatibility(settings map[string]any) {
	permissions, _ := settings["permissions"].(map[string]any)
	if mode, exists := permissions["defaultMode"]; exists {
		if _, array := settings["general"].([]any); !array {
			general, _ := settings["general"].(map[string]any)
			if general == nil {
				general = make(map[string]any)
			}
			if converted := b.toQoderDefaultPermissionMode(mode); converted != "" {
				if _, explicit := general["defaultPermissionMode"]; !explicit {
					general["defaultPermissionMode"] = converted
				}
			}
			settings["general"] = general
		}
	}
	if permissions["disableBypassPermissionsMode"] == "disable" {
		security, _ := settings["security"].(map[string]any)
		if security == nil {
			security = make(map[string]any)
		}
		security["disableYoloMode"] = true
		settings["security"] = security
	}
}

func (b *runtimeLaunchOptionsBuilder) toQoderDefaultPermissionMode(mode any) string {
	value, _ := mode.(string)
	switch value {
	case "acceptEdits":
		return "accept_edits"
	case "bypassPermissions", "yolo":
		return "bypass_permissions"
	case "dontAsk":
		return "dont_ask"
	case "default", "accept_edits", "bypass_permissions", "dont_ask", "plan", "auto":
		return value
	default:
		return ""
	}
}

func (b *runtimeLaunchOptionsBuilder) applyAdditionalDirectories(settings map[string]any) {
	dirs := b.options.AdditionalDirectories
	if len(dirs) == 0 {
		return
	}
	if _, array := settings["permissions"].([]any); array {
		return
	}
	permissions, _ := settings["permissions"].(map[string]any)
	if permissions == nil {
		permissions = make(map[string]any)
	}
	existing, _ := permissions["additionalDirectories"].([]any)
	var existingNames []string
	for _, dir := range existing {
		if dir, ok := dir.(string); ok {
			existingNames = append(existingNames, dir)
		}
	}
	count := len(existingNames)
	addUnique(&existingNames, dirs)
	for _, dir := range existingNames[count:] {
		existing = append(existing, dir)
	}
	permissions["additionalDirectories"] = existing
	settings["permissions"] = permissions
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.buildCliMcpServers
// -------------------------------------------------------------------------
// 规范化后的 JSON 对象包含传输字段和工具覆盖。
func (b *runtimeLaunchOptionsBuilder) buildCliMcpServers() (map[string]json.RawMessage, error) {
	servers := make(map[string]json.RawMessage, len(b.options.McpServers))
	for name, config := range b.options.McpServers {
		normalized, err := internal_mcp.NormalizeMcpServerForCLI(name, config, b.options.McpToolPolicies[name])
		if err != nil {
			return nil, err
		}
		servers[name] = normalized
	}
	return servers, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.collectMcpPolicyPermissionRules
// -------------------------------------------------------------------------
// Go map 按服务名排序，单个服务的策略顺序保留。
func (b *runtimeLaunchOptionsBuilder) collectMcpPolicyPermissionRules() (map[string][]string, error) {
	policiesByServer := make(map[string][]types.McpServerToolPolicy)
	maps.Copy(policiesByServer, b.options.McpToolPolicies)
	for name, config := range b.options.McpServers {
		if policies := internal_mcp.McpProcessToolPolicies(config); policies != nil {
			policiesByServer[name] = slices.Concat(policiesByServer[name], *policies)
		}
	}
	rules := make(map[string][]string)
	for _, server := range slices.Sorted(maps.Keys(policiesByServer)) {
		for _, policy := range policiesByServer[server] {
			rule, err := buildMcpRuleName(server, policy.Name)
			if err != nil {
				return nil, err
			}
			if policy.PermissionPolicy != nil {
				switch *policy.PermissionPolicy {
				case types.McpToolPermissionAlwaysAllow:
					rules["allow"] = append(rules["allow"], rule)
				case types.McpToolPermissionAlwaysAsk:
					rules["ask"] = append(rules["ask"], rule)
				case types.McpToolPermissionAlwaysDeny:
					rules["deny"] = append(rules["deny"], rule)
				}
			}
		}
	}
	return rules, nil
}

func (b *runtimeLaunchOptionsBuilder) applyMcpPolicyRules(settings map[string]any, rules map[string][]string) {
	if len(rules) == 0 {
		return
	}
	permissions, _ := settings["permissions"].(map[string]any)
	if permissions == nil {
		permissions = make(map[string]any)
	}
	settings["permissions"] = permissions
	for _, key := range []string{"allow", "ask", "deny"} {
		existing, _ := permissions[key].([]any)
		values := append([]any{}, existing...)
		seen := make(map[string]struct{}, len(values))
		for _, value := range values {
			if rule, ok := value.(string); ok {
				seen[rule] = struct{}{}
			}
		}
		for _, rule := range rules[key] {
			if _, exists := seen[rule]; !exists {
				seen[rule] = struct{}{}
				values = append(values, rule)
			}
		}
		permissions[key] = values
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.readSettingsFile
// -------------------------------------------------------------------------
// TS JSON.parse 校验整份文件，UseNumber 保留动态设置字段的大数。
func (b *runtimeLaunchOptionsBuilder) readSettingsFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw := strings.Trim(string(data), utils.ECMAScriptWhitespace)
	if raw == "" {
		return make(map[string]any), nil
	}
	if !json.Valid([]byte(raw)) {
		var invalid json.RawMessage
		return nil, json.Unmarshal([]byte(raw), &invalid)
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("Settings file must contain a JSON object.")
	}
	return object, nil
}

func (b *runtimeLaunchOptionsBuilder) writeGeneratedSettingsFile(settings map[string]any) (string, error) {
	data, err := json.Marshal(settings)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "qoder-agent-sdk-settings-")
	if err != nil {
		return "", err
	}
	b.generatedSettingsDir = dir
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		b.cleanupGeneratedSettings()
		return "", err
	}
	return path, nil
}

// CleanupAuthPayload 删除为启动准备的一次性凭证及其临时目录。
func (b *runtimeLaunchOptionsBuilder) createAuthPayloadFile(auth types.InternalAuthOptions) error {
	payload, err := b.BuildSDKAuthPayload(auth)
	if err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "qoder-sdk-auth-")
	if err != nil {
		return err
	}
	b.authPayloadPath = filepath.Join(dir, "payload.json")
	if err := os.Chmod(dir, 0700); err != nil {
		b.CleanupAuthPayload()
		return err
	}
	if err := os.WriteFile(b.authPayloadPath, data, 0600); err != nil {
		b.CleanupAuthPayload()
		return err
	}
	if err := os.Chmod(b.authPayloadPath, 0600); err != nil {
		b.CleanupAuthPayload()
		return err
	}
	if b.diagnostics != nil {
		b.diagnostics.Record(b.logPrefix+" Auth payload created: type="+auth.Type()+", path="+b.authPayloadPath, nil)
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.createAuthPayloadFile, buildSdkAuthPayload
// -------------------------------------------------------------------------
// daemon 使用构建器自身提供的最小接口复用环境和临时文件生命周期。
func (b *runtimeLaunchOptionsBuilder) BuildSDKAuthPayload(auth types.InternalAuthOptions) (types.SDKAuthPayload, error) {
	return buildSDKAuthPayload(auth, b.options.Env)
}

func buildSDKAuthPayload(auth types.InternalAuthOptions, env map[string]*string) (types.SDKAuthPayload, error) {
	switch value := auth.(type) {
	case types.AccessTokenAuthOptions:
		token, err := resolveAccessToken(value, env)
		return types.SDKAccessTokenAuthPayload{AccessToken: token}, err
	case *types.AccessTokenAuthOptions:
		if value != nil {
			return buildSDKAuthPayload(*value, env)
		}
	case types.QodercliAuthOptions:
		return types.SDKQodercliAuthPayload{}, nil
	case *types.QodercliAuthOptions:
		if value != nil {
			return types.SDKQodercliAuthPayload{}, nil
		}
	case types.JobTokenAuthOptions:
		return types.SDKJobTokenAuthPayload{}, nil
	case *types.JobTokenAuthOptions:
		if value != nil {
			return types.SDKJobTokenAuthPayload{}, nil
		}
	case types.ServiceAccountAuthOptions:
		switch source := value.ServiceAccountCredentials.(type) {
		case types.ServiceAccountKeyCredentials:
			if source.ServiceAccountKey != nil {
				key, err := resolveServiceAccountKey(source.ServiceAccountKey, env)
				return types.SDKServiceAccountKeyAuthPayload{ServiceAccountKey: key}, err
			}
		case *types.ServiceAccountKeyCredentials:
			if source != nil {
				return buildSDKAuthPayload(types.ServiceAccountAuthOptions{ServiceAccountCredentials: *source}, env)
			}
		case types.ServiceAccountTokenCredentials:
			if source.FetchServiceAccountToken != nil {
				return types.SDKServiceAccountTokenAuthPayload{}, nil
			}
		case *types.ServiceAccountTokenCredentials:
			if source != nil {
				return buildSDKAuthPayload(types.ServiceAccountAuthOptions{ServiceAccountCredentials: *source}, env)
			}
		}
		return nil, errors.New("Service Account auth requires exactly one credential source: serviceAccountKey or fetchServiceAccountToken")
	case *types.ServiceAccountAuthOptions:
		if value != nil {
			return buildSDKAuthPayload(*value, env)
		}
	}
	return nil, errors.New("auth is missing its credential options")
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  resolveServiceAccountKey
// -------------------------------------------------------------------------
// 已知具名凭证分支后，Go 直接传递 TS 的 serviceAccountKey 字段。
func resolveServiceAccountKey(input types.ServiceAccountKeyInput, env map[string]*string) (string, error) {
	switch key := input.(type) {
	case types.LiteralCredential:
		if key != "" {
			return string(key), nil
		}
	case *types.LiteralCredential:
		if key != nil {
			return resolveServiceAccountKey(*key, env)
		}
	case types.EnvVarCredential:
		if value := credentialEnvValue(env, key.EnvVar); value != "" {
			return value, nil
		}
		return "", &AuthServiceAccountEnvVarError{EnvVar: key.EnvVar}
	case *types.EnvVarCredential:
		if key != nil {
			return resolveServiceAccountKey(*key, env)
		}
	}
	return "", errors.New("Service Account key authentication requires serviceAccountKey")
}

func resolveAccessToken(auth types.AccessTokenAuthOptions, env map[string]*string) (string, error) {
	switch token := auth.AccessToken.(type) {
	case types.LiteralCredential:
		return string(token), nil
	case *types.LiteralCredential:
		if token != nil {
			return string(*token), nil
		}
	case types.EnvVarCredential:
		if value := credentialEnvValue(env, token.EnvVar); value != "" {
			return value, nil
		}
		return "", &AuthAccessTokenEnvVarError{EnvVar: token.EnvVar}
	case *types.EnvVarCredential:
		if token != nil {
			return resolveAccessToken(types.AccessTokenAuthOptions{AccessToken: *token}, env)
		}
	}
	return "", errors.New("Access Token authentication requires accessToken")
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  resolveServiceAccountKey, resolveAccessToken
// -------------------------------------------------------------------------
// 显式存在的 nil 环境变量覆盖宿主值，对应 Object.hasOwn 加 undefined。
func credentialEnvValue(env map[string]*string, name string) string {
	if value, exists := env[name]; exists {
		if value == nil {
			return ""
		}
		return *value
	}
	return os.Getenv(name)
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.prepare, resolveDefaultCliPath
// -------------------------------------------------------------------------
// ctx 约束本次备用 CLI 的运行时获取。其调用方负责退出后清理认证文件。
func PrepareHostActionLaunch(ctx context.Context, cliPath *string, options RuntimeLaunchOptions) (string, []string, func(), error) {
	builder := &runtimeLaunchOptionsBuilder{options: options}
	if options.Auth != nil {
		if err := builder.createAuthPayloadFile(options.Auth); err != nil {
			return "", nil, nil, err
		}
	}
	env, err := builder.buildEnv()
	if err != nil {
		builder.CleanupAuthPayload()
		return "", nil, nil, err
	}
	launchEnv := environmentList(env)
	path, err := ResolveProcessCLI(ctx, cliPath, "", launchEnv)
	if err != nil {
		builder.CleanupAuthPayload()
		return "", nil, nil, err
	}
	return path, launchEnv, builder.CleanupAuthPayload, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.prepare
// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  prepareDaemonRuntimeLaunch
// -------------------------------------------------------------------------
// TS 双向依赖 core/process-transport → daemon/start-daemon → core/runtime-launch-options。
// Go 的 core 在调用 daemon 前将解析结果传给它，以保持 core → daemon 的单向依赖。
// ctx 约束本次启动准备和托管运行时获取，握手在进程启动后单独计时。
func prepareDaemonLaunch(ctx context.Context, options daemon.StartDaemonOptions) (daemon.PreparedDaemonLaunch, error) {
	if err := daemon.ValidateStartDaemonTimeouts(options); err != nil {
		return daemon.PreparedDaemonLaunch{}, err
	}
	debugFile := options.DebugFile
	if debugFile == nil {
		if path := daemon.DefaultDaemonDiagnosticsFile(options.Debug, os.Getenv(SDK_CONFIG_DIR_ENV), os.Getenv(SDK_CLI_HOME_ENV), SDK_CONFIG_DIR_NAME); path != "" {
			debugFile = &path
		}
	}
	diagnostics := NewSdkDiagnostics(SdkDiagnosticsOptions{
		Debug:     options.Debug,
		DebugFile: debugFile,
		Stderr:    options.Stderr,
	})
	builder := &runtimeLaunchOptionsBuilder{
		options: RuntimeLaunchOptions{
			Auth:                  options.Auth,
			Env:                   options.Env,
			Proxy:                 options.Proxy,
			VPCEndpoint:           options.VPCEndpoint,
			McpClientCapabilities: options.McpClientCapabilities,
		},
		diagnostics: diagnostics,
		logPrefix:   "[RuntimeLaunch]",
	}
	var payload types.SDKAuthPayload
	if options.Auth != nil {
		if err := builder.createAuthPayloadFile(options.Auth); err != nil {
			return daemon.PreparedDaemonLaunch{}, err
		}
		var err error
		payload, err = builder.BuildSDKAuthPayload(options.Auth)
		if err != nil {
			builder.CleanupAuthPayload()
			return daemon.PreparedDaemonLaunch{}, err
		}
	}
	env, err := builder.buildEnv()
	if err != nil {
		builder.CleanupAuthPayload()
		return daemon.PreparedDaemonLaunch{}, err
	}
	env["QODER_AGENT_SDK_DAEMON"] = "1"
	worker := workerDaemonLaunchPreparation{
		options: options,
		env:     env,
	}
	var launch daemon.PreparedDaemonLaunch
	workerRequested := options.LaunchMode != nil && *options.LaunchMode == "worker"
	if workerRequested && HasResolvableQoderWorkerRuntime(options.PathToQoderWorkerRuntime) {
		launch, err = worker.Prepare()
		if err != nil {
			builder.CleanupAuthPayload()
			return daemon.PreparedDaemonLaunch{}, err
		}
	} else {
		if workerRequested {
			diagnostics.Record("[DaemonLaunch] worker runtime is unavailable; falling back to process", nil)
		}
		launchEnv := environmentList(env)
		cliPath, resolveErr := resolveProcessCLI(ctx, options.PathToQoderCLIExecutable, "", launchEnv, diagnostics)
		if resolveErr != nil {
			builder.CleanupAuthPayload()
			return daemon.PreparedDaemonLaunch{}, resolveErr
		}
		launch = daemon.PrepareDaemonRuntimeLaunch(options, cliPath, nil, launchEnv)
		launch.Fallback = worker
	}
	launch.Diagnostics = diagnostics
	launch.AuthPayload, launch.AuthPayloads = payload, builder
	launch.Usage = UsageNormalizer{}
	return launch, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  startDaemon, prepareDaemonRuntimeLaunch
// -------------------------------------------------------------------------
// 通过 daemon 的最小接口延迟检查和准备 Worker。core 解析产物与环境，
// daemon 只在 Process 启动错误符合回退条件时调用，以保持单向依赖。
type workerDaemonLaunchPreparation struct {
	options daemon.StartDaemonOptions
	env     map[string]string
}

func (w workerDaemonLaunchPreparation) Available() bool { return HasResolvableQoderWorkerRuntime(nil) }

func (w workerDaemonLaunchPreparation) Prepare() (daemon.PreparedDaemonLaunch, error) {
	path, err := PrepareQoderWorkerRuntimePath(ResolveQoderWorkerRuntimePath(w.options.PathToQoderWorkerRuntime), "")
	if err != nil {
		return daemon.PreparedDaemonLaunch{}, err
	}
	env := maps.Clone(w.env)
	env[WorkerRuntimeAssetRootEnv] = filepath.Dir(path)
	return daemon.PrepareDaemonRuntimeLaunch(w.options, "", &path, environmentList(env)), nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  startDaemon
// -------------------------------------------------------------------------
// core 负责准备运行时，再交给 daemon 启动，避免 daemon 反向导入 core。ctx 约束本次启动。
func StartDaemon(ctx context.Context, options daemon.StartDaemonOptions) (daemon.Daemon, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	launch, err := prepareDaemonLaunch(ctx, options)
	if err != nil {
		return nil, err
	}
	d, err := daemon.StartPreparedDaemon(ctx, options, launch)
	if err != nil {
		return nil, publicDaemonError(err)
	}
	return &managedDaemon{d}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/global-daemon.ts  acquireDefaultDaemon
// -------------------------------------------------------------------------
// core 绑定具体的启动准备器，默认实例的选择和共享仍由 daemon 负责。
func AcquireDefaultDaemon(options daemon.StartDaemonOptions) daemon.Daemon {
	return &managedDaemon{daemon.AcquireDefaultDaemon(options, daemonLaunchPreparation{options})}
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptionsBuilder.prepare
// -------------------------------------------------------------------------
// 共享 daemon 的获胜启动任务才解析或物化运行时；复用已就绪或正在启动的实例时不读写文件。
type daemonLaunchPreparation struct{ options daemon.StartDaemonOptions }

func (p daemonLaunchPreparation) Prepare() (daemon.PreparedDaemonLaunch, error) {
	return prepareDaemonLaunch(context.Background(), p.options)
}
