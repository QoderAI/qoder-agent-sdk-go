package query

import (
	"errors"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
)

// -------------------------------------------------------------------------
// TS 适配层: src/query/daemon-permission-mode.ts  normalizeDaemonPermissionMode
// -------------------------------------------------------------------------
// 用指针保留缺省值。Go 的 SDK PermissionMode 已限制输入为字符串域。
func normalizeDaemonPermissionMode(mode *types.PermissionMode) (*types.PermissionMode, error) {
	if mode == nil {
		return nil, nil
	}
	switch *mode {
	case types.PermissionModeYolo:
		normalized := types.PermissionModeBypassPermissions
		return &normalized, nil
	case types.PermissionModeDefault, types.PermissionModeAcceptEdits, types.PermissionModeAuto, types.PermissionModeBypassPermissions:
		return mode, nil
	case types.PermissionModePlan:
		return nil, errors.New(`permissionMode="plan" is not supported for daemon Queries; use planMode or setPlanMode() instead.`)
	default:
		return nil, fmt.Errorf("permissionMode=%q is not supported for daemon Queries; use default, acceptEdits, auto, or bypassPermissions.", *mode)
	}
}
