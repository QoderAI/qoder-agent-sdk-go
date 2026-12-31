package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
)

var allSettingSources = [...]types.ResolvedSettingSource{
	types.SettingSourceFromOptionsUser,
	types.SettingSourceFromOptionsProject,
	types.SettingSourceFromOptionsLocal,
}
var unsafeKeys = map[string]bool{
	"__proto__":   true,
	"constructor": true,
	"prototype":   true,
}
var configDirectoryNamePattern = regexp.MustCompile(`^[\pL\pN\pM._ -]+$`)
var reservedConfigDirectoryNamePattern = regexp.MustCompile(`(?i)^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)`)
var protectedConfigDirectoryNames = map[string]bool{
	".git":             true,
	".svn":             true,
	".hg":              true,
	".vscode":          true,
	".idea":            true,
	".husky":           true,
	".github":          true,
	"node_modules":     true,
	"bower_components": true,
}

var shallowMergePaths = map[string]bool{
	"mcpServers":             true,
	"providers":              true,
	"skillOverrides":         true,
	"enabledPlugins":         true,
	"extraKnownMarketplaces": true,
	"pluginConfigs":          true,
}

var unionPaths = map[string]bool{
	"context.fileFiltering.customIgnoreFilePaths": true,
	"tools.exclude":                           true,
	"mcp.enabledProjectMcpServers":            true,
	"mcp.disabledProjectMcpServers":           true,
	"security.approvedExternalImportProjects": true,
	"advanced.excludedEnvVars":                true,
	"extensions.disabled":                     true,
	"extensions.workspacesWithMigrationNudge": true,
	"plugins.enabled":                         true,
	"plugins.disabled":                        true,
	"skills.disabled":                         true,
	"blockedMarketplaces":                     true,
	"allowedHttpHookUrls":                     true,
}

type jsonObject = map[string]any
type mergeStrategy string

const (
	shallow mergeStrategy = "shallow"
	union   mergeStrategy = "union"
	concat  mergeStrategy = "concat"
)

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  isPlainObject
// -------------------------------------------------------------------------
// Go 解码器只把 JSON 对象交给 map，已经排除了原型、数组和 null。
func isPlainObject(value any) (jsonObject, bool) {
	object, ok := value.(jsonObject)
	return object, ok && object != nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  stripJsonComments
// -------------------------------------------------------------------------
// 在 UTF-8 字节上处理 ASCII 语法符号，用同长度的空格替换注释并保留换行。
func stripJSONComments(input string) []byte {
	input = strings.TrimPrefix(input, "\ufeff")
	output := make([]byte, len(input))
	var inString, escaped, lineComment, blockComment bool
	for i := 0; i < len(input); i++ {
		char := input[i]
		var next byte
		if i+1 < len(input) {
			next = input[i+1]
		}
		switch {
		case lineComment:
			if char == '\n' || char == '\r' {
				lineComment = false
				output[i] = char
			} else {
				output[i] = ' '
			}
		case blockComment:
			switch {
			case char == '*' && next == '/':
				blockComment = false
				output[i], output[i+1] = ' ', ' '
				i++
			case char == '\n' || char == '\r':
				output[i] = char
			default:
				output[i] = ' '
			}
		case inString:
			output[i] = char
			switch {
			case escaped:
				escaped = false
			case char == '\\':
				escaped = true
			case char == '"':
				inString = false
			}
		case char == '"':
			inString = true
			output[i] = char
		case char == '/' && next == '/':
			lineComment = true
			output[i], output[i+1] = ' ', ' '
			i++
		case char == '/' && next == '*':
			blockComment = true
			output[i], output[i+1] = ' ', ' '
			i++
		default:
			output[i] = char
		}
	}
	return output
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  parseSettingsObject
// -------------------------------------------------------------------------
// 合并前保留动态对象和值，以免未知字段和大数在反复转换时丢失。
func parseSettingsObject(content, description string) (jsonObject, error) {
	raw := stripJSONComments(content)
	if !json.Valid(raw) {
		var value json.RawMessage
		return nil, fmt.Errorf("Unable to parse settings from %s: %w", description, json.Unmarshal(raw, &value))
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var parsed any
	if err := decoder.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("Unable to parse settings from %s: %w", description, err)
	}
	object, ok := isPlainObject(parsed)
	if !ok {
		return nil, fmt.Errorf("Settings from %s must be a JSON object", description)
	}
	return cloneObject(object), nil
}

func cloneValue(value any) any {
	switch value := value.(type) {
	case []any:
		cloned := make([]any, len(value))
		for i, entry := range value {
			cloned[i] = cloneValue(entry)
		}
		return cloned
	case jsonObject:
		return cloneObject(value)
	default:
		return value
	}
}

func cloneObject(value jsonObject) jsonObject {
	result := make(jsonObject, len(value))
	for key, entry := range value {
		if !unsafeKeys[key] {
			result[key] = cloneValue(entry)
		}
	}
	return result
}

func mergeStrategyFor(pathParts []string) mergeStrategy {
	pathKey := strings.Join(pathParts, ".")
	switch {
	case shallowMergePaths[pathKey] || (len(pathParts) == 2 && pathParts[0] == "providers"):
		return shallow
	case unionPaths[pathKey]:
		return union
	case len(pathParts) == 2 && pathParts[0] == "hooks":
		return concat
	default:
		return ""
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  mergeInto
// -------------------------------------------------------------------------
// Go 的动态 JSON 值使用类型断言区分对象和数组，保留原合并优先顺序。
// pathParts 每次进入递归时只向后的元素写入，合并不保留传入的切片。
func mergeInto(target, source jsonObject, pathParts []string) {
	for key, sourceValue := range source {
		if unsafeKeys[key] {
			continue
		}
		nextPath := append(pathParts, key)
		targetValue := target[key]
		strategy := mergeStrategyFor(nextPath)
		targetObject, targetIsObject := isPlainObject(targetValue)
		sourceObject, sourceIsObject := isPlainObject(sourceValue)
		if strategy == shallow && isTruthy(targetValue) && isTruthy(sourceValue) {
			merged := cloneObject(targetObject)
			maps.Copy(merged, cloneObject(sourceObject))
			target[key] = merged
			continue
		}
		if targetArray, ok := targetValue.([]any); ok {
			incoming, ok := sourceValue.([]any)
			if !ok {
				incoming = []any{sourceValue}
			}
			if strategy == concat {
				target[key] = cloneValue(slices.Concat(targetArray, incoming))
				continue
			}
			if strategy == union {
				target[key] = cloneValue(unionValues(targetArray, incoming))
				continue
			}
		}
		switch {
		case targetIsObject && sourceIsObject:
			mergeInto(targetObject, sourceObject, nextPath)
		case sourceIsObject:
			nested := make(jsonObject, len(sourceObject))
			mergeInto(nested, sourceObject, nextPath)
			target[key] = nested
		default:
			target[key] = cloneValue(sourceValue)
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  mergeInto
// -------------------------------------------------------------------------
// Go 通过类型判断复现浅合并分支中的 JS 真值转换。
func isTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case json.Number:
		number, _ := value.Float64()
		return number != 0
	default:
		return true
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  mergeInto
// -------------------------------------------------------------------------
// 模拟 Set 的 SameValueZero 去重。JSON 对象和数组各有身份，数值按 JS number 比较。
func unionValues(target, incoming []any) []any {
	result := make([]any, 0, len(target)+len(incoming))
	seen := make(map[any]bool, cap(result))
	for _, entries := range [][]any{target, incoming} {
		for _, entry := range entries {
			key := entry
			switch value := entry.(type) {
			case []any, jsonObject:
				result = append(result, entry)
				continue
			case json.Number:
				key, _ = value.Float64()
			}
			if !seen[key] {
				result = append(result, entry)
				seen[key] = true
			}
		}
	}
	return result
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  resolveDirectoryName
// -------------------------------------------------------------------------
// 用具名结构表达 TS 的匿名返回对象，保留用户和项目目录的区分。
type directoryNames struct {
	user    string
	project string
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  resolveDirectoryName
// -------------------------------------------------------------------------
// settings 只需要宿主环境中的目录名。Go 用 x/text 执行相同的 NFC 归一化。
func resolveDirectoryName(configured string) (directoryNames, error) {
	if configured == "" {
		return directoryNames{user: core.SDK_CONFIG_DIR_NAME, project: core.SDK_PROJECT_CONFIG_DIR_NAME}, nil
	}
	value := norm.NFC.String(configured)
	length := utf8.RuneCountInString(value)
	if length < 1 || length > 64 || strings.HasPrefix(value, " ") || strings.HasSuffix(value, " ") ||
		strings.HasSuffix(value, ".") || !configDirectoryNamePattern.MatchString(value) ||
		reservedConfigDirectoryNamePattern.MatchString(value) {
		return directoryNames{}, fmt.Errorf("%s must be a valid directory name", core.SDK_CONFIG_DIR_NAME_ENV)
	}
	if protectedConfigDirectoryNames[strings.ToLower(value)] {
		return directoryNames{}, fmt.Errorf("%s must not use a protected directory name", core.SDK_CONFIG_DIR_NAME_ENV)
	}
	return directoryNames{user: value, project: value}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  loadFileSource, resolveSettings
// -------------------------------------------------------------------------
// 原始对象留给合并和溯源，公开 Sources 仍交付冻结的具名 Settings。
type loadedFileSource struct {
	types.ResolvedSettingsSource
	object jsonObject
}

func loadFileSource(source types.ResolvedSettingSource, filePath string) (*loadedFileSource, error) {
	content, err := os.ReadFile(filePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filePath)
	if err != nil {
		return nil, err
	}
	object, err := parseSettingsObject(string(content), path)
	if err != nil {
		return nil, err
	}
	var settings types.Settings
	if err = decodeSettings(object, &settings); err != nil {
		return nil, fmt.Errorf("Unable to decode settings from %s: %w", path, err)
	}
	return &loadedFileSource{
		ResolvedSettingsSource: types.ResolvedSettingsSource{
			Source:   source,
			Path:     &path,
			Settings: settings,
		},
		object: object,
	}, nil
}

// ResolveSettings 按用户、项目、本地的顺序加载并合并配置。
// 缺少文件时跳过该来源。读取失败或配置无效时返回错误。
//
// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  resolveSettings
// -------------------------------------------------------------------------
// nil 对应默认参数。逐个文件同步读取保留 TS 的顺序和首个失败。
func ResolveSettings(options *types.ResolveSettingsOptions) (types.ResolvedSettings, error) {
	if options == nil {
		options = &types.ResolveSettingsOptions{}
	}
	cwd := ""
	if options.CWD != nil {
		cwd = *options.CWD
	}
	cwd, err := filepath.Abs(cwd)
	if err != nil {
		return types.ResolvedSettings{}, err
	}
	names, err := resolveDirectoryName(os.Getenv(core.SDK_CONFIG_DIR_NAME_ENV))
	if err != nil {
		return types.ResolvedSettings{}, err
	}
	configuredCLIHome, set := os.LookupEnv(core.SDK_CLI_HOME_ENV)
	if !set {
		configuredCLIHome = os.Getenv("GEMINI_CLI_HOME")
	}
	cliHome := resolvePath(cwd, configuredCLIHome)
	if configuredCLIHome == "" {
		cliHome, err = os.UserHomeDir()
		if err != nil {
			current, userErr := user.Current()
			if userErr != nil {
				return types.ResolvedSettings{}, err
			}
			cliHome = current.HomeDir
		}
		cliHome, err = filepath.Abs(cliHome)
		if err != nil {
			return types.ResolvedSettings{}, err
		}
	}
	userRoot := filepath.Join(cliHome, names.user)
	if configuredRoot := os.Getenv(core.SDK_CONFIG_DIR_ENV); configuredRoot != "" {
		userRoot = resolvePath(cwd, configuredRoot)
	}
	projectRoot := filepath.Join(cwd, names.project)
	enabled := allSettingSources[:]
	if options.SettingSources != nil {
		enabled = *options.SettingSources
	}
	isWorkspaceHome := cliHome == cwd

	var sources []*loadedFileSource
	for _, candidate := range [...]struct {
		source types.ResolvedSettingSource
		path   string
	}{
		{types.SettingSourceFromOptionsUser, filepath.Join(userRoot, "settings.json")},
		{types.SettingSourceFromOptionsProject, filepath.Join(projectRoot, "settings.json")},
		{types.SettingSourceFromOptionsLocal, filepath.Join(projectRoot, "settings.local.json")},
	} {
		if !slices.Contains(enabled, candidate.source) || (isWorkspaceHome && candidate.source != types.SettingSourceFromOptionsUser) {
			continue
		}
		source, err := loadFileSource(candidate.source, candidate.path)
		if err != nil {
			return types.ResolvedSettings{}, err
		}
		if source != nil {
			sources = append(sources, source)
		}
	}
	effective := make(jsonObject)
	provenance := make(map[string]types.SettingsProvenanceEntry)
	resolvedSources := make([]types.ResolvedSettingsSource, 0, len(sources))
	for _, source := range sources {
		mergeInto(effective, source.object, nil)
		for key := range source.object {
			provenance[key] = types.SettingsProvenanceEntry{Source: source.Source, Path: source.Path}
		}
		resolvedSources = append(resolvedSources, source.ResolvedSettingsSource)
	}

	result := types.ResolvedSettings{Provenance: provenance, Sources: resolvedSources}
	if err = decodeSettings(effective, &result.Effective); err != nil {
		return types.ResolvedSettings{}, fmt.Errorf("Unable to decode merged settings: %w", err)
	}
	return result, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  resolveSettings
// -------------------------------------------------------------------------
// filepath.Join 不会像 Node path.resolve 那样用后置绝对路径替换根路径。
// Windows 无卷号的绝对路径在 cwd 的卷上解析。
func resolvePath(cwd, value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	if filepath.VolumeName(cwd) != "" && len(value) != 0 && os.IsPathSeparator(value[0]) {
		return filepath.Clean(filepath.VolumeName(cwd) + value)
	}
	return filepath.Join(cwd, value)
}

// -------------------------------------------------------------------------
// TS 适配层: src/settings/resolve-settings.ts  parseSettingsObject, resolveSettings
// -------------------------------------------------------------------------
// 公开 Go Settings 的具名字段按既有 JSON 契约解码，其余字段保留原始 JSON。
func decodeSettings(object jsonObject, settings *types.Settings) error {
	data, err := json.Marshal(object)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, settings)
}
