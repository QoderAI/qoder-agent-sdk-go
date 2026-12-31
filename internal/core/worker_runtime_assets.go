package core

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
)

const WorkerRuntimeAssetRootEnv = "QODER_WORKER_RUNTIME_ASSET_ROOT"

var asarSegmentPattern = regexp.MustCompile(`(^|[\\/])app\.asar([\\/]|$)`)

const readyMarker = ".qoder-worker-runtime-ready"

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-assets.ts  isInsideElectronAsar, resolveAsarUnpackedPath
// -------------------------------------------------------------------------
// 单次正则查找同时判断路径是否位于 asar 内，并定位要替换的路径段。
func resolveAsarUnpackedPath(candidate string) string {
	p := asarSegmentPattern.FindStringSubmatchIndex(candidate)
	if p == nil {
		return ""
	}
	return candidate[:p[3]] + "app.asar.unpacked" + candidate[p[4]:]
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-assets.ts  prepareQoderWorkerRuntimePath, materializeRuntimeRoot
// -------------------------------------------------------------------------
// 路径参数保留 TS 顺序；末尾 options 只取 Go 启动路径所用的 cacheDir，
// 空字符串使缓存目录使用默认值。
func PrepareQoderWorkerRuntimePath(path, cacheDir string) (string, error) {
	unpacked := resolveAsarUnpackedPath(path)
	if unpacked == "" {
		return path, nil
	}
	if pathExists(unpacked) {
		return unpacked, nil
	}
	root := filepath.Dir(path)
	materialized, err := materializeRuntimeRoot(root, path, cacheDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(materialized, filepath.Base(path)), nil
}

func materializeRuntimeRoot(root, entry, cacheDir string) (string, error) {
	key := computeRuntimeCacheKey(root, entry)
	cache, err := prepareCacheRoot(cacheDir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(cache, key)
	ready := func() bool {
		data, err := os.ReadFile(filepath.Join(target, readyMarker))
		return err == nil && string(data) == key
	}
	if ready() {
		return target, nil
	}
	stage, err := os.MkdirTemp(cache, ".setup-"+key+"-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	source, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	if err = copyRuntimeTree(source, stage, source); err != nil {
		return "", err
	}
	if err = os.WriteFile(filepath.Join(stage, readyMarker), []byte(key), 0600); err != nil {
		return "", err
	}
	if err = os.Rename(stage, target); err != nil && !ready() {
		return "", err
	}
	return target, nil
}

func computeRuntimeCacheKey(root, path string) string {
	hash := sha256.New()
	hash.Write([]byte("qoder-worker-runtime-v2\x00"))
	if data, err := os.ReadFile(filepath.Join(root, "runtime-info.json")); err == nil {
		hash.Write(data)
	} else {
		hash.Write([]byte(path))
		if info, err := os.Stat(path); err == nil {
			t := info.ModTime()
			ms := float64(t.Unix())*1000 + float64(t.Nanosecond())/1e6
			fmt.Fprintf(hash, "%d\x00%s", info.Size(), strconv.FormatFloat(ms, 'f', -1, 64))
		}
	}
	return fmt.Sprintf("runtime-%x", hash.Sum(nil)[:12])
}

func copyRuntimeTree(source, target, root string) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0700); err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		src, dst := filepath.Join(source, name), filepath.Join(target, name)
		switch {
		case entry.IsDir():
			err = copyRuntimeTree(src, dst, root)
		case entry.Type()&os.ModeSymlink != 0:
			err = copyRuntimeLink(src, dst, root)
		case entry.Type().IsRegular():
			err = copyRuntimeFile(src, dst)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-assets.ts  copyRuntimeTree
// -------------------------------------------------------------------------
// 单独处理 Go 的符号链接复制，验证目标仍在源运行时目录内。
func copyRuntimeLink(src, dst, root string) error {
	resolved, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	fromRoot, err := filepath.Rel(root, resolved)
	if err != nil || !filepath.IsLocal(fromRoot) {
		return fmt.Errorf("Link outside the worker runtime: %s", src)
	}
	rel, err := filepath.Rel(filepath.Dir(src), resolved)
	if err != nil {
		return err
	}
	return os.Symlink(rel, dst)
}

var executableAsset = regexp.MustCompile(`\.(node|dylib|exe)$|\.so(\.\d+)*$`)

// -------------------------------------------------------------------------
// TS 适配层: src/core/worker-runtime-assets.ts  copyRuntimeTree, runtimeFileMode
// -------------------------------------------------------------------------
// Go 在复制普通文件时一并确定权限，并在写入后对现有目标文件应用权限。
func copyRuntimeFile(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	mode := info.Mode().Perm()
	if mode == 0 {
		mode = 0644
	}
	if runtime.GOOS != "windows" && (info.Name() == "rg" || info.Name() == "spawn-helper" || executableAsset.MatchString(info.Name())) {
		mode = 0755
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err = os.WriteFile(dst, data, mode); err != nil || runtime.GOOS == "windows" {
		return err
	}
	return os.Chmod(dst, mode)
}

func prepareCacheRoot(cacheDir string) (string, error) {
	parent, name := filepath.Dir(cacheDir), filepath.Base(cacheDir)
	if cacheDir == "" {
		var err error
		parent, err = os.UserHomeDir()
		if err != nil {
			return "", err
		}
		name = ".qoder-sdk-worker-runtime"
	}
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	check := func(path string, mask os.FileMode) error {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() || !safeCachePermissions(info, mask) {
			return fmt.Errorf("Unsafe worker runtime cache directory: %s", path)
		}
		return nil
	}
	if err = check(parent, 0022); err != nil {
		return "", err
	}
	root := filepath.Join(parent, name)
	if err = os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	return root, check(root, 0077)
}
