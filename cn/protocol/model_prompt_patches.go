// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import "github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"

// ModelPromptPatch 由服务端在模型路由后应用到系统提示词。
type ModelPromptPatch struct {
	Action  utils.Literal[ModelPromptPatch] `json:"action"`
	Content string                          `json:"content"`
}

func (ModelPromptPatch) JSONLiteral() string { return `"edit_system_prompt"` }

// ModelPromptPatches 按路由键保存有序补丁。SDK 原样传递路由键。
type ModelPromptPatches map[string][]ModelPromptPatch
