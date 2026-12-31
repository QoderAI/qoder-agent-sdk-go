package utils

// -------------------------------------------------------------------------
// TS 适配层: src/index.ts  Core API, MCP, Session Management, Plugin Management, Feedback, Types
// -------------------------------------------------------------------------
// 暂用同一种 Go 错误标记尚未实现的入口。
type NotImplementedError struct{}

func (*NotImplementedError) Error() string { return "NotImplementedError" }
