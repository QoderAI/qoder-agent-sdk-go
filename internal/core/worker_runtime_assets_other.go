//go:build !unix

package core

import "os"

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-assets.ts  prepareCacheRoot
// -------------------------------------------------------------------------
// 与 Node 在缺少 geteuid 的系统上一致，只在调用方校验路径确实是目录。
func safeCachePermissions(os.FileInfo, os.FileMode) bool { return true }
