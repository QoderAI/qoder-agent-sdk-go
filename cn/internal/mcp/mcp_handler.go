package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/mcp-handler.ts  PendingMcpResponse
// -------------------------------------------------------------------------
// resolve 和 reject 归入同一个只能完成一次的 Future。
type pendingMcpResponse struct {
	complete func(json.RawMessage, error) bool
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/mcp-handler.ts  PendingMcpResponse, handleMcpRequest
// -------------------------------------------------------------------------
// 以服务器名和有类型的 JSON-RPC ID 关联 Future，区分数字与字符串 ID。
type pendingMcpResponseKey struct {
	serverName string
	id         jsonrpc.ID
}

type PendingMcpResponses struct {
	mu       sync.Mutex
	mapByKey map[pendingMcpResponseKey]*pendingMcpResponse
}

func IsJSONRPCRequest(message json.RawMessage) bool {
	decoded, _ := jsonrpc.DecodeMessage(message)
	request, ok := decoded.(*jsonrpc.Request)
	return ok && request.IsCall()
}

func IsJSONRPCResponse(message json.RawMessage) bool {
	decoded, _ := jsonrpc.DecodeMessage(message)
	response, ok := decoded.(*jsonrpc.Response)
	return ok && response.ID.IsValid() && (response.Error != nil || response.Result != nil)
}

func IsJSONRPCNotification(message json.RawMessage) bool {
	decoded, _ := jsonrpc.DecodeMessage(message)
	request, ok := decoded.(*jsonrpc.Request)
	return ok && !request.IsCall()
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/mcp-handler.ts  handleMcpRequest
// -------------------------------------------------------------------------
// HandleMcpRequest 投递 CLI 的消息，并使用请求 context 等候相应的 MCP 回包。
// Go 也允许查询读取协程分开投递与等待，保持请求的投递顺序。
func HandleMcpRequest(ctx context.Context, serverName string, message json.RawMessage, transport *SdkMcpTransport, pendingResponses *PendingMcpResponses) (json.RawMessage, error) {
	await, err := BeginMcpRequest(ctx, serverName, message, transport, pendingResponses)
	if err != nil {
		return nil, err
	}
	return await()
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/mcp-handler.ts  handleMcpRequest
// -------------------------------------------------------------------------
// 控制帧读取协程同步登记并投递。返回的等待函数必须调用一次，以便并发等候并回收登记。
func BeginMcpRequest(ctx context.Context, serverName string, message json.RawMessage, transport *SdkMcpTransport, pendingResponses *PendingMcpResponses) (func() (json.RawMessage, error), error) {
	decoded, err := jsonrpc.DecodeMessage(message)
	if err != nil {
		return nil, err
	}
	request, isRequest := decoded.(*jsonrpc.Request)
	if !isRequest || !request.IsCall() {
		if err := transport.Receive(ctx, message); err != nil {
			return nil, err
		}
		return func() (json.RawMessage, error) {
			return json.RawMessage(`{"jsonrpc":"2.0"}`), context.Cause(ctx)
		}, nil
	}

	key := pendingMcpResponseKey{serverName: serverName, id: request.ID}
	future, complete := utils.NewFuture[json.RawMessage]()
	pending := &pendingMcpResponse{complete: complete}
	pendingResponses.mu.Lock()
	if pendingResponses.mapByKey[key] != nil {
		pendingResponses.mu.Unlock()
		return nil, fmt.Errorf("MCP server %q already has a pending request with ID %v", serverName, request.ID.Raw())
	}
	if pendingResponses.mapByKey == nil {
		pendingResponses.mapByKey = make(map[pendingMcpResponseKey]*pendingMcpResponse)
	}
	pendingResponses.mapByKey[key] = pending
	pendingResponses.mu.Unlock()
	removePending := func() {
		pendingResponses.mu.Lock()
		defer pendingResponses.mu.Unlock()
		if pendingResponses.mapByKey[key] == pending {
			delete(pendingResponses.mapByKey, key)
		}
	}
	if err := transport.Receive(ctx, message); err != nil {
		removePending()
		return nil, err
	}
	return func() (json.RawMessage, error) {
		defer removePending()
		response, err := future.Await(ctx)
		if err != nil && context.Cause(ctx) != nil {
			// -------------------------------------------------------------------------
			// TS 适配层: src/query/query-runner.ts  QueryRunner.handleControlRequest
			// -------------------------------------------------------------------------
			// 将控制请求取消传给官方 MCP SDK 持有的工具请求 context。
			params, _ := json.Marshal(sdk.CancelledParams{RequestID: request.ID.Raw(), Reason: err.Error()})
			notification, _ := jsonrpc.EncodeMessage(&jsonrpc.Request{Method: "notifications/cancelled", Params: params})
			_ = transport.Receive(context.WithoutCancel(ctx), notification)
		}
		return response, err
	}, nil
}

func RouteMcpResponse(serverName string, message json.RawMessage, pendingResponses *PendingMcpResponses) bool {
	decoded, _ := jsonrpc.DecodeMessage(message)
	response, ok := decoded.(*jsonrpc.Response)
	if !ok || !response.ID.IsValid() {
		return false
	}
	key := pendingMcpResponseKey{serverName: serverName, id: response.ID}
	pendingResponses.mu.Lock()
	defer pendingResponses.mu.Unlock()
	if pending := pendingResponses.mapByKey[key]; pending != nil {
		delete(pendingResponses.mapByKey, key)
		return pending.complete(bytes.Clone(message), nil)
	}
	return false
}

func RejectAllPending(serverName string, err error, pendingResponses *PendingMcpResponses) int {
	pendingResponses.mu.Lock()
	defer pendingResponses.mu.Unlock()
	count := 0
	for key, pending := range pendingResponses.mapByKey {
		if key.serverName == serverName {
			delete(pendingResponses.mapByKey, key)
			pending.complete(nil, err)
			count++
		}
	}
	return count
}
