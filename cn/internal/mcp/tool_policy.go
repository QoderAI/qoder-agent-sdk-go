package mcp

import (
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

var exposedToolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var reservedToolNames = map[string]struct{}{
	"mcp_list": {},
	"mcp_get":  {},
	"mcp_call": {},
}

func ValidateMcpToolExtension(serverName string, policy types.McpServerToolPolicy) error {
	if policy.ExposedName == nil {
		return nil
	}
	if policy.AlwaysLoad == nil || !*policy.AlwaysLoad {
		return fmt.Errorf("MCP tool %q requires alwaysLoad: true when exposedName is set", serverName+"/"+policy.Name)
	}
	if !exposedToolNamePattern.MatchString(*policy.ExposedName) {
		return fmt.Errorf("MCP tool %q has invalid exposedName %q", serverName+"/"+policy.Name, *policy.ExposedName)
	}
	if _, reserved := reservedToolNames[*policy.ExposedName]; reserved {
		return fmt.Errorf("MCP tool %q cannot use reserved exposedName %q", serverName+"/"+policy.Name, *policy.ExposedName)
	}
	return nil
}

func CollectMcpToolOverrides(serverName string, policies []types.McpServerToolPolicy) (map[string]protocol.McpToolRuntimeOverride, error) {
	var overrides map[string]protocol.McpToolRuntimeOverride
	for _, policy := range policies {
		if err := ValidateMcpToolExtension(serverName, policy); err != nil {
			return nil, err
		}
		if policy.AlwaysLoad != nil && *policy.AlwaysLoad {
			if overrides == nil {
				overrides = make(map[string]protocol.McpToolRuntimeOverride)
			}
			overrides[policy.Name] = protocol.McpToolRuntimeOverride{
				ExposedName: policy.ExposedName,
				AlwaysLoad:  policy.AlwaysLoad,
			}
		}
	}
	return overrides, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/tool-policy.ts  normalizeMcpServerForCli
// -------------------------------------------------------------------------
// Go 使用 JSON 对象展开各配置分支，移除宿主工具策略并保存其余字段。
func NormalizeMcpServerForCLI(serverName string, config types.McpServerConfigForProcessTransport, policies []types.McpServerToolPolicy) (json.RawMessage, error) {
	transportConfig, defaultPolicies := mcpProcessConfig(config)
	if transportConfig == nil {
		return nil, fmt.Errorf("MCP server %q requires a transport configuration", serverName)
	}
	if policies == nil && defaultPolicies != nil {
		policies = *defaultPolicies
	}
	overrides, err := CollectMcpToolOverrides(serverName, policies)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	var normalized map[string]json.RawMessage
	if err := json.Unmarshal(data, &normalized); err != nil {
		return nil, err
	}
	delete(normalized, "tools")
	if overrides != nil {
		data, err := json.Marshal(overrides)
		if err != nil {
			return nil, err
		}
		normalized["toolOverrides"] = data
	}
	return json.Marshal(normalized)
}

func NormalizeRuntimeMcpServersForCLI(servers map[string]types.McpServerConfig) (map[string]json.RawMessage, error) {
	normalized := make(map[string]json.RawMessage, len(servers))
	for serverName, config := range servers {
		// -------------------------------------------------------------------------
		// TS 适配层: src/mcp/tool-policy.ts  normalizeRuntimeMcpServersForCli
		// -------------------------------------------------------------------------
		// 带实例配置嵌入了进程配置的判断方法，需先识别 SDK 实例分支。
		switch config.(type) {
		case types.McpSdkServerConfigWithInstance[*mcp.Server], *types.McpSdkServerConfigWithInstance[*mcp.Server]:
			return nil, fmt.Errorf("MCP server %q uses an in-process SDK transport and cannot be changed with setMcpServers()", serverName)
		}
		process, ok := config.(types.McpServerConfigForProcessTransport)
		if !ok {
			return nil, fmt.Errorf("MCP server %q requires a transport configuration", serverName)
		}
		_, policies := mcpProcessConfig(process)
		if policies != nil {
			for _, policy := range *policies {
				if policy.PermissionPolicy != nil {
					return nil, fmt.Errorf("MCP tool %q cannot set permission_policy through setMcpServers(); configure it when creating the query", serverName+"/"+policy.Name)
				}
			}
		}
		value, err := NormalizeMcpServerForCLI(serverName, process, nil)
		if err != nil {
			return nil, err
		}
		normalized[serverName] = value
	}
	return normalized, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/tool-policy.ts  normalizeMcpServerForCli
// -------------------------------------------------------------------------
// McpProcessToolPolicies 从 Go 的具名传输联合分支读取 TS 的 config.tools，供 query 构建初始化策略。
func McpProcessToolPolicies(config types.McpServerConfigForProcessTransport) *[]types.McpServerToolPolicy {
	_, policies := mcpProcessConfig(config)
	return policies
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/tool-policy.ts  normalizeMcpServerForCli
// -------------------------------------------------------------------------
// Go 的各传输分支嵌入 CLI 配置和 SDK 字段，取出嵌入配置以避免发送宿主策略。
func mcpProcessConfig(config types.McpServerConfigForProcessTransport) (protocol.McpServerConfigForProcessTransport, *[]types.McpServerToolPolicy) {
	switch config := config.(type) {
	case types.McpStdioServerConfig:
		return config.McpStdioServerConfig, config.Tools
	case *types.McpStdioServerConfig:
		if config != nil {
			return config.McpStdioServerConfig, config.Tools
		}
	case types.McpSSEServerConfig:
		return config.McpSSEServerConfig, config.Tools
	case *types.McpSSEServerConfig:
		if config != nil {
			return config.McpSSEServerConfig, config.Tools
		}
	case types.McpHttpServerConfig:
		return config.McpHttpServerConfig, config.Tools
	case *types.McpHttpServerConfig:
		if config != nil {
			return config.McpHttpServerConfig, config.Tools
		}
	case types.McpSdkServerConfig:
		return config.McpSdkServerConfig, config.Tools
	case *types.McpSdkServerConfig:
		if config != nil {
			return config.McpSdkServerConfig, config.Tools
		}
	}
	return nil, nil
}
