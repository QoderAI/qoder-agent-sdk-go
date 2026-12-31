package core

import (
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/core/constants.ts  HOOK_EVENTS, EXIT_REASONS
// -------------------------------------------------------------------------
// Go 数组保留 TS 只读元组的长度、声明顺序和元素类型，赋值时按值复制。
var HOOK_EVENTS = [...]types.HookEvent{
	"PreToolUse", "PostToolUse", "PostToolUseFailure", "UserPromptSubmit",
	"SessionStart", "SessionEnd", "Stop", "SubagentStart", "SubagentStop",
	"PreCompact", "PostCompact", "CwdChanged", "InstructionsLoaded", "FileChanged",
	"PermissionRequest", "PermissionDenied", "WorktreeCreate", "WorktreeRemove",
}

var EXIT_REASONS = [...]protocol.ExitReason{
	"clear", "resume", "logout", "prompt_input_exit", "other", "bypass_permissions_disabled",
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/constants.ts  SDK_VERSION, resolveSdkDefaultTools
// -------------------------------------------------------------------------
// 普通源码构建使用固定提交 package.json 中的版本。进程环境与 daemon 的
// initialize 共用该值。默认工具列表随 QODER_FEATURE_TASKS 选择任务工具。
const SDK_VERSION = "0.0.0-development"

// -------------------------------------------------------------------------
// TS 适配层: src/core/constants.ts  resolveSdkDefaultTools
// -------------------------------------------------------------------------
// 首参为会话运行环境，asyncUserInteraction 显式传入 TS 的可选布尔值。
func resolveSdkDefaultTools(env map[string]*string, asyncUserInteraction bool) []string {
	tools := []string{"Agent", "AskUserQuestion", "Bash", "Edit", "Glob", "Grep", "ImageGen", "ImageSearch", "NotebookEdit", "Read", "Skill"}
	if taskFlag := env["QODER_FEATURE_TASKS"]; taskFlag != nil && (*taskFlag == "0" || *taskFlag == "false") {
		tools = append(tools, "TodoWrite")
	} else {
		tools = append(tools, "TaskCreate", "TaskGet", "TaskUpdate", "TaskList")
	}
	tools = append(tools, "UpdateGoal", "WebFetch", "WebSearch", "Write")
	if asyncUserInteraction {
		tools = append(tools, "AskUserQuestionAsync", "Sleep")
	}
	return tools
}
