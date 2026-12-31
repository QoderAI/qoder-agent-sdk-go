package types

import (
	"context"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// PluginScope 是 CLI 可修改的插件安装作用域。
type PluginScope string

const (
	PluginScopeUser    PluginScope = "user"
	PluginScopeProject PluginScope = "project"
	PluginScopeLocal   PluginScope = "local"
)

type ListPluginsOptions struct {
	CWD     *string // CWD 用于解析项目和本地插件状态及启用情况。
	OrgID   *string
	CLIPath *string // CLIPath 可指定 qodercli 可执行文件或 Qoder Worker 运行时入口。
	Env     map[string]string
}

type PluginToggleOptions struct {
	CWD     *string      // CWD 用于解析项目和本地插件状态。
	Scope   *PluginScope // Scope 缺省时由 qodercli 推断已安装插件的作用域。
	CLIPath *string      // CLIPath 可指定 qodercli 可执行文件或 Qoder Worker 运行时入口。
	Env     map[string]string
}

type InstallPluginOptions struct {
	CWD     *string      // CWD 用于解析项目和本地插件状态。
	Scope   *PluginScope // Scope 缺省为 user。
	CLIPath *string      // CLIPath 可指定 qodercli 可执行文件或 Qoder Worker 运行时入口。
	Env     map[string]string
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/plugins.ts  UninstallPluginOptions
// -------------------------------------------------------------------------
// 展开 InstallPluginOptions 的字段，便于调用方直接初始化卸载选项。
type UninstallPluginOptions struct {
	CWD     *string      // CWD 用于解析项目和本地插件状态。
	Scope   *PluginScope // Scope 缺省为 user。
	CLIPath *string      // CLIPath 可指定 qodercli 可执行文件或 Qoder Worker 运行时入口。
	Env     map[string]string

	KeepData *bool // KeepData 为 true 时保留插件的数据目录。
}

type PluginResources struct {
	Skills []struct {
		Name         string  `json:"name"`
		Description  *string `json:"description,omitempty"`
		ArgumentHint *string `json:"argumentHint,omitempty"`
	} `json:"skills"`
	Agents []struct {
		Name        string  `json:"name"`
		Description *string `json:"description,omitempty"`
		Color       *string `json:"color,omitempty"`
	} `json:"agents"`
	McpServers []struct {
		Name        string  `json:"name"`
		Description *string `json:"description,omitempty"`
		Type        *string `json:"type,omitempty"`
	} `json:"mcpServers"`
	Commands []struct {
		Name         string  `json:"name"`
		Description  *string `json:"description,omitempty"`
		ArgumentHint *string `json:"argumentHint,omitempty"`
	} `json:"commands"`
	Hooks []struct {
		Event   string  `json:"event"`
		Matcher *string `json:"matcher,omitempty"`
		Type    string  `json:"type"`
	} `json:"hooks"`
}

type PluginDetails struct {
	protocol.PluginInfo
	ID          string          `json:"id"`
	Source      string          `json:"source"`
	Version     string          `json:"version"`
	Scope       string          `json:"scope"`
	Enabled     bool            `json:"enabled"`
	CanDisable  bool            `json:"canDisable"`
	DisplayName *string         `json:"displayName,omitempty"`
	Description *string         `json:"description,omitempty"`
	InstalledAt *string         `json:"installedAt,omitempty"`
	LastUpdated *string         `json:"lastUpdated,omitempty"`
	ProjectPath *string         `json:"projectPath,omitempty"` // ProjectPath 是 CLI 提供的项目或本地作用域条目的项目根目录。
	Resources   PluginResources `json:"resources"`
}

type InstallPluginResult struct {
	PluginID string `json:"pluginId"`
	Version  string `json:"version"` // Version 在 CLI 省略版本时为 local。
	Path     string `json:"path"`
}

type UninstallPluginResult struct {
	PluginID          string   `json:"pluginId"`
	FullyRemoved      bool     `json:"fullyRemoved"`
	ReverseDependents []string `json:"reverseDependents"` // ReverseDependents 是依赖该插件的插件 ID，CLI 省略时为空列表。
}

type PluginValidationSeverity string

const (
	PluginValidationSeverityError   PluginValidationSeverity = "error"
	PluginValidationSeverityWarning PluginValidationSeverity = "warning"
)

type PluginValidationPhase string

const (
	PluginValidationPhaseTarget         PluginValidationPhase = "target"
	PluginValidationPhaseManifest       PluginValidationPhase = "manifest"
	PluginValidationPhaseComponent      PluginValidationPhase = "component"
	PluginValidationPhaseLoadSimulation PluginValidationPhase = "load-simulation"
	PluginValidationPhaseInstallability PluginValidationPhase = "installability"
)

type PluginValidationPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type PluginValidationLocation struct {
	Path        string  `json:"path"`
	JSONPointer *string `json:"jsonPointer,omitempty"`
	Range       *struct {
		Start PluginValidationPosition `json:"start"`
		End   PluginValidationPosition `json:"end"`
	} `json:"range,omitempty"`
}

type PluginValidationDiagnostic struct {
	Severity   PluginValidationSeverity  `json:"severity"`
	Code       string                    `json:"code"`
	Message    string                    `json:"message"`
	Phase      PluginValidationPhase     `json:"phase"`
	Location   *PluginValidationLocation `json:"location,omitempty"`
	Suggestion *string                   `json:"suggestion,omitempty"`
}

type PluginValidationReport struct {
	SchemaVersion int `json:"schemaVersion"` // SchemaVersion 是报告格式版本，当前为 1。
	Validator     struct {
		Name    string `json:"name"` // Name 是当前发行版的首选 CLI 命令名。
		Version string `json:"version"`
	} `json:"validator"`
	Valid  bool `json:"valid"`
	Target struct {
		InputPath    string  `json:"inputPath"`
		ResolvedPath string  `json:"resolvedPath"`
		ManifestPath *string `json:"manifestPath,omitempty"`
	} `json:"target"`
	Plugin *struct {
		Name        string  `json:"name"`
		Version     *string `json:"version,omitempty"`
		DisplayName *string `json:"displayName,omitempty"`
	} `json:"plugin,omitempty"`
	Diagnostics []PluginValidationDiagnostic `json:"diagnostics"`
	Summary     struct {
		ErrorCount     int `json:"errorCount"`
		WarningCount   int `json:"warningCount"`
		ComponentCount int `json:"componentCount"`
	} `json:"summary"`
	Resources *PluginResources `json:"resources,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/plugins.ts  PluginValidationDaemon, ValidatePluginOptions
// -------------------------------------------------------------------------
// 校验只依赖以下三个方法。全局入口绑定 State 为 daemon.DaemonState、Options 为
// *daemon.ValidatePluginsOptions，daemon.Daemon 隐式实现此接口。
// 这样解除 internal/daemon → internal/types → internal/daemon 的循环依赖。
type PluginValidationDaemon[State ~string, Options any] interface {
	State() State
	SupportsCapability(capability string) bool
	ValidatePlugins(ctx context.Context, paths []string, options Options) ([]PluginValidationReport, error) // ctx 约束本次 daemon 请求。
}

type ValidatePluginOptions[State ~string, Options any] struct {
	CLIPath *string // CLIPath 可指定 qodercli 可执行文件或 Qoder Worker 运行时入口。
	Env     map[string]string

	// Daemon 就绪且公告 daemon_validate_plugins_v1 时，在 daemon 进程内校验。
	// 缺省或能力不可用时回退到独立运行时。
	Daemon PluginValidationDaemon[State, Options]
}
