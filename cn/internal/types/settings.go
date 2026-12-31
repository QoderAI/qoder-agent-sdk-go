package types

import (
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/types/settings.ts  Settings.skillListingMaxDescChars
// -------------------------------------------------------------------------
// Go 使用可选整数表示字符数上限。Extra 可透传更新版 CLI 引入的设置。
type Settings struct {
	General                    *GeneralSettings                        `json:"general,omitempty"`
	Security                   *SecuritySettings                       `json:"security,omitempty"`
	Permissions                *PermissionSettings                     `json:"permissions,omitempty"`
	Mcp                        *McpSettings                            `json:"mcp,omitempty"`
	Model                      *string                                 `json:"model,omitempty"`
	OutputStyle                *string                                 `json:"outputStyle,omitempty"`
	SkillOverrides             *map[string]protocol.SkillOverrideState `json:"skillOverrides,omitempty"`
	SkillListingMaxDescChars   *int                                    `json:"skillListingMaxDescChars,omitempty"` // 技能描述的字符数上限，省略时由 CLI 默认使用 300。
	SkillListingBudgetFraction *float64                                `json:"skillListingBudgetFraction,omitempty"`
	EnabledPlugins             *map[string]EnabledPluginSetting        `json:"enabledPlugins,omitempty"`
	PluginConfigs              *map[string]PluginConfigSettings        `json:"pluginConfigs,omitempty"`
	Extra                      map[string]json.RawMessage              `json:"-"`
}

type GeneralSettings struct {
	FileCheckpointing *FileCheckpointingSettings `json:"fileCheckpointing,omitempty"`
	Extra             map[string]json.RawMessage `json:"-"`
}
type FileCheckpointingSettings struct {
	Enabled *bool                      `json:"enabled,omitempty"`
	Extra   map[string]json.RawMessage `json:"-"`
}
type SecuritySettings struct {
	DisableYoloMode *bool                      `json:"disableYoloMode,omitempty"`
	Extra           map[string]json.RawMessage `json:"-"`
}
type disableMode struct{}

func (disableMode) JSONLiteral() string { return `"disable"` }

type DisableBypassPermissionsMode = utils.Literal[disableMode]
type PermissionSettings struct {
	Allow                        *[]string                     `json:"allow,omitempty"`
	Deny                         *[]string                     `json:"deny,omitempty"`
	Ask                          *[]string                     `json:"ask,omitempty"`
	DefaultMode                  *PermissionMode               `json:"defaultMode,omitempty"`
	DisableBypassPermissionsMode *DisableBypassPermissionsMode `json:"disableBypassPermissionsMode,omitempty"`
	AdditionalDirectories        *[]string                     `json:"additionalDirectories,omitempty"`
	Extra                        map[string]json.RawMessage    `json:"-"`
}
type McpSettings struct {
	LazyLoad *bool                      `json:"lazyLoad,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/settings.ts  Settings.enabledPlugins, Settings.pluginConfigs
// -------------------------------------------------------------------------
// 按原 JSON 类型区分启用插件和 MCP 参数的分支，保留显式空列表、空对象和 false。
type EnabledPluginSetting interface{ isEnabledPluginSetting() }
type EnabledPluginList []string
type EnabledPluginBool bool
type EnabledPluginObject map[string]json.RawMessage

func (EnabledPluginList) isEnabledPluginSetting()   {}
func (EnabledPluginBool) isEnabledPluginSetting()   {}
func (EnabledPluginObject) isEnabledPluginSetting() {}

type PluginConfigSettings struct {
	McpServers *map[string]map[string]PluginConfigValue `json:"mcpServers,omitempty"`
}
type PluginConfigValue interface{ isPluginConfigValue() }
type PluginConfigString string
type PluginConfigNumber float64
type PluginConfigBool bool
type PluginConfigStrings []string

func (PluginConfigString) isPluginConfigValue()  {}
func (PluginConfigNumber) isPluginConfigValue()  {}
func (PluginConfigBool) isPluginConfigValue()    {}
func (PluginConfigStrings) isPluginConfigValue() {}

func decodeSettingValue[T any](data []byte, value T) (T, error) {
	err := json.Unmarshal(data, &value)
	return value, err
}
func decodePluginConfigValue(raw json.RawMessage) (PluginConfigValue, error) {
	switch raw[0] {
	case '"':
		return decodeSettingValue(raw, PluginConfigString(""))
	case '[':
		return decodeSettingValue(raw, PluginConfigStrings{})
	case 't', 'f':
		return decodeSettingValue(raw, PluginConfigBool(false))
	case 'n', '{':
		return nil, fmt.Errorf("invalid MCP plugin configuration value: %s", raw)
	default:
		return decodeSettingValue(raw, PluginConfigNumber(0))
	}
}
func (p *PluginConfigSettings) UnmarshalJSON(data []byte) error {
	var wire struct {
		Servers *map[string]map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	var decoded PluginConfigSettings
	if wire.Servers != nil {
		servers := make(map[string]map[string]PluginConfigValue, len(*wire.Servers))
		for name, entries := range *wire.Servers {
			values := make(map[string]PluginConfigValue, len(entries))
			for key, raw := range entries {
				value, err := decodePluginConfigValue(raw)
				if err != nil {
					return fmt.Errorf("plugin server %s field %s: %w", name, key, err)
				}
				values[key] = value
			}
			servers[name] = values
		}
		decoded.McpServers = &servers
	}
	*p = decoded
	return nil
}

var settingsKeys = []string{"general", "security", "permissions", "mcp", "model", "outputStyle", "skillOverrides", "skillListingMaxDescChars", "skillListingBudgetFraction", "enabledPlugins", "pluginConfigs"}
var permissionSettingsKeys = []string{"allow", "deny", "ask", "defaultMode", "disableBypassPermissionsMode", "additionalDirectories"}

// -------------------------------------------------------------------------
// TS 适配层: src/types/settings.ts  Settings
// -------------------------------------------------------------------------
// 保留每层具有索引签名的对象的未知键，具名字段优先。
func (s Settings) MarshalJSON() ([]byte, error) {
	type fields Settings
	return utils.MarshalJSONObjectWithExtra(fields(s), s.Extra, settingsKeys...)
}
func (s *Settings) UnmarshalJSON(data []byte) error {
	type fields Settings
	var wire struct {
		fields
		Enabled *map[string]json.RawMessage `json:"enabledPlugins"`
	}
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &wire, settingsKeys...)
	if err != nil {
		return err
	}
	if wire.Enabled != nil {
		plugins := make(map[string]EnabledPluginSetting, len(*wire.Enabled))
		for name, raw := range *wire.Enabled {
			var v EnabledPluginSetting
			switch raw[0] {
			case '[':
				v, err = decodeSettingValue(raw, EnabledPluginList{})
			case 't', 'f':
				v, err = decodeSettingValue(raw, EnabledPluginBool(false))
			case '{':
				v, err = decodeSettingValue(raw, EnabledPluginObject{})
			default:
				return fmt.Errorf("invalid enabled plugin setting for %s", name)
			}
			if err != nil {
				return err
			}
			plugins[name] = v
		}
		wire.fields.EnabledPlugins = &plugins
	}
	wire.fields.Extra = extra
	*s = Settings(wire.fields)
	return nil
}
func (s GeneralSettings) MarshalJSON() ([]byte, error) {
	type fields GeneralSettings
	return utils.MarshalJSONObjectWithExtra(fields(s), s.Extra, "fileCheckpointing")
}
func (s *GeneralSettings) UnmarshalJSON(data []byte) error {
	type fields GeneralSettings
	var v fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &v, "fileCheckpointing")
	if err != nil {
		return err
	}
	v.Extra = extra
	*s = GeneralSettings(v)
	return nil
}
func (s FileCheckpointingSettings) MarshalJSON() ([]byte, error) {
	type fields FileCheckpointingSettings
	return utils.MarshalJSONObjectWithExtra(fields(s), s.Extra, "enabled")
}
func (s *FileCheckpointingSettings) UnmarshalJSON(data []byte) error {
	type fields FileCheckpointingSettings
	var v fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &v, "enabled")
	if err != nil {
		return err
	}
	v.Extra = extra
	*s = FileCheckpointingSettings(v)
	return nil
}
func (s SecuritySettings) MarshalJSON() ([]byte, error) {
	type fields SecuritySettings
	return utils.MarshalJSONObjectWithExtra(fields(s), s.Extra, "disableYoloMode")
}
func (s *SecuritySettings) UnmarshalJSON(data []byte) error {
	type fields SecuritySettings
	var v fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &v, "disableYoloMode")
	if err != nil {
		return err
	}
	v.Extra = extra
	*s = SecuritySettings(v)
	return nil
}
func (s PermissionSettings) MarshalJSON() ([]byte, error) {
	type fields PermissionSettings
	return utils.MarshalJSONObjectWithExtra(fields(s), s.Extra, permissionSettingsKeys...)
}
func (s *PermissionSettings) UnmarshalJSON(data []byte) error {
	type fields PermissionSettings
	var v fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &v, permissionSettingsKeys...)
	if err != nil {
		return err
	}
	v.Extra = extra
	*s = PermissionSettings(v)
	return nil
}
func (s McpSettings) MarshalJSON() ([]byte, error) {
	type fields McpSettings
	return utils.MarshalJSONObjectWithExtra(fields(s), s.Extra, "lazyLoad")
}
func (s *McpSettings) UnmarshalJSON(data []byte) error {
	type fields McpSettings
	var v fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &v, "lazyLoad")
	if err != nil {
		return err
	}
	v.Extra = extra
	*s = McpSettings(v)
	return nil
}

type ResolvedSettingSource = SettingSourceFromOptions

type ResolvedSettingsSource struct {
	Source   ResolvedSettingSource `json:"source"`
	Settings Settings              `json:"settings"`
	Path     *string               `json:"path,omitempty"`
}

type SettingsProvenanceEntry struct {
	Source ResolvedSettingSource `json:"source"`
	Path   *string               `json:"path,omitempty"`
}

type ResolveSettingsOptions struct {
	CWD            *string                     `json:"cwd,omitempty"`            // CWD 是解析项目和本地配置时使用的目录。
	SettingSources *[]SettingSourceFromOptions `json:"settingSources,omitempty"` // SettingSources 限制要加载的文件来源。省略加载全部，显式空列表不加载任何来源。
}

type ResolvedSettings struct {
	Effective  Settings                           `json:"effective"`  // Effective 是按优先级合并后的配置。
	Provenance map[string]SettingsProvenanceEntry `json:"provenance"` // Provenance 记录各顶层键获胜的来源及文件路径。
	Sources    []ResolvedSettingsSource           `json:"sources"`    // Sources 记录读取到的来源，按用户、项目、本地的顺序排列。
}

var escalatingDefaultModes = map[PermissionMode]bool{
	PermissionModeBypassPermissions: true,
	PermissionModeYolo:              true,
	PermissionModeAuto:              true,
	PermissionModeAcceptEdits:       true,
}

// FilterEscalatingDefaultMode 用于应用 SDK 设置前，移除由项目设置胜出的提权默认模式。
// 这些模式包括 bypassPermissions、yolo、auto 和 acceptEdits。
//
// -------------------------------------------------------------------------
// TS 适配层: src/types/settings.ts  filterEscalatingDefaultMode
// -------------------------------------------------------------------------
// 保留冻结的 Go error 返回值。结构赋值对应 TS 的浅拷贝，删除模式时单独复制 permissions。
func FilterEscalatingDefaultMode(resolved ResolvedSettings) (Settings, error) {
	effective := resolved.Effective
	if effective.Permissions == nil || effective.Permissions.DefaultMode == nil ||
		!escalatingDefaultModes[*effective.Permissions.DefaultMode] {
		return effective, nil
	}
	for i := len(resolved.Sources) - 1; i >= 0; i-- {
		source := resolved.Sources[i]
		if source.Settings.Permissions == nil || source.Settings.Permissions.DefaultMode == nil {
			continue
		}
		if source.Source == SettingSourceFromOptionsProject {
			permissions := *effective.Permissions
			permissions.DefaultMode = nil
			effective.Permissions = &permissions
		}
		return effective, nil
	}
	return effective, nil
}
