package utils

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonProcessController.spawn
// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-command.ts  runProcessCommand
// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  submitFeedback
// -------------------------------------------------------------------------
// Node 用传给子进程的 PATH 查找裸命令；exec.Command 使用宿主 PATH。
// 调用者先确定绝对路径，避免为一次启动临时修改全局环境。
func ChildProcessExecutable(name, cwd string, env []string) (string, error) {
	if name == "" || filepath.Base(name) != name || env == nil {
		return name, nil
	}
	path := "/usr/bin:/bin"
	if runtime.GOOS == "windows" {
		path = os.Getenv("PATH")
	}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if key == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(key, "PATH") {
			path = value
		}
	}
	paths := filepath.SplitList(path)
	if runtime.GOOS == "windows" || len(paths) == 0 {
		paths = append([]string{"."}, paths...)
	}
	var permission error
	for _, dir := range paths {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(cwd, dir)
		}
		candidate, err := filepath.Abs(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		resolved, err := exec.LookPath(candidate)
		if err == nil {
			return resolved, nil
		}
		if errors.Is(err, os.ErrPermission) {
			permission = err
		}
	}
	if permission != nil {
		return "", permission
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}
