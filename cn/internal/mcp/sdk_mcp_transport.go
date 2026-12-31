package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-transport.ts  SdkMcpTransport
// -------------------------------------------------------------------------
// SdkMcpTransport 通过查询控制通道收发同进程 MCP 服务器的 JSON-RPC 消息。
// Go SDK 主动读取消息，使用 FIFO 衔接 TS 的 onmessage 推送。连接和传输共用
// 一次关闭，队列关闭唤醒读取，读写操作返回错误。Go 的连接状态和在途请求另列一组。
type SdkMcpTransport struct {
	sendMcpMessage func(context.Context, json.RawMessage) error
	isClosed       bool

	mu        sync.Mutex
	connected bool
	messages  *utils.PushQueue[jsonrpc.Message]
	active    map[jsonrpc.ID]struct{} // 已交付给 SDK 且尚未写出响应的请求。
}

func NewSdkMcpTransport(sendMcpMessage func(context.Context, json.RawMessage) error) *SdkMcpTransport {
	return &SdkMcpTransport{sendMcpMessage: sendMcpMessage, messages: new(utils.PushQueue[jsonrpc.Message])}
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-transport.ts  SdkMcpTransport.start
// -------------------------------------------------------------------------
// Connect 将预先接好的控制通道交给官方 SDK。ctx 控制连接的建立。
func (t *SdkMcpTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.isClosed {
		return nil, mcp.ErrConnectionClosed
	}
	if t.connected {
		return nil, errors.New("MCP transport is already connected")
	}
	t.connected = true
	return t, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-transport.ts  SdkMcpTransport.send
// -------------------------------------------------------------------------
// Write 将 SDK 消息交给查询控制通道。ctx 控制本次发送。
func (t *SdkMcpTransport) Write(ctx context.Context, message jsonrpc.Message) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	t.mu.Lock()
	if t.isClosed {
		t.mu.Unlock()
		return mcp.ErrConnectionClosed
	}
	if response, ok := message.(*jsonrpc.Response); ok {
		delete(t.active, response.ID)
	}
	if request, ok := message.(*jsonrpc.Request); ok && request.IsCall() {
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/query-runner.ts  QueryRunner.forwardSdkMcpOutboundMessage
		// -------------------------------------------------------------------------
		// CLI 通道只转发服务端主动通知。向官方 SDK 交付本地错误应答，
		// 使通过 ServerSession 发出的主动请求立即结算。
		t.messages.Push(&jsonrpc.Response{
			ID:    request.ID,
			Error: &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "Qoder CLI bridge does not support server-initiated MCP requests"},
		})
		t.mu.Unlock()
		return nil
	}
	t.mu.Unlock()
	wire, err := jsonrpc.EncodeMessage(message)
	if err != nil {
		return err
	}
	return t.sendMcpMessage(ctx, wire)
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-transport.ts  SdkMcpTransport.close
// -------------------------------------------------------------------------
// Close 停止接收新消息并唤醒读取。重复关闭是安全的。
func (t *SdkMcpTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.isClosed {
		t.isClosed = true
		t.messages.End()
		t.messages = nil
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-transport.ts  SdkMcpTransport.onmessage
// -------------------------------------------------------------------------
// Receive 按到达顺序投递 CLI 消息，以队列供官方 Go SDK 读取。ctx 控制本次投递。
func (t *SdkMcpTransport) Receive(ctx context.Context, message json.RawMessage) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	decoded, err := jsonrpc.DecodeMessage(message)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.isClosed {
		return mcp.ErrConnectionClosed
	}
	t.messages.Push(decoded)
	return nil
}

// Read 读取下一条交给 SDK 的消息。ctx 控制本次等待。
func (t *SdkMcpTransport) Read(ctx context.Context) (jsonrpc.Message, error) {
	t.mu.Lock()
	queue := t.messages
	t.mu.Unlock()
	var message jsonrpc.Message
	var err error
	if queue != nil {
		message, err = queue.Next(ctx)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.isClosed {
		// -------------------------------------------------------------------------
		// TS 适配层: src/mcp/sdk-mcp-transport.ts  SdkMcpTransport.close
		// -------------------------------------------------------------------------
		// Go SDK 的 ServerSession.Close 会等待在途请求。先向其取消处理器
		// 交付取消通知，再结束读取，使等待请求 context 的 handler 能退出。
		for id := range t.active {
			delete(t.active, id)
			params, err := json.Marshal(mcp.CancelledParams{RequestID: id.Raw(), Reason: "transport closed"})
			if err != nil {
				return nil, err
			}
			return &jsonrpc.Request{Method: "notifications/cancelled", Params: params}, nil
		}
		return nil, io.EOF
	}
	if request, ok := message.(*jsonrpc.Request); ok && request.IsCall() {
		if t.active == nil {
			t.active = make(map[jsonrpc.ID]struct{})
		}
		t.active[request.ID] = struct{}{}
	}
	return message, err
}

// SessionID 返回空字符串。同进程控制通道由 Query 绑定，官方 Go MCP 接口无需协商会话 ID。
func (*SdkMcpTransport) SessionID() string { return "" }
