package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type RuntimeCommandOptions struct {
	PathToQoderCLIExecutable *string
	CWD                      *string
	Env                      map[string]string
	Timeout                  time.Duration // 缺省为 30 秒。
}

type RuntimeCommandResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

const defaultCommandTimeout = 30 * time.Second

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-command.ts  runRuntimeCommand
// -------------------------------------------------------------------------
// ctx 承接 options.signal，约束本次独立 CLI 任务。
func RunRuntimeCommand(ctx context.Context, args []string, options RuntimeCommandOptions) (RuntimeCommandResult, error) {
	if err := context.Cause(ctx); err != nil {
		return RuntimeCommandResult{}, err
	}
	path := options.PathToQoderCLIExecutable
	if path != nil && *path != "" && IsQoderWorkerRuntimePath(*path) ||
		(path == nil || *path == "") && runtimeCLIOverride() == "" && DEFAULT_RUNTIME_TRANSPORT == RuntimeTransportWorker {
		return runWorkerCommand(ctx, args, options)
	}
	cwd := ""
	if options.CWD != nil {
		cwd = *options.CWD
	}
	executable, err := ResolveProcessCLI(ctx, path, cwd, append(os.Environ(), environmentList(options.Env)...))
	if err != nil {
		return RuntimeCommandResult{}, err
	}
	options.PathToQoderCLIExecutable = &executable
	return runProcessCommand(ctx, args, options)
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-command.ts  runProcessCommand
// -------------------------------------------------------------------------
// ctx 约束本次进程及其输出读取。Go 为脚本入口显式启动 Node，兼容 Windows 上无 shebang 的 CLI 产物。
func runProcessCommand(ctx context.Context, args []string, options RuntimeCommandOptions) (RuntimeCommandResult, error) {
	executable := *options.PathToQoderCLIExecutable
	cwd := ""
	if options.CWD != nil {
		cwd = *options.CWD
	}
	env := append(os.Environ(), environmentList(options.Env)...)
	if IsScriptFile(executable) {
		args = append([]string{executable}, args...)
		executable = "node"
	}
	executable, err := utils.ChildProcessExecutable(executable, cwd, env)
	if err != nil {
		return RuntimeCommandResult{}, err
	}
	processCtx, cancel := context.WithTimeoutCause(ctx, commandTimeout(options.Timeout), commandTimeoutError(options.Timeout))
	defer cancel()
	cmd := exec.CommandContext(processCtx, executable, args...)
	cmd.Dir, cmd.Env = cwd, env
	return runtimeCommandResult(processCtx, cmd)
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-command.ts  runWorkerCommand
// -------------------------------------------------------------------------
// ctx 约束本次 Worker 任务。Go 在受控的 Node 子进程中创建 Worker，通过 stdin 传入启动描述。
func runWorkerCommand(ctx context.Context, args []string, options RuntimeCommandOptions) (RuntimeCommandResult, error) {
	resolvedPath, err := filepath.Abs(ResolveQoderWorkerRuntimePath(options.PathToQoderCLIExecutable))
	if err != nil {
		return RuntimeCommandResult{}, err
	}
	runtimePath, err := PrepareQoderWorkerRuntimePath(resolvedPath, "")
	if err != nil {
		return RuntimeCommandResult{}, err
	}
	if !pathExists(runtimePath) {
		return RuntimeCommandResult{}, fmt.Errorf("Qoder worker runtime not found: %s", runtimePath)
	}
	cwd := ""
	if options.CWD != nil {
		cwd = *options.CWD
	} else if cwd, err = os.Getwd(); err != nil {
		return RuntimeCommandResult{}, err
	}
	env := mergeEnvironment(options.Env)
	delete(env, "NODE_OPTIONS")
	materialized := runtimePath != resolvedPath && runtimePath != resolveAsarUnpackedPath(resolvedPath)
	launch := buildWorkerRuntimeLaunchContext(runtimePath, materialized, cwd, env)
	payload, err := json.Marshal(struct {
		RuntimePath string                  `json:"runtimePath"`
		Argv        []string                `json:"argv"`
		Env         map[string]string       `json:"env"`
		WorkerData  workerRuntimeLaunchData `json:"workerData"`
	}{
		RuntimePath: runtimePath,
		Argv:        args,
		Env:         launch.Env,
		WorkerData:  launch.WorkerData,
	})
	if err != nil {
		return RuntimeCommandResult{}, err
	}
	workCtx, cancel := context.WithTimeoutCause(ctx, commandTimeout(options.Timeout), commandTimeoutError(options.Timeout))
	defer cancel()
	cmd := exec.CommandContext(workCtx, "node", "-e", workerCommandBootstrap)
	cmd.Env = environmentList(launch.Env)
	cmd.Stdin = bytes.NewReader(payload)
	result, err := runtimeCommandResult(workCtx, cmd)
	if err != nil {
		return RuntimeCommandResult{}, err
	}
	if _, message, found := strings.Cut(result.Stderr, workerCommandErrorMarker); found && result.ExitCode != 0 {
		return RuntimeCommandResult{}, errors.New(strings.TrimSpace(message))
	}
	return result, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-command.ts  runWorkerCommand
// -------------------------------------------------------------------------
// Worker 自身的退出码仍交给 CLI 命令解析，Node 的 Worker 异常通过 stderr 标记传回。
const workerCommandErrorMarker = "\x00qoder-worker-error\x00"

const workerCommandBootstrap = `
const { readFileSync } = require('node:fs');
const { Worker } = require('node:worker_threads');
const { runtimePath, argv, env, workerData } = JSON.parse(readFileSync(0, 'utf8'));
const reportError = error => {
  process.stderr.write('\x00qoder-worker-error\x00' + error.message + '\n');
  process.exitCode = 1;
};
try {
  const worker = new Worker(runtimePath, { argv, env, workerData, execArgv: [], stdin: true, stdout: true, stderr: true });
  worker.stdin.end();
  worker.stdout.pipe(process.stdout, { end: false });
  worker.stderr.pipe(process.stderr, { end: false });
  worker.once('error', reportError);
  worker.once('exit', code => { process.exitCode ??= code; });
} catch (error) {
  reportError(error);
}`

func mergeEnvironment(overrides map[string]string) map[string]string {
	env := make(map[string]string)
	for _, entry := range os.Environ() {
		if key, value, ok := strings.Cut(entry, "="); ok && key != "" {
			env[key] = value
		}
	}
	for key, value := range overrides {
		env[key] = value
	}
	return env
}

func commandTimeout(timeout time.Duration) time.Duration {
	if timeout == 0 {
		return defaultCommandTimeout
	}
	return timeout
}

func commandTimeoutError(timeout time.Duration) error {
	return fmt.Errorf("qodercli subprocess timed out after %dms", commandTimeout(timeout).Milliseconds())
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-command.ts  runProcessCommand, runWorkerCommand
// -------------------------------------------------------------------------
// ctx 是拥有该子进程生命周期的任务。exec 同时排空两个输出管道并等待退出；启动失败与非零退出码分开返回。
func runtimeCommandResult(ctx context.Context, cmd *exec.Cmd) (RuntimeCommandResult, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 250 * time.Millisecond
	err := cmd.Run()
	if cause := context.Cause(ctx); cause != nil {
		return RuntimeCommandResult{}, cause
	}
	exitCode := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return RuntimeCommandResult{}, err
		}
		exitCode = exit.ExitCode()
		if exitCode < 0 {
			exitCode = 1
		}
	}
	return RuntimeCommandResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
	}, nil
}
