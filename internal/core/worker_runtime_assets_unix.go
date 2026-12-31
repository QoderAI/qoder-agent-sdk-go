//go:build unix

package core

import (
	"os"
	"syscall"
)

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-assets.ts  prepareCacheRoot
// -------------------------------------------------------------------------
// Unix 与 Node 的 geteuid 校验相同，拒绝其他用户拥有或可写的缓存目录。
func safeCachePermissions(info os.FileInfo, mask os.FileMode) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint64(stat.Uid) == uint64(os.Geteuid()) && info.Mode().Perm()&mask == 0
}
