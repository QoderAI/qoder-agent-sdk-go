package core

import "context"

const QoderWorkerRuntimeErrorCode = "QODER_WORKER_RUNTIME_ERROR"

// QoderWorkerRuntimeError 报告 Worker 运行时失败，并保留退出码、stderr 和原因。
type QoderWorkerRuntimeError struct {
	Message string
	QoderWorkerRuntimeErrorOptions
}

type QoderWorkerRuntimeErrorOptions struct {
	ExitCode *int
	Stderr   *string
	Cause    error
}

func NewQoderWorkerRuntimeError(message string, options *QoderWorkerRuntimeErrorOptions) *QoderWorkerRuntimeError {
	err := &QoderWorkerRuntimeError{Message: message}
	if options != nil {
		err.QoderWorkerRuntimeErrorOptions = *options
	}
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-transport.ts  QoderWorkerRuntimeError
// -------------------------------------------------------------------------
// Code 读取 TS 的只读错误码，Error 和 Unwrap 提供 Go 的错误消息和错误链。
func (e *QoderWorkerRuntimeError) Code() string  { return QoderWorkerRuntimeErrorCode }
func (e *QoderWorkerRuntimeError) Error() string { return e.Message }
func (e *QoderWorkerRuntimeError) Unwrap() error { return e.Cause }

type WorkerTransportOptions struct {
	PathToQoderWorkerRuntime *string        // PathToQoderWorkerRuntime 指向 qoder-worker-runtime.obf.mjs 或等价入口。
	CloseGraceMs             *float64       // CloseGraceMs 是关闭 stdin 后等待 Worker 自行退出的宽限期，单位毫秒，默认 2000。
	ExecArgv                 []string       // ExecArgv 是 Node Worker 的额外参数。默认传空列表以免继承宿主的 flag。
	WorkerData               map[string]any // WorkerData 额外合并到传给 Worker 的顶层数据对象。
}

type WorkerRuntimeTransportOptions struct {
	RuntimeLaunchOptions
	WorkerTransportOptions
	Stderr          *string // Stderr 可为 inherit、pipe 或 ignore。
	StderrHandler   func(string)
	AbortController context.Context // AbortController 对应 Worker 传输任务的取消。
	Diagnostics     DiagnosticsSink
	OnAuthExpired   func() // OnAuthExpired 在认证相关的 Worker 退出后通知一次。
}

// WorkerTransport 保留 Worker 传输的公共形态。查询通过进程级共享 daemon 执行。
type WorkerTransport struct{ options *WorkerTransportOptions }

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-transport.ts  WorkerTransport.default
// -------------------------------------------------------------------------
// 把 TS 类的默认静态实例映射为包级变量。
var DefaultWorkerTransport = &WorkerTransport{}

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-transport.ts  WorkerTransport.constructor
// -------------------------------------------------------------------------
// NewWorkerTransport 配置通过共享 daemon 执行查询的 Worker 提供方。
// 指针字段使此前公开的 Go 零值保持可用且可比较。
func NewWorkerTransport(options WorkerTransportOptions) *WorkerTransport {
	return &WorkerTransport{options: &options}
}

// GetPathToQoderWorkerRuntime 读取配置的 Worker 路径，供查询选择 daemon 宿主形态。
func (w *WorkerTransport) GetPathToQoderWorkerRuntime() *string {
	if w.options == nil {
		return nil
	}
	return w.options.PathToQoderWorkerRuntime
}

// Create 创建通过 Worker 形态的默认 daemon 执行的传输。认证配置缺失时返回错误。
func (w *WorkerTransport) Create(options ProcessTransportOptions) (Transport, error) {
	return createLegacyProviderTransport(options, "worker", w.GetPathToQoderWorkerRuntime())
}
