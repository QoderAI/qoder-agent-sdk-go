package core

import (
	"os"
	"path/filepath"
	"runtime"
)

// ResolveQoderWorkerRuntimePath 优先使用显式路径，再搜索随包或已安装的运行时。
// 候选路径均不存在时返回回退路径。
func ResolveQoderWorkerRuntimePath(explicitPath *string) string {
	if explicitPath != nil && *explicitPath != "" {
		return *explicitPath
	}
	var candidates []string
	for _, root := range resolvePackageRootCandidates() {
		for _, dir := range []string{filepath.Join(root, "dist", "_worker"), filepath.Join(root, "_worker")} {
			candidates = append(candidates, filepath.Join(dir, "qoder-worker-runtime.obf.mjs"), filepath.Join(dir, "qoder-worker-runtime.mjs"))
		}
	}
	for _, candidate := range candidates {
		if pathExists(candidate) {
			return candidate
		}
	}
	return candidates[0]
}

// HasResolvableQoderWorkerRuntime 检查解析路径或对应的 ASAR 解包路径是否存在。
func HasResolvableQoderWorkerRuntime(explicitPath *string) bool {
	path := ResolveQoderWorkerRuntimePath(explicitPath)
	return pathExists(path) || pathExists(resolveAsarUnpackedPath(path))
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-path.ts  resolvePackageRootCandidates
// -------------------------------------------------------------------------
// Go 部署后可从宿主程序旁加载配套产物。源码构建也检查模块根目录，
// 对应 TS 从编译文件位置寻找 dist 和包根。搜索不依赖查询工作目录。
func resolvePackageRootCandidates() []string {
	var roots []string
	if executable, err := os.Executable(); err == nil {
		roots = append(roots, filepath.Dir(executable))
	}
	_, file, _, ok := runtime.Caller(0)
	if ok && filepath.IsAbs(file) {
		roots = append(roots, filepath.Join(filepath.Dir(file), "..", ".."))
	}
	if len(roots) == 0 {
		roots = append(roots, ".")
	}
	return roots
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
