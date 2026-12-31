package core

import (
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
)

// -------------------------------------------------------------------------
// TS 适配层: src/core/close-diagnostics.ts  observeCloseStage
// -------------------------------------------------------------------------
// 观测保留原操作的错误，诊断事件仅包含阶段、耗时和固定错误码。
func ObserveCloseStage(diagnostics DiagnosticsSink, component types.CloseDiagnosticComponent, stage types.CloseDiagnosticStage, operation func() error) error {
	started := time.Now()
	sink, _ := diagnostics.(CloseDiagnosticsSink)
	report := func(outcome types.CloseDiagnosticOutcome) {
		if sink == nil {
			return
		}
		defer func() { _ = recover() }()
		event := types.CloseDiagnosticEvent{
			Component: component,
			Stage:     stage,
			Outcome:   outcome,
			ElapsedMs: time.Since(started).Round(time.Millisecond).Milliseconds(),
		}
		if outcome == types.CloseDiagnosticFailed {
			errorCode := types.CloseDiagnosticStageFailed
			event.ErrorCode = &errorCode
		}
		sink.RecordClose(event)
	}
	report(types.CloseDiagnosticStarted)
	if err := operation(); err != nil {
		report(types.CloseDiagnosticFailed)
		return err
	}
	report(types.CloseDiagnosticCompleted)
	return nil
}
