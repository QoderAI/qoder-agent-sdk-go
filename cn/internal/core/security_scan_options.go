package core

import (
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/core/security-scan-options.ts  normalizeSecurityScanOptions
// -------------------------------------------------------------------------
// Go 的具名输入替代 TS 对动态对象的运行时检查。调用方处理整个选项的缺省，
// 此处将各缺省开关补为 false，并用协议类型交付完整的三个开关。
func normalizeSecurityScanOptions(value types.SecurityScanOptions) protocol.SecurityScanFlagSettings {
	return protocol.SecurityScanFlagSettings{
		L1StaticCheck:     value.L1StaticCheck != nil && *value.L1StaticCheck,
		L2LightweightScan: value.L2LightweightScan != nil && *value.L2LightweightScan,
		L3DeepScan:        value.L3DeepScan != nil && *value.L3DeepScan,
	}
}
