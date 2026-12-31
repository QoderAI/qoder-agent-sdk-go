package core

import "path/filepath"

const workerCWDEnv = "QODER_WORKER_CWD"

type workerRuntimeLaunchContext struct {
	Env        map[string]string
	WorkerData workerRuntimeLaunchData
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-launch.ts  WorkerRuntimeLaunchContext.workerData
// -------------------------------------------------------------------------
// 为单独传给 Node 启动载体的 workerData 声明 Go 类型，保留 TS 定义的 JSON 层级。
type workerRuntimeLaunchData struct {
	QoderWorkerRuntime struct {
		CWD          string `json:"cwd"`
		RuntimeRoot  string `json:"runtimeRoot"`
		Materialized bool   `json:"materialized"`
	} `json:"qoderWorkerRuntime"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-launch.ts  buildWorkerRuntimeLaunchContext
// -------------------------------------------------------------------------
// 当前 Go 单次 Worker 命令传入独占环境和已准备的路径，runtimeRoot 从路径推导。
func buildWorkerRuntimeLaunchContext(runtimePath string, materialized bool, cwd string, env map[string]string) workerRuntimeLaunchContext {
	runtimeRoot := filepath.Dir(runtimePath)
	env[workerCWDEnv] = cwd
	env[WorkerRuntimeAssetRootEnv] = runtimeRoot
	launch := workerRuntimeLaunchContext{Env: env}
	launch.WorkerData.QoderWorkerRuntime.CWD = cwd
	launch.WorkerData.QoderWorkerRuntime.RuntimeRoot = runtimeRoot
	launch.WorkerData.QoderWorkerRuntime.Materialized = materialized
	return launch
}
