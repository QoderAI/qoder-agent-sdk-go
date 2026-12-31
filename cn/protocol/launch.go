// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// AICodeTrackingLaunchOptions 配置 qodercli 启动时的 AI 代码统计。
// Git 钩子在 CLI 启动时安装，因此通过 --settings 随子进程启动传入。
type AICodeTrackingLaunchOptions struct {
	InstallGitCommitHook *bool `json:"installGitCommitHook,omitempty"` // InstallGitCommitHook 默认关闭，显式开启时在目标仓库安装用于统计的 post-commit 钩子。
}

// QoderCliFlagSettings 是传给 qodercli --settings 的配置对象。
type QoderCliFlagSettings struct {
	AICodeTracking *AICodeTrackingFlagSettings `json:"aiCodeTracking,omitempty"`
	SecurityScan   *SecurityScanFlagSettings   `json:"securityScan,omitempty"`
	Extra          map[string]json.RawMessage  `json:"-"` // Extra 保留同层的其他 CLI 设置，包括无法用具名字段无损表示的值。
}

// QoderAgentLaunchOptions 配置 qodercli 子进程的启动设置。
type QoderAgentLaunchOptions struct {
	Settings       map[string]json.RawMessage   `json:"settings,omitempty"`       // Settings 是通过 --settings 注入的通用 qodercli 设置。
	AICodeTracking *AICodeTrackingLaunchOptions `json:"aiCodeTracking,omitempty"` // AICodeTracking 配置 AI 代码统计。
	SecurityScan   *SecurityScanLaunchOptions   `json:"securityScan,omitempty"`   // SecurityScan 中未指定的开关默认为关闭。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/launch.ts  buildQoderCliFlagSettings, buildQoderCliFlagSettingsArgs
// -------------------------------------------------------------------------
// nil 对应 TS 的默认参数。TS 的配置校验和 JSON 序列化错误通过 error 返回。
// 显式 securityScan 整组替换旧值，复制和校验原始配置时直接跳过该键。
//
// BuildQoderCliFlagSettings 将启动选项合并为一个 --settings 配置对象。
// 显式的 SDK 选项优先于 Settings 中的同名键。
func BuildQoderCliFlagSettings(options *QoderAgentLaunchOptions) (QoderCliFlagSettings, error) {
	var settings QoderCliFlagSettings
	if options == nil {
		return settings, nil
	}
	if len(options.Settings) != 0 {
		settings.Extra = make(map[string]json.RawMessage, len(options.Settings))
		for key, value := range options.Settings {
			if key == "securityScan" && options.SecurityScan != nil {
				continue
			}
			if value != nil && !json.Valid(value) {
				return QoderCliFlagSettings{}, fmt.Errorf("invalid JSON for CLI setting %q", key)
			}
			settings.Extra[key] = slices.Clone(value)
		}
	}

	var tracking AICodeTrackingFlagSettings
	var trackingFields map[string]json.RawMessage
	if raw := settings.Extra["aiCodeTracking"]; raw != nil {
		// -------------------------------------------------------------------------
		// TS 适配层: src/protocol/launch.ts  isRecord
		// -------------------------------------------------------------------------
		// 解码到 map 同时判定对象并提取字段，null 和非对象在有显式覆盖时会替换。
		_ = json.Unmarshal(raw, &trackingFields)
	}
	if trackingOptions := options.AICodeTracking; trackingOptions != nil && trackingOptions.InstallGitCommitHook != nil {
		install := *trackingOptions.InstallGitCommitHook
		tracking.InstallGitCommitHook = &install
		delete(trackingFields, "installGitCommitHook")
		tracking.Extra = trackingFields
		settings.AICodeTracking = &tracking
	} else if trackingFields != nil {
		value, exists := trackingFields["installGitCommitHook"]
		if !exists || isExplicitBool(value) {
			if exists {
				install := bytes.Equal(value, []byte("true"))
				tracking.InstallGitCommitHook = &install
			}
			delete(trackingFields, "installGitCommitHook")
			tracking.Extra = trackingFields
			settings.AICodeTracking = &tracking
		}
	}
	if settings.AICodeTracking != nil {
		delete(settings.Extra, "aiCodeTracking")
	}

	if scan := options.SecurityScan; scan != nil {
		settings.SecurityScan = &SecurityScanFlagSettings{
			L1StaticCheck:     scan.L1StaticCheck != nil && *scan.L1StaticCheck,
			L2LightweightScan: scan.L2LightweightScan != nil && *scan.L2LightweightScan,
			L3DeepScan:        scan.L3DeepScan != nil && *scan.L3DeepScan,
		}
	} else if raw := settings.Extra["securityScan"]; raw != nil {
		var flags map[string]json.RawMessage
		if json.Unmarshal(raw, &flags) == nil && len(flags) == 3 {
			var scan SecurityScanFlagSettings
			if isExplicitBool(flags["l1StaticCheck"]) && isExplicitBool(flags["l2LightweightScan"]) &&
				isExplicitBool(flags["l3DeepScan"]) && json.Unmarshal(raw, &scan) == nil {
				settings.SecurityScan = &scan
				delete(settings.Extra, "securityScan")
			}
		}
	}
	if len(settings.Extra) == 0 {
		settings.Extra = nil
	}
	return settings, nil
}

func isExplicitBool(raw json.RawMessage) bool {
	return bytes.Equal(raw, []byte("true")) || bytes.Equal(raw, []byte("false"))
}

// BuildQoderCliFlagSettingsArgs 构造注入启动设置的 qodercli 参数片段。
// nil 表示使用缺省选项，设置为空时返回空参数列表。
func BuildQoderCliFlagSettingsArgs(options *QoderAgentLaunchOptions) ([]string, error) {
	settings, err := BuildQoderCliFlagSettings(options)
	if err != nil {
		return nil, err
	}
	if settings.AICodeTracking == nil && settings.SecurityScan == nil && len(settings.Extra) == 0 {
		return []string{}, nil
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	return []string{"--settings", string(data)}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/launch.ts  QoderCliFlagSettings.aiCodeTracking
// -------------------------------------------------------------------------
// AICodeTrackingFlagSettings 复用启动选项并用原始 JSON 保存同层的扩展字段。
type AICodeTrackingFlagSettings struct {
	AICodeTrackingLaunchOptions
	Extra map[string]json.RawMessage `json:"-"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/launch.ts  QoderAgentLaunchOptions.securityScan, QoderCliFlagSettings.securityScan
// -------------------------------------------------------------------------
// 引用 SDK 的 SecurityScanOptions 会形成 protocol → internal/types → protocol。
// SecurityScanLaunchOptions 用相同字段表示协议侧的启动输入，可从 *qoder.SecurityScanOptions 显式转换。
type SecurityScanLaunchOptions struct {
	L1StaticCheck     *bool `json:"l1StaticCheck,omitempty"`     // L1StaticCheck 在受支持的文件编辑后运行静态检查。
	L2LightweightScan *bool `json:"l2LightweightScan,omitempty"` // L2LightweightScan 允许轻量仓库扫描。
	L3DeepScan        *bool `json:"l3DeepScan,omitempty"`        // L3DeepScan 允许深度仓库扫描。
}

// SecurityScanFlagSettings 对应 Required<SecurityScanOptions>，选中整组配置时写出所有开关。
type SecurityScanFlagSettings struct {
	L1StaticCheck     bool `json:"l1StaticCheck"`
	L2LightweightScan bool `json:"l2LightweightScan"`
	L3DeepScan        bool `json:"l3DeepScan"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/launch.ts  QoderCliFlagSettings
// -------------------------------------------------------------------------
// 两层 Record 的扩展键均与同层的具名字段一同序列化。
var aiCodeTrackingFlagSettingsKeys = [...]string{"installGitCommitHook"}

func (settings QoderCliFlagSettings) MarshalJSON() ([]byte, error) {
	type fields QoderCliFlagSettings
	return utils.MarshalJSONObjectWithExtra(fields(settings), settings.Extra)
}

func (settings *QoderCliFlagSettings) UnmarshalJSON(data []byte) error {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	if object == nil {
		return fmt.Errorf("expected a JSON object")
	}
	decoded, err := BuildQoderCliFlagSettings(&QoderAgentLaunchOptions{Settings: object})
	if err == nil {
		*settings = decoded
	}
	return err
}

func (settings AICodeTrackingFlagSettings) MarshalJSON() ([]byte, error) {
	type fields AICodeTrackingFlagSettings
	return utils.MarshalJSONObjectWithExtra(fields(settings), settings.Extra, aiCodeTrackingFlagSettingsKeys[:]...)
}

func (settings *AICodeTrackingFlagSettings) UnmarshalJSON(data []byte) error {
	type fields AICodeTrackingFlagSettings
	var decoded fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &decoded, aiCodeTrackingFlagSettingsKeys[:]...)
	if err != nil {
		return err
	}
	decoded.Extra = extra
	*settings = AICodeTrackingFlagSettings(decoded)
	return nil
}
