package core

import (
	"regexp"
	"strings"
)

var workerRuntimeEntryPattern = regexp.MustCompile(`(?i)^(?:qoder(?:cli|clicn|cn)?-)?worker-runtime(?:\.obf)?\.mjs$`)

// IsQoderWorkerRuntimePath 判断路径的文件名是否为 Worker 运行时入口。
func IsQoderWorkerRuntimePath(candidate string) bool {
	fileName := candidate[strings.LastIndexAny(candidate, `/\`)+1:]
	return workerRuntimeEntryPattern.MatchString(fileName)
}
