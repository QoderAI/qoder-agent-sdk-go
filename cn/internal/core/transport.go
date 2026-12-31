package core

import (
	"context"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// Transport 抽象 SDK 和 qodercli 之间的双向通信通道。
//
// Write 在消息非法或传输不可写时返回错误。
type Transport interface {
	Initialize(context.Context) error // Initialize 启动底层运行时并等待传输就绪。ctx 用于取消打开会话或等待初始化。
	Write(string) error               // Write 提交一条序列化 JSON 消息，传输层负责追加换行符。
	Close() error                     // Close 等待传输关闭和资源释放，此后不再读写。
	IsReady() bool                    // IsReady 报告通道是否已初始化且仍可读写。
	ReadMessages() StdoutMessages     // ReadMessages 逐条交付从 stdout 解析的消息，进程退出或通道关闭时结束。
	EndInput()                        // EndInput 结束 stdin 的写入。通道仍可继续交付 CLI 输出。
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/transport.ts  Transport.readMessages
// -------------------------------------------------------------------------
// 用拉取式迭代器表示 AsyncGenerator，自然结束时返回 io.EOF。
// 根包导出相同的具名接口，以便自定义传输实现 ReadMessages。
type StdoutMessages interface {
	Next(context.Context) (protocol.StdoutMessage, error)
}

// QueryTransportProvider 为每个查询创建独立传输实例。
// 传输实例负责管理自己的读写、认证清理和运行时生命周期。
type QueryTransportProvider[TOptions any] interface {
	Create(options TOptions) (Transport, error)
}

var (
	_ QueryTransportProvider[ProcessTransportOptions] = (*ProcessTransport)(nil)
	_ QueryTransportProvider[ProcessTransportOptions] = (*WorkerTransport)(nil)
)
