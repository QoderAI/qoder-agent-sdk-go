package daemon

import (
	"bytes"
	"encoding/json"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
)

func fromMcpServerWire(wire daemonMcpServerWire) types.DaemonMcpServer {
	return types.DaemonMcpServer(wire)
}

func fromMcpServerListWire(raw wireObject) (types.DaemonMcpServerList, error) {
	var wire struct {
		ConfigPath     string                `json:"config_path"`
		ConfigVersion  string                `json:"config_version"`
		Servers        []daemonMcpServerWire `json:"servers"`
		InvalidEntries []struct {
			ConfigKey string          `json:"config_key"`
			Message   string          `json:"message"`
			Config    *map[string]any `json:"config,omitempty"`
			Issues    []string        `json:"issues,omitempty"`
		} `json:"invalid_entries"`
	}
	if err := decodeMcpObject(raw, &wire); err != nil {
		return types.DaemonMcpServerList{}, err
	}
	result := types.DaemonMcpServerList{
		ConfigPath:     wire.ConfigPath,
		ConfigVersion:  wire.ConfigVersion,
		Servers:        make([]types.DaemonMcpServer, len(wire.Servers)),
		InvalidEntries: make([]types.DaemonMcpInvalidEntry, len(wire.InvalidEntries)),
	}
	for i, entry := range wire.Servers {
		result.Servers[i] = fromMcpServerWire(entry)
	}
	for i, entry := range wire.InvalidEntries {
		if entry.Issues == nil {
			entry.Issues = []string{}
		}
		result.InvalidEntries[i] = types.DaemonMcpInvalidEntry(entry)
	}
	return result, nil
}

func fromMcpToolWire(wire daemonMcpToolWire) types.DaemonMcpTool {
	return types.DaemonMcpTool(wire)
}

func fromValidateMcpServersWire(raw wireObject) (types.DaemonMcpValidateResult, error) {
	var wire struct {
		Valid         bool    `json:"valid"`
		ConfigVersion string  `json:"config_version"`
		ConfirmToken  *string `json:"confirm_token"`
		Items         []struct {
			ConfigKey string   `json:"config_key"`
			OK        bool     `json:"ok"`
			Issues    []string `json:"issues"`
			Preview   *string  `json:"preview,omitempty"`
		} `json:"items"`
	}
	if err := decodeMcpObject(raw, &wire); err != nil {
		return types.DaemonMcpValidateResult{}, err
	}
	result := types.DaemonMcpValidateResult{
		Valid:         wire.Valid,
		ConfigVersion: wire.ConfigVersion,
		ConfirmToken:  wire.ConfirmToken,
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/daemon-mcp.ts  fromValidateMcpServersWire
	// -------------------------------------------------------------------------
	// 保留公开匿名类型，不增加公开条目定义。
	items := make([]struct {
		ConfigKey string   `json:"configKey"`
		OK        bool     `json:"ok"`
		Issues    []string `json:"issues"`
		Preview   *string  `json:"preview,omitempty"`
	}, len(wire.Items))
	for i, item := range wire.Items {
		items[i].ConfigKey = item.ConfigKey
		items[i].OK = item.OK
		items[i].Issues = item.Issues
		items[i].Preview = item.Preview
	}
	result.Items = items
	return result, nil
}

func fromReloadMcpServersWire(raw wireObject) (types.DaemonMcpReloadResult, error) {
	var wire struct {
		Added           []string                     `json:"added"`
		Removed         []string                     `json:"removed"`
		Changed         []string                     `json:"changed"`
		Unchanged       []string                     `json:"unchanged"`
		Sessions        []daemonMcpSessionReloadWire `json:"sessions"`
		SessionsSettled *bool                        `json:"sessions_settled"`
	}
	if err := decodeMcpObject(raw, &wire); err != nil {
		return types.DaemonMcpReloadResult{}, err
	}
	return types.DaemonMcpReloadResult{
		Added:           wire.Added,
		Removed:         wire.Removed,
		Changed:         wire.Changed,
		Unchanged:       wire.Unchanged,
		Sessions:        mapMcpSessionReloads(wire.Sessions),
		SessionsSettled: wire.SessionsSettled,
	}, nil
}

func fromGetServerWire(raw wireObject) (types.DaemonMcpServerDetail, error) {
	var wire struct {
		ServerID string                     `json:"server_id"`
		Server   *daemonMcpServerWire       `json:"server"`
		Info     *types.DaemonMcpServerInfo `json:"info"`
		Tools    []daemonMcpToolWire        `json:"tools"`
	}
	if err := decodeMcpObject(raw, &wire); err != nil {
		return types.DaemonMcpServerDetail{}, err
	}
	result := types.DaemonMcpServerDetail{
		ServerID: wire.ServerID,
		Info:     wire.Info,
		Tools:    make([]types.DaemonMcpTool, len(wire.Tools)),
	}
	if wire.Server != nil {
		server := fromMcpServerWire(*wire.Server)
		result.Server = &server
	}
	for i, tool := range wire.Tools {
		result.Tools[i] = fromMcpToolWire(tool)
	}
	return result, nil
}

func toEditMcpParams(input types.DaemonMcpEditInput) (map[string]any, error) {
	items := make([]wireObject, len(input.Items))
	for i, item := range input.Items {
		wire, err := toEditItemWire(item)
		if err != nil {
			return nil, err
		}
		items[i] = wire
	}
	params := map[string]any{"mode": input.Mode, "items": items}
	if input.ExpectedVersion != nil {
		params["expected_version"] = *input.ExpectedVersion
	}
	if input.ConfirmToken != nil {
		params["confirm_token"] = *input.ConfirmToken
	}
	return params, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-mcp.ts  toEditItemWire
// -------------------------------------------------------------------------
// 公开联合的 MarshalJSON 已定义各分支判别字段，保留每个分支的字段并转换键名。
func toEditItemWire(item types.DaemonMcpEditItem) (wireObject, error) {
	data, err := json.Marshal(item)
	if err != nil {
		return nil, err
	}
	object, err := requireObject(data, "mcp.edit_servers item")
	if err != nil {
		return nil, err
	}
	entry := object.wireObject
	if v := entry["configKey"]; v != nil {
		entry["config_key"] = v
		delete(entry, "configKey")
	}
	if v := entry["serverId"]; v != nil {
		entry["server_id"] = v
		delete(entry, "serverId")
		// TS 的 update 和 delete 在给出 ServerID 时优先使用它。
		delete(entry, "config_key")
	}
	if v := entry["onConflict"]; v != nil {
		entry["on_conflict"] = v
		delete(entry, "onConflict")
	}
	return entry, nil
}

func fromEditResultWire(raw wireObject) (types.DaemonMcpEditResult, error) {
	if raw["valid"] != nil {
		validation, err := fromValidateMcpServersWire(raw)
		if err != nil {
			return nil, err
		}
		return types.DaemonMcpEditValidateResult{Validation: validation}, nil
	}
	var wire struct {
		ConfigVersion string                   `json:"config_version"`
		Sync          types.DaemonMcpWriteSync `json:"sync"`
		Results       []wireObject             `json:"results"`
	}
	if err := decodeMcpObject(raw, &wire); err != nil {
		return nil, err
	}
	sync, err := fromSessionSyncWire(raw)
	if err != nil {
		return nil, err
	}
	result := types.DaemonMcpEditApplyResult{
		DaemonMcpSessionSync: sync,
		ConfigVersion:        wire.ConfigVersion,
		Sync:                 wire.Sync,
		Results:              make([]types.DaemonMcpEditItemResult, len(wire.Results)),
	}
	for i, item := range wire.Results {
		result.Results[i], err = fromEditItemWire(item)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func fromEditItemWire(item wireObject) (types.DaemonMcpEditItemResult, error) {
	switch item.str("op") {
	case "create":
		return types.DaemonMcpEditCreateItemResult{
			ConfigKey: daemonProtocolValueString(item["config_key"]),
			ServerID:  daemonProtocolValueString(item["server_id"]),
			Action:    item.str("action"),
		}, nil
	case "update":
		return types.DaemonMcpEditUpdateItemResult{ServerID: daemonProtocolValueString(item["server_id"])}, nil
	case "delete":
		return types.DaemonMcpEditDeleteItemResult{
			Deleted:            daemonProtocolValueString(item["deleted"]),
			CredentialsDeleted: string(item["credentials_deleted"]) == "true",
		}, nil
	case "set_enabled":
		var server daemonMcpServerWire
		if err := decodeMcpWire(item["server"], &server); err != nil {
			return nil, err
		}
		return types.DaemonMcpEditSetEnabledItemResult{Server: fromMcpServerWire(server)}, nil
	default:
		return nil, daemonProtocolError("daemon.mcp.edit_servers returned an unknown result item")
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-mcp.ts  toMcpAuthParams
// -------------------------------------------------------------------------
// 公开联合已按授权动作限定字段，沿用其判别值并转换线键名。
func toMcpAuthParams(input types.DaemonMcpAuthInput) (map[string]any, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	object, err := requireObject(data, "mcp.auth input")
	if err != nil {
		return nil, err
	}
	params := map[string]any{"action": object.str("action"), "server_id": object.str("serverId")}
	if raw := object.wireObject["redirectUri"]; raw != nil {
		params["redirect_uri"] = raw
	}
	if raw := object.wireObject["callbackUrl"]; raw != nil {
		params["callback_url"] = raw
	}
	return params, nil
}

func fromMcpAuthResultWire(raw wireObject) (types.DaemonMcpAuthResult, error) {
	var wire struct {
		RequiresUserAction *bool                `json:"requires_user_action"`
		AuthURL            *string              `json:"auth_url"`
		ExpiresAt          *int64               `json:"expires_at"`
		Server             *daemonMcpServerWire `json:"server"`
		Cancelled          *bool                `json:"cancelled"`
		Reason             *string              `json:"reason"`
		CredentialsDeleted *bool                `json:"credentials_deleted"`
	}
	if err := decodeMcpObject(raw, &wire); err != nil {
		return types.DaemonMcpAuthResult{}, err
	}
	result := types.DaemonMcpAuthResult{
		RequiresUserAction: wire.RequiresUserAction,
		AuthURL:            wire.AuthURL,
		ExpiresAt:          wire.ExpiresAt,
		Cancelled:          wire.Cancelled,
		Reason:             wire.Reason,
		CredentialsDeleted: wire.CredentialsDeleted,
	}
	if wire.Server != nil {
		server := fromMcpServerWire(*wire.Server)
		result.Server = &server
	}
	return result, nil
}

func fromSessionSyncWire(raw wireObject) (types.DaemonMcpSessionSync, error) {
	if raw["sessions_settled"] == nil {
		return types.DaemonMcpSessionSync{}, nil
	}
	var wire struct {
		Sessions        []daemonMcpSessionReloadWire `json:"sessions"`
		SessionsSettled *bool                        `json:"sessions_settled"`
	}
	if err := decodeMcpObject(raw, &wire); err != nil {
		return types.DaemonMcpSessionSync{}, err
	}
	sessions := mapMcpSessionReloads(wire.Sessions)
	return types.DaemonMcpSessionSync{Sessions: &sessions, SessionsSettled: wire.SessionsSettled}, nil
}

func fromMcpSessionReloadWire(wire daemonMcpSessionReloadWire) types.DaemonMcpSessionReload {
	if !wire.OK {
		message := "unknown error"
		if wire.Error != nil {
			message = *wire.Error
		}
		return types.DaemonMcpSessionReloadFailure{SessionID: wire.SessionID, Error: message}
	}
	return types.DaemonMcpSessionReloadSuccess{
		SessionID: wire.SessionID,
		Added:     wire.Added,
		Removed:   wire.Removed,
		Changed:   wire.Changed,
		Pending:   wire.Pending,
		Skipped:   wire.Skipped,
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-mcp.ts  fromReloadMcpServersWire, fromSessionSyncWire
// -------------------------------------------------------------------------
// 两个数组映射共用同一实现，固定保持线载荷次序。
func mapMcpSessionReloads(wire []daemonMcpSessionReloadWire) []types.DaemonMcpSessionReload {
	result := make([]types.DaemonMcpSessionReload, len(wire))
	for i, session := range wire {
		result[i] = fromMcpSessionReloadWire(session)
	}
	return result
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-mcp.ts  fromMcpServerWire, fromGetServerWire
// -------------------------------------------------------------------------
// 将校验后的开放 JSON 转换到具名线结果，UseNumber 保留扩展字段中的数值精度。
func decodeMcpObject(raw wireObject, target any) error {
	data, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return decodeMcpWire(data, target)
}

func decodeMcpWire(data json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return daemonProtocolError(err.Error())
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.mcp.callTool, listResources, readResource
// -------------------------------------------------------------------------
// TS 将已校验的 result 对象断言为 SDK 类型。Go 用 SDK 类型的 JSON 解码还原内容联合及资源字段。
func decodeMcpResult[T any](data json.RawMessage, method string) (*T, error) {
	var result T
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, daemonProtocolError(method + " result: " + err.Error())
	}
	return &result, nil
}
