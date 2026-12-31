// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/agents.ts  AgentMcpServerSpec
// -------------------------------------------------------------------------
// 字符串引用已配置的服务器，对象为按名称索引的进程传输配置。
type AgentMcpServerSpec interface{ isAgentMcpServerSpec() }
type AgentMcpServerName string
type AgentMcpServerConfigs map[string]McpServerConfigForProcessTransport

func (AgentMcpServerName) isAgentMcpServerSpec()    {}
func (AgentMcpServerConfigs) isAgentMcpServerSpec() {}

type AgentMemoryScope string

const (
	AgentMemoryScopeUser    AgentMemoryScope = "user"
	AgentMemoryScopeProject AgentMemoryScope = "project"
	AgentMemoryScopeLocal   AgentMemoryScope = "local"
)

type worktreeIsolation struct{}

func (worktreeIsolation) JSONLiteral() string { return `"worktree"` }

type AgentWorktreeIsolation = utils.Literal[worktreeIsolation]

type AgentDefinition struct {
	Description     string                  `json:"description"`
	Tools           *[]string               `json:"tools,omitempty"`
	DisallowedTools *[]string               `json:"disallowedTools,omitempty"`
	Prompt          string                  `json:"prompt"`
	Model           *string                 `json:"model,omitempty"`
	McpServers      *[]AgentMcpServerSpec   `json:"mcpServers,omitempty"`
	Skills          *[]string               `json:"skills,omitempty"`
	InitialPrompt   *string                 `json:"initialPrompt,omitempty"`
	MaxTurns        *int                    `json:"maxTurns,omitempty"`
	Effort          *EffortLevel            `json:"effort,omitempty"`
	PermissionMode  *PermissionMode         `json:"permissionMode,omitempty"`
	Background      *bool                   `json:"background,omitempty"` // 每次调用时异步运行此代理。
	Memory          *AgentMemoryScope       `json:"memory,omitempty"`     // 此代理加载的持久记忆作用域。
	Isolation       *AgentWorktreeIsolation `json:"isolation,omitempty"`  // 让代理在临时 Git worktree 中运行。
}

func (a *AgentDefinition) UnmarshalJSON(data []byte) error {
	type fields AgentDefinition
	var wire struct {
		fields
		Servers *[]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Servers != nil {
		servers := make([]AgentMcpServerSpec, 0, len(*wire.Servers))
		for _, raw := range *wire.Servers {
			switch raw[0] {
			case '"':
				var name AgentMcpServerName
				if err := json.Unmarshal(raw, &name); err != nil {
					return err
				}
				servers = append(servers, name)
			case '{':
				var configs map[string]json.RawMessage
				if err := json.Unmarshal(raw, &configs); err != nil {
					return err
				}
				result := make(AgentMcpServerConfigs, len(configs))
				for name, value := range configs {
					c, err := decodeMcpProcessConfig(value)
					if err != nil {
						return fmt.Errorf("MCP server %s: %w", name, err)
					}
					result[name] = c
				}
				servers = append(servers, result)
			default:
				return fmt.Errorf("agent MCP server must be a name or an object")
			}
		}
		wire.fields.McpServers = &servers
	}
	*a = AgentDefinition(wire.fields)
	return nil
}

type AgentInfo struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Model       *string `json:"model,omitempty"`
}

// AgentRegistrationFailure 是声明后未生效的代理。
type AgentRegistrationFailure struct {
	Name  *string `json:"name,omitempty"` // 无法将失败归属到某个名称时省略。
	Error string  `json:"error"`
}
