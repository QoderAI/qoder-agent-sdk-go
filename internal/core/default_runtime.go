package core

type DefaultRuntimeTransport string

const (
	RuntimeTransportProcess DefaultRuntimeTransport = "process"
	RuntimeTransportWorker  DefaultRuntimeTransport = "worker"
)

// -------------------------------------------------------------------------
// TS 适配层: src/core/default-runtime.ts  DEFAULT_RUNTIME_TRANSPORT
// -------------------------------------------------------------------------
// Go 沿用 TS 开发构建缺省值 process。旧版打包可将该值设为 worker。
// DEFAULT_RUNTIME_TRANSPORT 保留给读取默认形态的集成方。查询通过进程级 daemon 执行。
const DEFAULT_RUNTIME_TRANSPORT = RuntimeTransportProcess
