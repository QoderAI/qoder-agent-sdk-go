package types

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type DaemonMcpServerSource string
type DaemonMcpTransport string

// DaemonMcpAuthMethod 区分 daemon 执行的 OAuth、产品网关代理授权和无需授权的本地传输。
type DaemonMcpAuthMethod string
type DaemonMcpServerStatus string

const (
	DaemonMcpServerSourceUser       DaemonMcpServerSource = "user"
	DaemonMcpServerSourcePlugin     DaemonMcpServerSource = "plugin"
	DaemonMcpServerSourceEnterprise DaemonMcpServerSource = "enterprise"

	DaemonMcpTransportStdio   DaemonMcpTransport = "stdio"
	DaemonMcpTransportSse     DaemonMcpTransport = "sse"
	DaemonMcpTransportHttp    DaemonMcpTransport = "http"
	DaemonMcpTransportWs      DaemonMcpTransport = "ws"
	DaemonMcpTransportUnknown DaemonMcpTransport = "unknown"

	DaemonMcpAuthMethodNone     DaemonMcpAuthMethod = "none"
	DaemonMcpAuthMethodOAuth    DaemonMcpAuthMethod = "oauth"
	DaemonMcpAuthMethodBrokered DaemonMcpAuthMethod = "brokered"

	DaemonMcpServerStatusConnected    DaemonMcpServerStatus = "connected"
	DaemonMcpServerStatusConnecting   DaemonMcpServerStatus = "connecting"
	DaemonMcpServerStatusDisconnected DaemonMcpServerStatus = "disconnected"
	DaemonMcpServerStatusAuthRequired DaemonMcpServerStatus = "auth_required"
	DaemonMcpServerStatusDisabled     DaemonMcpServerStatus = "disabled"
)

// DaemonMcpServer 描述 daemon 已知的 MCP 服务器及其配置、连接和授权状态。
//
// Config 保存可完整回写的原始用户配置，变量保持未展开，密钥仍在其中。
// 插件和企业服务器的配置为空对象。
type DaemonMcpServer struct {
	ServerID       string                `json:"serverId"`  // ServerID 是 daemon 返回的不透明标识，应原样传回。
	ConfigKey      string                `json:"configKey"` // ConfigKey 是用户设置中的 mcpServers 键，或插件、企业服务器的规范运行时名称。
	Source         DaemonMcpServerSource `json:"source"`
	PluginID       *string               `json:"pluginId,omitempty"` // PluginID 和 PluginName 只在插件声明的服务器上出现。
	PluginName     *string               `json:"pluginName,omitempty"`
	DisplayName    *string               `json:"displayName,omitempty"` // DisplayName 是企业级服务器的展示名称。
	OriginalName   *string               `json:"originalName,omitempty"`
	CanDisable     *bool                 `json:"canDisable,omitempty"` // CanDisable 表示当前企业策略允许 set_enabled。
	Writable       bool                  `json:"writable"`             // Writable 表示可通过配置方法编辑。只有用户级条目可写。
	Transport      DaemonMcpTransport    `json:"transport"`
	AuthMethod     DaemonMcpAuthMethod   `json:"authMethod"`
	Config         map[string]any        `json:"config"`
	Enabled        bool                  `json:"enabled"`
	Status         DaemonMcpServerStatus `json:"status"`          // Status 对企业条目仅报告 unknown 或 disabled，无会话级连接状态。
	Error          *string               `json:"error,omitempty"` // Error 是服务器未连接时的最近连接错误。
	HasCredentials bool                  `json:"hasCredentials"`
}

type DaemonMcpServerList struct {
	ConfigPath     string                  `json:"configPath"`
	ConfigVersion  string                  `json:"configVersion"` // ConfigVersion 在写入时用作 ExpectedVersion。
	Servers        []DaemonMcpServer       `json:"servers"`
	InvalidEntries []DaemonMcpInvalidEntry `json:"invalidEntries"` // InvalidEntries 是 daemon 无法加载的用户条目。可从 Config 读取并提交更新修复。
}

type DaemonMcpInvalidEntry struct {
	ConfigKey string          `json:"configKey"`
	Message   string          `json:"message"`
	Config    *map[string]any `json:"config,omitempty"` // Config 保存原始设置。原条目不是对象时缺省。
	Issues    []string        `json:"issues"`           // Issues 每项描述一个问题。旧 daemon 可能返回空列表。
}

type DaemonMcpTool struct {
	Name        string          `json:"name"`
	Description *string         `json:"description,omitempty"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations *map[string]any `json:"annotations,omitempty"`
	Meta        *map[string]any `json:"_meta,omitempty"`      // Meta 是服务端工具的 _meta，包括 ui.visibility、ui.resourceUri 等。
	Definition  *map[string]any `json:"definition,omitempty"` // Definition 保留原始 tools/list 条目，包括新增字段。
}

// DaemonMcpServerInfo 是已连接服务器的协议详情。
type DaemonMcpServerInfo struct {
	Source       string         `json:"source"` // Source 对旧连接为 initialize，对 2026-07-28 连接为 discover。
	Capabilities map[string]any `json:"capabilities"`
	Raw          map[string]any `json:"raw"`
}

type DaemonMcpServerChange string

const (
	DaemonMcpServerChangeTools     DaemonMcpServerChange = "tools"
	DaemonMcpServerChangeResources DaemonMcpServerChange = "resources"
	DaemonMcpServerChangePrompts   DaemonMcpServerChange = "prompts"
	DaemonMcpServerChangeStatus    DaemonMcpServerChange = "status"
)

// DaemonMcpServerUpdatedEvent 在连接池内服务器的目录或状态发生变化时由 daemon 推送。
type DaemonMcpServerUpdatedEvent struct {
	ServerID   string                `json:"serverId"`
	Change     DaemonMcpServerChange `json:"change"`
	ToolsCount *int                  `json:"toolsCount,omitempty"`
	Error      *map[string]any       `json:"error,omitempty"`
}

// DaemonMcpWriteSync 表示写入的生效范围。all_sessions 更新连接池和所有已打开的会话，
// 是否已完成见 DaemonMcpSessionSync.SessionsSettled，超时后可在后台继续。
// hot_reload 由运行中的会话通过配置热加载应用，new_sessions 只影响后续打开的会话。
type DaemonMcpWriteSync string

const (
	DaemonMcpWriteSyncAllSessions DaemonMcpWriteSync = "all_sessions"
	DaemonMcpWriteSyncHotReload   DaemonMcpWriteSync = "hot_reload"
	DaemonMcpWriteSyncNewSessions DaemonMcpWriteSync = "new_sessions"
)

type DaemonMcpValidateResult struct {
	Valid         bool   `json:"valid"`
	ConfigVersion string `json:"configVersion"`
	Items         []struct {
		ConfigKey string   `json:"configKey"`
		OK        bool     `json:"ok"`
		Issues    []string `json:"issues"`
		Preview   *string  `json:"preview,omitempty"`
	} `json:"items"`
	ConfirmToken *string `json:"confirmToken,omitempty"` // ConfirmToken 用于提交替换或删除现有条目的批次。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/daemon-mcp.ts  DaemonMcpEditItem
// -------------------------------------------------------------------------
// daemon.mcp.edit_servers 的每种 op 对应一个具名条目类型，编码时写入该分支的固定 op。
type DaemonMcpEditItem interface {
	isDaemonMcpEditItem()
}

type DaemonMcpEditCreateItem struct {
	ConfigKey  string         `json:"configKey"`
	Config     map[string]any `json:"config"`
	OnConflict *string        `json:"onConflict,omitempty"` // OnConflict 默认为 reject。选择 replace 时必须带上校验获得的确认令牌。
}

type DaemonMcpEditUpdateItem struct {
	ServerID  *string        `json:"serverId,omitempty"`
	ConfigKey *string        `json:"configKey,omitempty"`
	Mode      string         `json:"mode"` // Mode 为 replace 时替换可编辑字段，为 merge 时合并顶层字段。
	Config    map[string]any `json:"config"`
}

type DaemonMcpEditDeleteItem struct {
	ServerID  *string `json:"serverId,omitempty"`
	ConfigKey *string `json:"configKey,omitempty"`
}

type DaemonMcpEditSetEnabledItem struct {
	ServerID string `json:"serverId"`
	Enabled  bool   `json:"enabled"`
}

func (DaemonMcpEditCreateItem) isDaemonMcpEditItem()     {}
func (DaemonMcpEditUpdateItem) isDaemonMcpEditItem()     {}
func (DaemonMcpEditDeleteItem) isDaemonMcpEditItem()     {}
func (DaemonMcpEditSetEnabledItem) isDaemonMcpEditItem() {}

func (item DaemonMcpEditCreateItem) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditCreateItem
	return json.Marshal(struct {
		Op string `json:"op"`
		fields
	}{Op: "create", fields: fields(item)})
}

func (item DaemonMcpEditUpdateItem) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditUpdateItem
	return json.Marshal(struct {
		Op string `json:"op"`
		fields
	}{Op: "update", fields: fields(item)})
}

func (item DaemonMcpEditDeleteItem) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditDeleteItem
	return json.Marshal(struct {
		Op string `json:"op"`
		fields
	}{Op: "delete", fields: fields(item)})
}

func (item DaemonMcpEditSetEnabledItem) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditSetEnabledItem
	return json.Marshal(struct {
		Op string `json:"op"`
		fields
	}{Op: "set_enabled", fields: fields(item)})
}

type DaemonMcpEditInput struct {
	Mode            string              `json:"mode"`                      // Mode 为 validate 时只检查批次，为 apply 时实际写入。
	ExpectedVersion *string             `json:"expectedVersion,omitempty"` // ExpectedVersion 在 apply 时必填。所有条目都是 set_enabled 的批次可以省略。
	ConfirmToken    *string             `json:"confirmToken,omitempty"`
	Items           []DaemonMcpEditItem `json:"items"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/daemon-mcp.ts  DaemonMcpEditItemResult
// -------------------------------------------------------------------------
// 每种返回类型保留对应 TS 分支的必填字段，并在编码时写入该分支的固定 op。
type DaemonMcpEditItemResult interface {
	isDaemonMcpEditItemResult()
}

type DaemonMcpEditCreateItemResult struct {
	ConfigKey string `json:"configKey"`
	ServerID  string `json:"serverId"`
	Action    string `json:"action"`
}

type DaemonMcpEditUpdateItemResult struct {
	ServerID string `json:"serverId"`
}

type DaemonMcpEditDeleteItemResult struct {
	Deleted            string `json:"deleted"`
	CredentialsDeleted bool   `json:"credentialsDeleted"`
}

type DaemonMcpEditSetEnabledItemResult struct {
	Server DaemonMcpServer `json:"server"`
}

func (DaemonMcpEditCreateItemResult) isDaemonMcpEditItemResult()     {}
func (DaemonMcpEditUpdateItemResult) isDaemonMcpEditItemResult()     {}
func (DaemonMcpEditDeleteItemResult) isDaemonMcpEditItemResult()     {}
func (DaemonMcpEditSetEnabledItemResult) isDaemonMcpEditItemResult() {}

func (item DaemonMcpEditCreateItemResult) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditCreateItemResult
	return json.Marshal(struct {
		Op string `json:"op"`
		fields
	}{Op: "create", fields: fields(item)})
}

func (item DaemonMcpEditUpdateItemResult) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditUpdateItemResult
	return json.Marshal(struct {
		Op string `json:"op"`
		fields
	}{Op: "update", fields: fields(item)})
}

func (item DaemonMcpEditDeleteItemResult) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditDeleteItemResult
	return json.Marshal(struct {
		Op string `json:"op"`
		fields
	}{Op: "delete", fields: fields(item)})
}

func (item DaemonMcpEditSetEnabledItemResult) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditSetEnabledItemResult
	return json.Marshal(struct {
		Op string `json:"op"`
		fields
	}{Op: "set_enabled", fields: fields(item)})
}

// DaemonMcpSessionSync 描述写入后已打开会话的刷新情况。旧 daemon 可省略两个字段。
type DaemonMcpSessionSync struct {
	Sessions        *[]DaemonMcpSessionReload `json:"sessions,omitempty"`
	SessionsSettled *bool                     `json:"sessionsSettled,omitempty"` // SessionsSettled 在刷新超时或失败时为 false，此时 Sessions 为空，刷新仍可在后台继续。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/daemon-mcp.ts  DaemonMcpEditResult
// -------------------------------------------------------------------------
// 校验和提交的结果各自嵌入共享的会话同步字段，编码时派生各自的 mode。
type DaemonMcpEditResult interface {
	isDaemonMcpEditResult()
}

type DaemonMcpEditValidateResult struct {
	DaemonMcpSessionSync
	Validation DaemonMcpValidateResult `json:"validation"`
}

type DaemonMcpEditApplyResult struct {
	DaemonMcpSessionSync
	ConfigVersion string                    `json:"configVersion"`
	Sync          DaemonMcpWriteSync        `json:"sync"`
	Results       []DaemonMcpEditItemResult `json:"results"`
}

func (DaemonMcpEditValidateResult) isDaemonMcpEditResult() {}
func (DaemonMcpEditApplyResult) isDaemonMcpEditResult()    {}

func (item DaemonMcpEditValidateResult) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditValidateResult
	return json.Marshal(struct {
		Mode string `json:"mode"`
		fields
	}{Mode: "validate", fields: fields(item)})
}

func (item DaemonMcpEditApplyResult) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpEditApplyResult
	return json.Marshal(struct {
		Mode string `json:"mode"`
		fields
	}{Mode: "apply", fields: fields(item)})
}

// DaemonMcpServerDetail 包含一台服务器的概要、协议详情和当前工具目录。
type DaemonMcpServerDetail struct {
	ServerID string               `json:"serverId"`
	Server   *DaemonMcpServer     `json:"server"`
	Info     *DaemonMcpServerInfo `json:"info"`
	Tools    []DaemonMcpTool      `json:"tools"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/daemon-mcp.ts  DaemonMcpAuthInput
// -------------------------------------------------------------------------
// 每种授权 action 对应一种输入类型，编码时写入该分支的固定 action。
type DaemonMcpAuthInput interface {
	isDaemonMcpAuthInput()
}

type DaemonMcpAuthStartInput struct {
	ServerID    string  `json:"serverId"`
	RedirectURI *string `json:"redirectUri,omitempty"`
}

type DaemonMcpAuthCompleteInput struct {
	ServerID    string `json:"serverId"`
	CallbackURL string `json:"callbackUrl"`
}

type DaemonMcpAuthCancelInput struct {
	ServerID string `json:"serverId"`
}

type DaemonMcpAuthClearInput struct {
	ServerID string `json:"serverId"`
}

func (DaemonMcpAuthStartInput) isDaemonMcpAuthInput()    {}
func (DaemonMcpAuthCompleteInput) isDaemonMcpAuthInput() {}
func (DaemonMcpAuthCancelInput) isDaemonMcpAuthInput()   {}
func (DaemonMcpAuthClearInput) isDaemonMcpAuthInput()    {}

func (input DaemonMcpAuthStartInput) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpAuthStartInput
	return json.Marshal(struct {
		Action string `json:"action"`
		fields
	}{Action: "start", fields: fields(input)})
}

func (input DaemonMcpAuthCompleteInput) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpAuthCompleteInput
	return json.Marshal(struct {
		Action string `json:"action"`
		fields
	}{Action: "complete", fields: fields(input)})
}

func (input DaemonMcpAuthCancelInput) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpAuthCancelInput
	return json.Marshal(struct {
		Action string `json:"action"`
		fields
	}{Action: "cancel", fields: fields(input)})
}

func (input DaemonMcpAuthClearInput) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpAuthClearInput
	return json.Marshal(struct {
		Action string `json:"action"`
		fields
	}{Action: "clear", fields: fields(input)})
}

type DaemonMcpAuthResult struct {
	RequiresUserAction *bool            `json:"requiresUserAction,omitempty"` // RequiresUserAction 为 false 时，已存储的凭证足够，无需提示用户操作。
	AuthURL            *string          `json:"authUrl,omitempty"`            // AuthURL 供宿主在用户浏览器中打开。
	ExpiresAt          *int64           `json:"expiresAt,omitempty"`          // ExpiresAt 是 Unix 毫秒时间戳，未完成的授权届时被取消。
	Server             *DaemonMcpServer `json:"server,omitempty"`             // Server 在授权完成或清空后返回。
	Cancelled          *bool            `json:"cancelled,omitempty"`
	Reason             *string          `json:"reason,omitempty"`
	CredentialsDeleted *bool            `json:"credentialsDeleted,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/daemon-mcp.ts  DaemonMcpApi
// -------------------------------------------------------------------------
// 工具名、参数和 _meta 合并到 Go MCP SDK 的 CallToolParams，工具和资源结果使用该 SDK 的类型。
// 用 RPC 的 ctx 表示 TS 的 options.signal，使请求可取消。
//
// DaemonMcpApi 提供无需打开会话的服务器管理、工具调用、资源访问和授权。
//
// SubscribeResource 返回取消本次订阅的函数。订阅请求可取消，返回的清理函数报告退订失败。
// 同一资源的订阅请求可重叠等待回执，资源更新监听器可并发执行。
type DaemonMcpApi interface {
	ListServers(ctx context.Context) (DaemonMcpServerList, error)
	GetServer(ctx context.Context, serverID string) (DaemonMcpServerDetail, error)
	EditServers(ctx context.Context, input DaemonMcpEditInput) (DaemonMcpEditResult, error)
	ReconnectServer(ctx context.Context, serverID string) (DaemonMcpServer, error)
	ReloadServers(ctx context.Context, options *DaemonMcpReloadOptions) (DaemonMcpReloadResult, error)
	CallTool(ctx context.Context, serverID string, params *mcp.CallToolParams) (*mcp.CallToolResult, error)
	ListResources(ctx context.Context, serverID string, cursor *string) (*mcp.ListResourcesResult, error)
	ReadResource(ctx context.Context, serverID, uri string) (*mcp.ReadResourceResult, error)
	SubscribeResource(ctx context.Context, serverID, uri string, listener func(DaemonMcpResourceUpdatedEvent) error) (func() error, error)
	UnsubscribeResource(ctx context.Context, serverID, uri string) error
	OnServerUpdated(listener func(DaemonMcpServerUpdatedEvent) error) func()
	Auth(ctx context.Context, input DaemonMcpAuthInput) (DaemonMcpAuthResult, error)
}

type DaemonMcpReloadOptions struct {
	ServerIDs []string // ServerIDs 指定要刷新的服务器。省略时全量刷新。
}

// DaemonMcpResourceUpdatedEvent 在连接池内服务器的已订阅资源变化时推送。
type DaemonMcpResourceUpdatedEvent struct {
	ServerID string `json:"serverId"`
	URI      string `json:"uri"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/daemon-mcp.ts  DaemonMcpSessionReload
// -------------------------------------------------------------------------
// 记录一次 ReloadServers 中单个已打开会话的刷新结果。编码时从成功或失败分支派生 ok。
type DaemonMcpSessionReload interface {
	isDaemonMcpSessionReload()
}

type DaemonMcpSessionReloadSuccess struct {
	SessionID string    `json:"sessionId"`
	Added     *[]string `json:"added,omitempty"` // Added、Removed 和 Changed 使用会话侧的服务器名称。
	Removed   *[]string `json:"removed,omitempty"`
	Changed   *[]string `json:"changed,omitempty"`
	Pending   *[]string `json:"pending,omitempty"` // Pending 包含等待用户批准、尚未连接的项目服务器。
	Skipped   *string   `json:"skipped,omitempty"` // Skipped 为 not_started 时表示尚未加载，为 not_applicable 时表示当前会话无对应企业资源。
}

type DaemonMcpSessionReloadFailure struct {
	SessionID string `json:"sessionId"`
	Error     string `json:"error"`
}

func (DaemonMcpSessionReloadSuccess) isDaemonMcpSessionReload() {}
func (DaemonMcpSessionReloadFailure) isDaemonMcpSessionReload() {}

func (session DaemonMcpSessionReloadSuccess) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpSessionReloadSuccess
	return json.Marshal(struct {
		OK bool `json:"ok"`
		fields
	}{OK: true, fields: fields(session)})
}

func (session DaemonMcpSessionReloadFailure) MarshalJSON() ([]byte, error) {
	type fields DaemonMcpSessionReloadFailure
	return json.Marshal(struct {
		OK bool `json:"ok"`
		fields
	}{OK: false, fields: fields(session)})
}

// DaemonMcpReloadResult 描述重读用户设置和用户级插件后，连接池和已打开会话的刷新结果。
// 只有变化的服务器才会重新连接，未变化的服务器保留其连接。
type DaemonMcpReloadResult struct {
	Added           []string                 `json:"added"` // Added、Removed、Changed 和 Unchanged 是按不透明 ServerID 汇总的连接池差异。
	Removed         []string                 `json:"removed"`
	Changed         []string                 `json:"changed"`
	Unchanged       []string                 `json:"unchanged"`
	Sessions        []DaemonMcpSessionReload `json:"sessions"`
	SessionsSettled *bool                    `json:"sessionsSettled,omitempty"` // SessionsSettled 在刷新超时或失败时为 false。Sessions 为空，刷新可在后台继续。
}
