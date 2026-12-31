package utils

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
)

// -------------------------------------------------------------------------
// TS 适配层: src/global/plugins.ts  validatePlugin, throwPluginError
// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  submitFeedback
// -------------------------------------------------------------------------
// JSONTruthy 保留 JSON.parse 后在 TS 中读取字段的真值规则。
func JSONTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case float64:
		return value != 0
	default:
		return true
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  SessionStoreEntry
// -------------------------------------------------------------------------
// TS 适配层: @modelcontextprotocol/sdk/src/types.ts  ResultSchema
// -------------------------------------------------------------------------
// 将带索引签名的附加字段保留在 JSON 对象的同一层。具名字段优先。
func MarshalJSONObjectWithExtra(fields any, extra map[string]json.RawMessage, knownKeys ...string) ([]byte, error) {
	data, err := json.Marshal(fields)
	if err != nil || len(extra) == 0 {
		return data, err
	}
	var known map[string]json.RawMessage
	if err := json.Unmarshal(data, &known); err != nil {
		return nil, err
	}
	object := maps.Clone(extra)
	for _, key := range knownKeys {
		delete(object, key)
	}
	maps.Copy(object, known)
	return json.Marshal(object)
}

func UnmarshalJSONObjectWithExtra(data []byte, fields any, knownKeys ...string) (map[string]json.RawMessage, error) {
	var extra map[string]json.RawMessage
	if err := json.Unmarshal(data, &extra); err != nil {
		return nil, err
	}
	if extra == nil {
		return nil, fmt.Errorf("expected a JSON object")
	}
	known := make(map[string]json.RawMessage, min(len(extra), len(knownKeys)))
	for _, key := range knownKeys {
		if value, ok := extra[key]; ok {
			known[key] = value
			delete(extra, key)
		}
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/types/settings.ts  Settings
	// -------------------------------------------------------------------------
	// JS 对象按精确键名读取字段，重复键使用最后一个值。只把已声明的键
	// 交给具名结构，避免 Go 匹配大小写不同的键或合并重复字段。
	knownJSON, err := json.Marshal(known)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(knownJSON, fields); err != nil {
		return nil, err
	}
	if len(extra) == 0 {
		return nil, nil
	}
	return extra, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlSetProxyRequest, SDKControlSetGoalMaxTurnsRequest
// -------------------------------------------------------------------------
// UnmarshalJSONObjectWithRequiredFields 区分缺失的字段和显式 null。
func UnmarshalJSONObjectWithRequiredFields(data []byte, fields any, required ...string) error {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	if object == nil {
		return fmt.Errorf("expected a JSON object")
	}
	for _, key := range required {
		if _, ok := object[key]; !ok {
			return fmt.Errorf("missing required field %q", key)
		}
	}
	return json.Unmarshal(data, fields)
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlSetGoalRequest.credits_budget, SetModelPreferencesInput.preferences.maxTokens
// -------------------------------------------------------------------------
// ValidateOptionalJSONNumber 检查 number | null，保留 RawMessage 的缺省状态和数值精度。
func ValidateOptionalJSONNumber(data json.RawMessage) error {
	if len(data) == 0 {
		return nil
	}
	data = bytes.TrimSpace(data)
	if json.Valid(data) && (bytes.Equal(data, []byte("null")) || data[0] == '-' || data[0] >= '0' && data[0] <= '9') {
		return nil
	}
	return fmt.Errorf("expected a JSON number or null, got %q", data)
}
