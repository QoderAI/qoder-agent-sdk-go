package artifacts

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
)

// -------------------------------------------------------------------------
// TS 适配层: src/artifacts/session-artifacts.ts  isRecord, readRequiredString
// -------------------------------------------------------------------------
// Go 由具名联合限定对象形状，传入已解码字段，必填字符串仍需验证非空。
func readRequiredString(value, key string) error {
	if value == "" {
		return fmt.Errorf("resolveSessionArtifacts result field %q must be a non-empty string", key)
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/artifacts/session-artifacts.ts  readOptionalString, readOptionalFiniteNumber, readChangedCount
// -------------------------------------------------------------------------
// Go 的可选字符串与布尔值已由字段类型限定。数值仍需验证范围和有限性。
func readOptionalFiniteNumber(value *float64, key string) error {
	if value != nil && (*value < 0 || math.IsInf(*value, 0) || math.IsNaN(*value)) {
		return fmt.Errorf("resolveSessionArtifacts result field %q must be a non-negative finite number", key)
	}
	return nil
}

func readChangedCount(value int, key string) error {
	if value < 0 || int64(value) > 9_007_199_254_740_991 {
		return fmt.Errorf("resolveSessionArtifacts result field %q must be a non-negative safe integer", key)
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/artifacts/session-artifacts.ts  normalizeSessionArtifact
// -------------------------------------------------------------------------
// SDK 的具名联合限定分支。值和指针均可实现该联合，回传前取值并复制可选字段。
func normalizeSessionArtifact(artifact types.SessionArtifact) (types.SessionArtifact, error) {
	var base types.SessionArtifactBase
	var changed *types.ChangedSessionArtifact
	switch value := artifact.(type) {
	case types.PresentedSessionArtifact:
		base = value.SessionArtifactBase
	case *types.PresentedSessionArtifact:
		if value == nil {
			return nil, errors.New("resolveSessionArtifacts result artifacts must contain objects")
		}
		base = value.SessionArtifactBase
	case types.ChangedSessionArtifact:
		changed, base = &value, value.SessionArtifactBase
	case *types.ChangedSessionArtifact:
		if value == nil {
			return nil, errors.New("resolveSessionArtifacts result artifacts must contain objects")
		}
		copy := *value
		changed, base = &copy, copy.SessionArtifactBase
	default:
		return nil, errors.New("resolveSessionArtifacts result artifacts must contain objects")
	}
	if err := readRequiredString(base.Path, "path"); err != nil {
		return nil, err
	}
	// Node 的 win32.isAbsolute 接受当前盘根目录开头的路径。
	if !filepath.IsAbs(base.Path) && !(runtime.GOOS == "windows" && os.IsPathSeparator(base.Path[0])) {
		return nil, errors.New("resolveSessionArtifacts result field \"path\" must be absolute")
	}
	if err := readRequiredString(base.DisplayPath, "displayPath"); err != nil {
		return nil, err
	}
	if err := readRequiredString(base.Name, "name"); err != nil {
		return nil, err
	}
	if err := readOptionalFiniteNumber(base.Size, "size"); err != nil {
		return nil, err
	}
	if err := readOptionalFiniteNumber(base.Mtime, "mtime"); err != nil {
		return nil, err
	}
	if base.Group != nil {
		group := *base.Group
		if err := readRequiredString(group.Key, "key"); err != nil {
			return nil, err
		}
		if err := readRequiredString(group.Name, "name"); err != nil {
			return nil, err
		}
		base.Group = &group
	}
	base.RelativePath = copyOptional(base.RelativePath)
	base.MIME = copyOptional(base.MIME)
	base.Size = copyOptional(base.Size)
	base.Mtime = copyOptional(base.Mtime)
	if changed == nil {
		return types.PresentedSessionArtifact{SessionArtifactBase: base}, nil
	}
	if err := readChangedCount(changed.Additions, "additions"); err != nil {
		return nil, err
	}
	if err := readChangedCount(changed.Deletions, "deletions"); err != nil {
		return nil, err
	}
	changed.SessionArtifactBase = base
	return *changed, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/artifacts/session-artifacts.ts  normalizeResolveSessionArtifactsResult
// -------------------------------------------------------------------------
// TS 用 unknown 接收回调结果并检查对象和数组形状。Go 回调直接返回具名结构，
// 由字段类型约束对象及元素形状；此处拒绝 nil 切片，接受非 nil 空切片来清空快照，
// 并逐项校验和归一化产物。
func NormalizeResolveSessionArtifactsResult(value types.ResolveSessionArtifactsResult) (types.ResolveSessionArtifactsResult, error) {
	if value.Artifacts == nil {
		return types.ResolveSessionArtifactsResult{}, errors.New("resolveSessionArtifacts must return an object with an artifacts array")
	}
	artifacts := make([]types.SessionArtifact, len(value.Artifacts))
	for i, artifact := range value.Artifacts {
		normalized, err := normalizeSessionArtifact(artifact)
		if err != nil {
			return types.ResolveSessionArtifactsResult{}, err
		}
		artifacts[i] = normalized
	}
	return types.ResolveSessionArtifactsResult{Artifacts: artifacts}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/artifacts/session-artifacts.ts  readOptionalString, normalizeSessionArtifact
// -------------------------------------------------------------------------
// Go 的可选字段是指针。复制已有值以隔离宿主回调和返回结果的后续修改。
func copyOptional[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
