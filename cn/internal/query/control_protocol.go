package query

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/query/control-protocol.ts  generateRequestId
// -------------------------------------------------------------------------
// 用随机的 base-36 字符串关联同一会话内的请求与响应。
func generateRequestID() string {
	var bytes [8]byte
	rand.Read(bytes[:])
	return strconv.FormatUint(binary.BigEndian.Uint64(bytes[:]), 36)
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/control-protocol.ts  createControlRequest
// -------------------------------------------------------------------------
// 嵌入协议分支以满足联合的标记接口，由 JSON 编码补齐旧请求的 subtype。
// 编码时取出请求类别，供 QueryRunner 登记请求，无需再解码一次正文。
type normalizedControlRequest struct {
	protocol.SDKControlRequestInner
	data json.RawMessage
}

func (r normalizedControlRequest) MarshalJSON() ([]byte, error) {
	return r.data, nil
}

func createControlRequest(requestID string, request protocol.SDKControlRequestInner) (protocol.SDKControlRequest, string, error) {
	data, err := json.Marshal(request)
	if err != nil {
		return protocol.SDKControlRequest{}, "", err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return protocol.SDKControlRequest{}, "", err
	}
	if fields == nil {
		return protocol.SDKControlRequest{}, "", errors.New("control request body is required")
	}
	legacy, hasType := fields["type"]
	if _, hasSubtype := fields["subtype"]; hasType && !hasSubtype {
		fields["subtype"] = legacy
		data, err = json.Marshal(fields)
		if err != nil {
			return protocol.SDKControlRequest{}, "", err
		}
	}
	envelope := protocol.SDKControlRequest{
		RequestID: requestID,
		Request:   normalizedControlRequest{SDKControlRequestInner: request, data: data},
	}
	return envelope, getControlRequestSubtype(fields), nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/control-protocol.ts  createControlResponse
// -------------------------------------------------------------------------
// 响应正文用具名回调结果编码，再交给协议的开放 JSON 对象字段。
func createControlResponse(requestID string, result any) (protocol.SDKControlResponse, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return protocol.SDKControlResponse{}, err
	}
	var body map[string]json.RawMessage
	if err = json.Unmarshal(data, &body); err != nil {
		return protocol.SDKControlResponse{}, err
	}
	return protocol.SDKControlResponse{Response: protocol.ControlSuccessResponse{RequestID: requestID, Response: &body}}, nil
}

func createControlErrorResponse(requestID, message string, code *string) protocol.SDKControlResponse {
	return protocol.SDKControlResponse{Response: protocol.ControlErrorResponse{
		RequestID: requestID,
		Error:     message,
		Code:      code,
	}}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/control-protocol.ts  getControlRequestSubtype
// -------------------------------------------------------------------------
// 读取 createControlRequest 已解码的判别字段，保留 subtype 优先的规则。
func getControlRequestSubtype(fields map[string]json.RawMessage) string {
	for _, key := range []string{"subtype", "type"} {
		var subtype *string
		if raw, ok := fields[key]; ok && json.Unmarshal(raw, &subtype) == nil && subtype != nil {
			return *subtype
		}
	}
	return "unknown"
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/control-protocol.ts  isKeepAlive, isStreamlinedText, isStreamlinedToolUseSummary, isPostTurnSummary
// -------------------------------------------------------------------------
// 合并同一分类的判别项，供自定义传输返回的消息跳过查询输出。
func isInformationalMessage(wire []byte) bool {
	var tag struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(wire, &tag); err != nil {
		return false
	}
	switch tag.Type {
	case "keepalive", "keep_alive", "streamlined_text", "streamlined_tool_use_summary", "post_turn_summary":
		return true
	default:
		return false
	}
}
