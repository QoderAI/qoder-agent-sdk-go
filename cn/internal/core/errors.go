package core

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

const QoderCliProcessErrorCode = "QODER_CLI_PROCESS_ERROR"

// QoderCliProcessError 报告 CLI 子进程失败，并保留退出状态、stderr 和原因。
type QoderCliProcessError struct {
	Message string
	QoderCliProcessErrorOptions
}

type QoderCliProcessErrorOptions struct {
	ExitCode *int
	Signal   *string
	Stderr   *string
	Cause    error
}

func NewQoderCliProcessError(message string, options *QoderCliProcessErrorOptions) *QoderCliProcessError {
	err := &QoderCliProcessError{Message: message}
	if options != nil {
		err.QoderCliProcessErrorOptions = *options
	}
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/errors.ts  QoderCliProcessError
// -------------------------------------------------------------------------
// Code 读取 TS 的只读错误码，Error 和 Unwrap 提供 Go 的错误消息和错误链。
func (e *QoderCliProcessError) Code() string  { return QoderCliProcessErrorCode }
func (e *QoderCliProcessError) Error() string { return e.Message }
func (e *QoderCliProcessError) Unwrap() error { return e.Cause }

// FrameTooLargeError 区分超出 JSONL 字节上限的输入与输出。
type FrameTooLargeError struct {
	Direction        string // input 或 output
	Limit            int    // 字节
	ActualBytes      int
	Source           string
	InputMessageUUID *string // 仅在写入前拒绝用户输入时提供。
}

func NewFrameTooLargeError(direction string, limit, actualBytes int, source string, inputMessageUUID *string) *FrameTooLargeError {
	return &FrameTooLargeError{
		Direction:        direction,
		Limit:            limit,
		ActualBytes:      actualBytes,
		Source:           source,
		InputMessageUUID: inputMessageUUID,
	}
}

func (e *FrameTooLargeError) Code() string {
	if e.Direction == "input" {
		return "SDK_INPUT_TOO_LARGE"
	}
	return "SDK_OUTPUT_TOO_LARGE"
}

func (e *FrameTooLargeError) Error() string {
	message := fmt.Sprintf("%s exceeded the %d-byte frame limit", e.Source, e.Limit)
	if e.Direction == "input" {
		message += ". Reduce the input text or remove attachments and try again."
	}
	return message
}

// QoderCliInitializationError 保留 CLI 在初始化完成前返回的原始结果及错误码。
type QoderCliInitializationError struct{ Result protocol.SDKResultMessage }

func NewQoderCliInitializationError(result protocol.SDKResultMessage) *QoderCliInitializationError {
	return &QoderCliInitializationError{Result: result}
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/errors.ts  QoderCliInitializationError
// -------------------------------------------------------------------------
// 从结果派生只读错误码和消息，保留字符串、数字和缺省三种情况。
func (e *QoderCliInitializationError) resultFields() (string, []string, protocol.SDKResultErrorCode) {
	switch result := e.Result.(type) {
	case protocol.SDKResultSuccess:
		return result.Result, nil, result.ErrorCode
	case *protocol.SDKResultSuccess:
		if result != nil {
			return result.Result, nil, result.ErrorCode
		}
	case protocol.SDKResultError:
		return "", result.Errors, result.ErrorCode
	case *protocol.SDKResultError:
		if result != nil {
			return "", result.Errors, result.ErrorCode
		}
	}
	return "", nil, nil
}

func (e *QoderCliInitializationError) Code() protocol.SDKResultErrorCode {
	_, _, code := e.resultFields()
	return code
}

func (e *QoderCliInitializationError) Error() string {
	message, details, _ := e.resultFields()
	if len(details) != 0 {
		lines := make([]string, 0, len(details))
		for _, line := range details {
			if strings.TrimSpace(line) != "" {
				lines = append(lines, line)
			}
		}
		message = strings.Join(lines, "\n")
	}
	if strings.TrimSpace(message) == "" {
		return "Qoder CLI initialization failed."
	}
	return message
}

// AbortError 表示操作已中止。Message 缺省时使用与 DOM AbortError 一致的默认提示。
type AbortError struct{ Message *string }

func NewAbortError(message *string) *AbortError { return &AbortError{Message: message} }

func (e *AbortError) Error() string {
	if e.Message == nil {
		return "Operation was aborted"
	}
	return *e.Message
}

// ModelPolicyTimeoutError 表示 resolveModel 超时，需要调用方决定是否重试。
type ModelPolicyTimeoutError struct{ TimeoutMs float64 } // 回调等待上限，单位毫秒。
func (e *ModelPolicyTimeoutError) Error() string {
	return fmt.Sprintf("resolveModel did not return within %gms. Increase resolveModelTimeoutMs or ensure the callback resolves faster.", e.TimeoutMs)
}

// ProtocolVersionMismatchError 表示 CLI 公告的协议主版本与 SDK 的构建版本不兼容。
type ProtocolVersionMismatchError struct {
	CLIProtocolVersion string
	SDKProtocolVersion string
}

func NewProtocolVersionMismatchError(cliProtocolVersion, sdkProtocolVersion string) *ProtocolVersionMismatchError {
	return &ProtocolVersionMismatchError{CLIProtocolVersion: cliProtocolVersion, SDKProtocolVersion: sdkProtocolVersion}
}

func (e *ProtocolVersionMismatchError) Error() string {
	return fmt.Sprintf("Wire protocol major mismatch: CLI announced \"%s\" but this SDK was built for \"%s\". Upgrade either qodercli or @qoder-ai/qoder-agent-sdk so the major versions align.", e.CLIProtocolVersion, e.SDKProtocolVersion)
}

// UnsupportedCliCapabilityError 表示 CLI 的 system/init 消息未公告操作所需的能力。
type UnsupportedCliCapabilityError struct{ Capability string }

func NewUnsupportedCliCapabilityError(capability string) *UnsupportedCliCapabilityError {
	return &UnsupportedCliCapabilityError{Capability: capability}
}

func (e *UnsupportedCliCapabilityError) Error() string {
	return fmt.Sprintf("The running qodercli does not advertise the required capability \"%s\". Upgrade qodercli or use a matching bundled SDK runtime.", e.Capability)
}

// CONTROL_REQUEST_TIMEOUT_CODE 标识出站控制请求的本地超时。
const CONTROL_REQUEST_TIMEOUT_CODE = "CONTROL_REQUEST_TIMEOUT"

// ControlRequestError 表示运行时拒绝控制请求。公开字段按 TS 构造器选项排列，
// 其中 Message 保存基类 Error.message，其余字段对应同名的只读成员。
type ControlRequestError struct {
	RequestID string
	Message   string
	Code      *string
	Retryable bool // 仅在运行时保证重试不会重复执行原操作时为 true。
	Details   map[string]json.RawMessage
}

func (e *ControlRequestError) Error() string { return e.Message }

func NewControlRequestError(options ControlRequestError) *ControlRequestError { return &options }
