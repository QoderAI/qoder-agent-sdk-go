package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
)

// DiagnosticsSink 是查询运行时使用的内部诊断接口。
type DiagnosticsSink interface {
	Record(message string, cause error)
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/sdk-diagnostics.ts  DiagnosticsSink
// -------------------------------------------------------------------------
// 可选的 recordClose 单独声明，只有 Record 的实现仍满足 DiagnosticsSink。
type CloseDiagnosticsSink interface {
	DiagnosticsSink
	RecordClose(event types.CloseDiagnosticEvent)
}

type SdkDiagnosticsOptions struct {
	OnCloseDiagnostic func(types.CloseDiagnosticEvent)
	Debug             *bool
	DebugFile         *string
	Stderr            func(string)
}

const sdkDebugEnv = "QODER_AGENT_SDK_DEBUG"

func isSdkDiagnosticsEnabled(options SdkDiagnosticsOptions) bool {
	if options.DebugFile != nil && *options.DebugFile != "" || options.Debug != nil && *options.Debug {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(sdkDebugEnv))) {
	case "", "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/sdk-diagnostics.ts  SdkDiagnostics
// -------------------------------------------------------------------------
// correlationID 对应 TS 的 correlationId，按 Go 的 ID 缩写命名。
type SdkDiagnostics struct {
	correlationID     string
	onCloseDiagnostic func(types.CloseDiagnosticEvent)
	enabled           bool
	debugFile         string
	stderr            func(string)

	// Go 用互斥锁和一个后台任务实现 queueMicrotask 的依序交付，
	// 允许宿主回调重入关闭流程。下面三个字段仅管理这条通知队列。
	mu          sync.Mutex
	closeEvents []types.CloseDiagnosticEvent
	delivering  bool
}

func NewSdkDiagnostics(options SdkDiagnosticsOptions) *SdkDiagnostics {
	diagnostics := &SdkDiagnostics{
		correlationID:     uuid.NewString(),
		onCloseDiagnostic: options.OnCloseDiagnostic,
		enabled:           isSdkDiagnosticsEnabled(options),
	}
	if options.DebugFile != nil {
		diagnostics.debugFile = *options.DebugFile
	}
	diagnostics.stderr = options.Stderr
	return diagnostics
}

func (d *SdkDiagnostics) Record(message string, cause error) {
	if !d.enabled {
		return
	}
	defer func() { _ = recover() }()
	line := time.Now().UTC().Format("2006-01-02T15:04:05.000Z") + " " + message
	if cause != nil {
		line += "\n" + cause.Error()
	}
	line += "\n"
	if d.debugFile != "" {
		if os.MkdirAll(filepath.Dir(d.debugFile), 0o755) != nil {
			return
		}
		file, err := os.OpenFile(d.debugFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			defer file.Close()
			_, _ = file.WriteString(line)
		}
		return
	}
	if d.stderr != nil {
		d.stderr(line)
		return
	}
	_, _ = os.Stderr.WriteString(line)
}

func (d *SdkDiagnostics) RecordClose(event types.CloseDiagnosticEvent) {
	if d.onCloseDiagnostic == nil && !d.enabled {
		return
	}
	event.CorrelationID = d.correlationID
	d.mu.Lock()
	d.closeEvents = append(d.closeEvents, event)
	if !d.delivering {
		d.delivering = true
		go d.deliverCloseEvents()
	}
	d.mu.Unlock()
}

func (d *SdkDiagnostics) deliverCloseEvents() {
	for {
		d.mu.Lock()
		if len(d.closeEvents) == 0 {
			d.closeEvents = nil
			d.delivering = false
			d.mu.Unlock()
			return
		}
		event := d.closeEvents[0]
		d.closeEvents[0] = types.CloseDiagnosticEvent{}
		d.closeEvents = d.closeEvents[1:]
		d.mu.Unlock()
		d.deliverCloseEvent(event)
	}
}

func (d *SdkDiagnostics) deliverCloseEvent(event types.CloseDiagnosticEvent) {
	defer func() { _ = recover() }()
	if d.enabled {
		diagnostic := map[string]any{
			"correlationId": event.CorrelationID,
			"component":     event.Component,
			"stage":         event.Stage,
			"outcome":       event.Outcome,
			"elapsedMs":     event.ElapsedMs,
		}
		if event.ErrorCode != nil {
			diagnostic["errorCode"] = *event.ErrorCode
		}
		if event.ExitCode != nil {
			diagnostic["exitCode"] = *event.ExitCode
		}
		data, _ := json.Marshal(diagnostic)
		d.Record("[SDK close] "+string(data), nil)
	}
	if d.onCloseDiagnostic != nil {
		d.onCloseDiagnostic(event)
	}
}
