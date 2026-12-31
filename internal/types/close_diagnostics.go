package types

// CloseDiagnosticEvent 只包含 SDK 生成的标识、固定阶段和结果。
// 诊断数据不携带用户输入、路径或原始异常。
type CloseDiagnosticEvent struct {
	CorrelationID string
	Component     CloseDiagnosticComponent
	Stage         CloseDiagnosticStage
	Outcome       CloseDiagnosticOutcome
	ElapsedMs     int64 // ElapsedMs 是该阶段已用时间，单位毫秒。
	ExitCode      *int
	ErrorCode     *CloseDiagnosticErrorCode
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/close-diagnostics.ts  CloseDiagnosticEvent
// -------------------------------------------------------------------------
// 内联的字符串字面量联合转为各自的具名值及常量。
type CloseDiagnosticComponent string

const (
	CloseDiagnosticComponentQuery  CloseDiagnosticComponent = "query"
	CloseDiagnosticComponentWorker CloseDiagnosticComponent = "worker"
)

type CloseDiagnosticStage string

const (
	CloseDiagnosticStageClose              CloseDiagnosticStage = "close"
	CloseDiagnosticStageFlush              CloseDiagnosticStage = "flush"
	CloseDiagnosticStageMemoryFlush        CloseDiagnosticStage = "memory_flush"
	CloseDiagnosticStageSkillFlush         CloseDiagnosticStage = "skill_flush"
	CloseDiagnosticStageMcpClose           CloseDiagnosticStage = "mcp_close"
	CloseDiagnosticStageTransportClose     CloseDiagnosticStage = "transport_close"
	CloseDiagnosticStageReadLoop           CloseDiagnosticStage = "read_loop"
	CloseDiagnosticStageTranscriptFlush    CloseDiagnosticStage = "transcript_flush"
	CloseDiagnosticStageInitialize         CloseDiagnosticStage = "initialize"
	CloseDiagnosticStageWorkerExit         CloseDiagnosticStage = "worker_exit"
	CloseDiagnosticStageWorkerExitObserved CloseDiagnosticStage = "worker_exit_observed"
	CloseDiagnosticStageTerminate          CloseDiagnosticStage = "terminate"
	CloseDiagnosticStageArtifacts          CloseDiagnosticStage = "artifacts"
)

type CloseDiagnosticOutcome string

const (
	CloseDiagnosticStarted   CloseDiagnosticOutcome = "started"
	CloseDiagnosticCompleted CloseDiagnosticOutcome = "completed"
	CloseDiagnosticFailed    CloseDiagnosticOutcome = "failed"
)

type CloseDiagnosticErrorCode string

const CloseDiagnosticStageFailed CloseDiagnosticErrorCode = "SDK_CLOSE_STAGE_FAILED"
