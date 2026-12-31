package daemon

import "errors"

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/legacy-transport-compat.ts  createLegacyDaemonTransport
// -------------------------------------------------------------------------
// options 保持首位，core 已映射启动选项。第二个 TS 参数 launch 的两个字段
// 按声明顺序展开为 mode 和 workerPath，以便两个旧传输入口复用认证检查。
func LegacyDaemonOptions(options StartDaemonOptions, mode string, workerPath *string) (StartDaemonOptions, error) {
	if options.Auth == nil {
		return StartDaemonOptions{}, errors.New("Legacy transport providers require options.auth to execute through the shared daemon.")
	}
	options.LaunchMode = &mode
	options.PathToQoderWorkerRuntime = workerPath
	return options, nil
}
