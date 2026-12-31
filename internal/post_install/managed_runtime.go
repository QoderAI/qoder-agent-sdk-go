package post_install

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/cpu"
)

// -------------------------------------------------------------------------
// TS 适配层: scripts/postinstall.cjs  runtime download
// -------------------------------------------------------------------------
// Go 模块没有 postinstall。首次启动本地进程和预装命令共用编译时内嵌的制品锁表。
// core 与预装命令传入发布模块的品牌配置，避免 core → post_install → core 的循环依赖。
//
//go:embed runtime-lock.json
var managedRuntimeLock []byte

const (
	managedRuntimeTimeout = 5 * time.Minute
	maxRuntimeArchiveSize = 512 << 20
	maxRuntimeBinarySize  = 512 << 20
)

type managedRuntimeArtifact struct {
	URL             string `json:"url"`
	SHA256          string `json:"sha256"`
	Executable      string `json:"executable"`
	MinWindowsBuild uint32 `json:"minWindowsBuild"`
}

type managedRuntimeTable struct {
	Version string                                       `json:"version"`
	Brands  map[string]map[string]managedRuntimeArtifact `json:"brands"`
}

// ManagedRuntimeInstallOptions 用于预装锁定版本。空目标使用本机平台。
type ManagedRuntimeInstallOptions struct {
	Brand         string
	ConfigDirName string
	Target        string
	CacheDir      string
	LocalArchive  string
	Offline       bool
	Diagnostics   diagnosticsSink
}

// diagnosticsSink 由 *core.SdkDiagnostics 的 Record 方法隐式实现。
type diagnosticsSink interface {
	Record(message string, cause error)
}

type managedRuntimeInstaller struct {
	cacheDir     string
	brand        string
	version      string
	target       string
	artifact     managedRuntimeArtifact
	localArchive string
	offline      bool
	diagnostics  diagnosticsSink
}

// InstallManagedRuntime 只安装运行时，ctx 约束本次下载、缓存锁等待和落盘。
func InstallManagedRuntime(ctx context.Context, options ManagedRuntimeInstallOptions) (string, error) {
	installer, err := locateManagedRuntime(options)
	if err != nil {
		return "", err
	}
	return installer.install(ctx)
}

// ErrUnsupportedTarget reports that the runtime lock has no artifact for the target.
var ErrUnsupportedTarget = errors.New("platform is not covered by the SDK runtime lock")

func locateManagedRuntime(options ManagedRuntimeInstallOptions) (managedRuntimeInstaller, error) {
	var table managedRuntimeTable
	if err := json.Unmarshal(managedRuntimeLock, &table); err != nil {
		return managedRuntimeInstaller{}, fmt.Errorf("read Go SDK runtime lock: %w", err)
	}
	artifacts, ok := table.Brands[options.Brand]
	if !ok || table.Version == "" {
		return managedRuntimeInstaller{}, errors.New("Go SDK runtime lock is missing the build's brand or CLI version")
	}
	target := options.Target
	if target == "" {
		target = managedRuntimeHostTarget(artifacts)
	}
	artifact, ok := artifacts[target]
	if !ok {
		if target == "" {
			target = runtime.GOOS + "/" + runtime.GOARCH
		}
		return managedRuntimeInstaller{}, fmt.Errorf("%w: %s %s %s", ErrUnsupportedTarget, options.Brand, table.Version, target)
	}
	cacheDir := options.CacheDir
	if cacheDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return managedRuntimeInstaller{}, fmt.Errorf("locate managed runtime cache: %w", err)
		}
		cacheDir = filepath.Join(home, options.ConfigDirName, "runtimes", "go")
	}
	cacheDir, err := filepath.Abs(cacheDir)
	if err != nil {
		return managedRuntimeInstaller{}, err
	}
	return managedRuntimeInstaller{
		cacheDir:     cacheDir,
		brand:        options.Brand,
		version:      table.Version,
		target:       target,
		artifact:     artifact,
		localArchive: options.LocalArchive,
		offline:      options.Offline || envEnabled("QODER_SKIP_DOWNLOAD"),
		diagnostics:  options.Diagnostics,
	}, nil
}

func envEnabled(name string) bool {
	value := os.Getenv(name)
	return value == "1" || strings.EqualFold(value, "true")
}

func managedRuntimeHostTarget(artifacts map[string]managedRuntimeArtifact) string {
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	target := runtime.GOOS + "-" + arch
	switch runtime.GOOS {
	case "linux":
		switch runtimeLinuxLibc() {
		case "musl":
			return target + "-musl"
		case "glibc":
			if arch == "x64" && !cpu.X86.HasAVX2 {
				return target + "-baseline"
			}
			return target
		default:
			return ""
		}
	case "windows":
		if minimum := artifacts[target].MinWindowsBuild; minimum > 0 && runtimeWindowsBuild() < minimum {
			return target + "-legacy"
		}
	}
	return target
}

func runtimeLinuxLibc() string {
	if data, err := os.ReadFile("/proc/self/maps"); err == nil {
		if libc := detectRuntimeLinuxLibc(string(data)); libc != "" {
			return libc
		}
	}
	// 纯 Go 程序可能是静态链接的。用宿主加载器判断外部 CLI 的 ABI。
	var loaders []string
	for _, pattern := range []string{
		"/lib/ld-musl-*.so.*", "/lib64/ld-linux-*.so.*", "/lib/ld-linux-*.so.*", "/lib/*/ld-linux-*.so.*",
	} {
		found, _ := filepath.Glob(pattern)
		loaders = append(loaders, found...)
	}
	return detectRuntimeLinuxLibc(strings.Join(loaders, "\n"))
}

func detectRuntimeLinuxLibc(evidence string) string {
	musl := strings.Contains(evidence, "ld-musl-") || strings.Contains(evidence, "libc.musl-")
	glibc := strings.Contains(evidence, "ld-linux-")
	if musl == glibc {
		return ""
	}
	if musl {
		return "musl"
	}
	return "glibc"
}

type managedRuntimeReceipt struct {
	ArchiveSHA256    string `json:"archiveSha256"`
	ExecutableSHA256 string `json:"executableSha256"`
}

func (i managedRuntimeInstaller) install(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, managedRuntimeTimeout)
	defer cancel()
	path, err := i.ensureInstalled(ctx)
	if err != nil {
		return "", fmt.Errorf("install managed Qoder CLI %s %s %s: %w", i.brand, i.version, i.target, err)
	}
	return path, nil
}

func (i managedRuntimeInstaller) ensureInstalled(ctx context.Context) (string, error) {
	if err := context.Cause(ctx); err != nil {
		return "", err
	}
	parent := filepath.Join(i.cacheDir, i.brand, i.version, i.target)
	finalDir := filepath.Join(parent, i.artifact.SHA256)
	executable := filepath.Join(finalDir, i.artifact.Executable)
	if i.verified(ctx, finalDir, executable) {
		return executable, nil
	}
	if err := os.MkdirAll(i.cacheDir, 0755); err != nil {
		return "", err
	}
	current := i.cacheDir
	if err := checkRuntimeDirectory(current); err != nil {
		return "", err
	}
	for _, segment := range []string{i.brand, i.version, i.target} {
		current = filepath.Join(current, segment)
		if err := os.Mkdir(current, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if err := checkRuntimeDirectory(current); err != nil {
			return "", err
		}
	}
	lock, err := acquireRuntimeInstallLock(ctx, filepath.Join(parent, i.artifact.SHA256+".lock"))
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if i.verified(ctx, finalDir, executable) {
		return executable, nil
	}
	if i.localArchive == "" && i.offline {
		return "", errors.New("download disabled and no verified runtime in cache; preinstall the runtime or specify the CLI path")
	}
	if i.diagnostics != nil {
		i.diagnostics.Record(fmt.Sprintf("[ManagedRuntime] installing %s CLI %s for %s", i.brand, i.version, i.target), nil)
	}
	installed, err := i.publishRuntime(ctx, parent, finalDir, executable)
	if i.diagnostics != nil {
		i.diagnostics.Record("[ManagedRuntime] installation finished", err)
	}
	return installed, err
}

func checkRuntimeDirectory(directory string) error {
	info, err := os.Lstat(directory)
	if err != nil {
		return err
	}
	if !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("unsafe managed runtime cache directory %q", directory)
	}
	return nil
}

func (i managedRuntimeInstaller) verified(ctx context.Context, directory, executable string) bool {
	for _, dir := range []string{i.cacheDir, filepath.Join(i.cacheDir, i.brand), filepath.Join(i.cacheDir, i.brand, i.version), filepath.Dir(directory), directory} {
		if checkRuntimeDirectory(dir) != nil {
			return false
		}
	}
	receiptPath := filepath.Join(directory, ".installed.json")
	info, err := os.Lstat(receiptPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return false
	}
	data, err := os.ReadFile(receiptPath)
	var receipt managedRuntimeReceipt
	if err != nil || json.Unmarshal(data, &receipt) != nil || receipt.ArchiveSHA256 != i.artifact.SHA256 {
		return false
	}
	info, err = os.Lstat(executable)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxRuntimeBinarySize {
		return false
	}
	if _, err := exec.LookPath(executable); err != nil {
		return false
	}
	file, err := os.Open(executable)
	if err != nil {
		return false
	}
	defer file.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, runtimeContextReader{ctx, io.LimitReader(file, maxRuntimeBinarySize+1)})
	return err == nil && hex.EncodeToString(hash.Sum(nil)) == receipt.ExecutableSHA256
}

func (i managedRuntimeInstaller) publishRuntime(ctx context.Context, parent, finalDir, executable string) (string, error) {
	staging, err := os.MkdirTemp(parent, ".runtime-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	archive, err := os.CreateTemp(staging, "archive-")
	if err != nil {
		return "", err
	}
	defer archive.Close()
	if err := i.copyArchive(ctx, archive); err != nil {
		return "", err
	}
	stagedExecutable := filepath.Join(staging, i.artifact.Executable)
	binaryDigest, err := i.extractExecutable(ctx, archive, stagedExecutable)
	if err != nil {
		return "", err
	}
	if err := archive.Close(); err != nil {
		return "", err
	}
	if err := os.Remove(archive.Name()); err != nil {
		return "", err
	}
	if _, err := exec.LookPath(stagedExecutable); err != nil {
		return "", fmt.Errorf("managed runtime cache cannot execute %q: %w", stagedExecutable, err)
	}
	receipt, err := json.Marshal(managedRuntimeReceipt{ArchiveSHA256: i.artifact.SHA256, ExecutableSHA256: binaryDigest})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(staging, ".installed.json"), receipt, 0644); err != nil {
		return "", err
	}
	if err := os.Chmod(staging, 0755); err != nil {
		return "", err
	}
	if err := context.Cause(ctx); err != nil {
		return "", err
	}
	if _, err := os.Lstat(finalDir); err == nil {
		// 先把旧目录从最终路径移走。崩溃恢复时下一次安装仍能安全重试。
		if err = os.Rename(finalDir, staging+"-stale"); err != nil {
			return "", fmt.Errorf("replace invalid cached runtime: %w", err)
		}
		defer os.RemoveAll(staging + "-stale")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.Rename(staging, finalDir); err != nil {
		return "", err
	}
	return executable, nil
}

func (i managedRuntimeInstaller) copyArchive(ctx context.Context, archive *os.File) error {
	var source io.ReadCloser
	if i.localArchive != "" {
		info, err := os.Stat(i.localArchive)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("local CLI archive must be a regular file")
		}
		file, err := os.Open(i.localArchive)
		if err != nil {
			return err
		}
		source = file
	} else {
		response, err := i.downloadArchive(ctx)
		if err != nil {
			return err
		}
		source = response
	}
	defer source.Close()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(archive, hash), runtimeContextReader{ctx, io.LimitReader(source, maxRuntimeArchiveSize+1)})
	if err != nil {
		return err
	}
	if size > maxRuntimeArchiveSize {
		return errors.New("CLI archive exceeds size limit")
	}
	if hex.EncodeToString(hash.Sum(nil)) != i.artifact.SHA256 {
		return errors.New("CLI archive SHA-256 does not match the SDK runtime lock")
	}
	_, err = archive.Seek(0, io.SeekStart)
	return err
}

func (i managedRuntimeInstaller) downloadArchive(ctx context.Context) (io.ReadCloser, error) {
	archiveURL := i.artifact.URL
	if mirror := os.Getenv("QODER_CLI_MIRROR"); mirror != "" {
		base, err := url.Parse(mirror)
		if err != nil || !validRuntimeURL(base) {
			return nil, errors.New("QODER_CLI_MIRROR must be an HTTPS base URL")
		}
		if !strings.HasSuffix(strings.TrimRight(base.Path, "/"), "/releases") {
			base = base.JoinPath("releases")
		}
		archiveURL = base.JoinPath(i.version, path.Base(i.artifact.URL)).String()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archiveURL, nil)
	if err != nil || !validRuntimeURL(req.URL) {
		return nil, errors.New("invalid managed runtime download URL")
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !validRuntimeURL(req.URL) {
			return errors.New("invalid CLI download redirect")
		}
		return nil
	}}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("download CLI archive: %s", response.Status)
	}
	return response.Body, nil
}

func validRuntimeURL(u *url.URL) bool {
	return u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (i managedRuntimeInstaller) extractExecutable(ctx context.Context, archive *os.File, destination string) (string, error) {
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if err != nil {
		return "", err
	}
	defer output.Close()
	hash := sha256.New()
	copyBinary := func(source io.Reader) error {
		size, err := io.Copy(io.MultiWriter(output, hash), runtimeContextReader{ctx, io.LimitReader(source, maxRuntimeBinarySize+1)})
		if err == nil && (size == 0 || size > maxRuntimeBinarySize) {
			err = errors.New("invalid CLI executable size in archive")
		}
		return err
	}
	if strings.HasSuffix(i.artifact.URL, ".zip") {
		err = extractRuntimeZip(archive, i.artifact.Executable, copyBinary)
	} else {
		err = extractRuntimeTar(ctx, archive, i.artifact.Executable, copyBinary)
	}
	if err != nil {
		return "", err
	}
	if err := output.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func extractRuntimeZip(archive *os.File, name string, copyBinary func(io.Reader) error) error {
	info, err := archive.Stat()
	if err != nil {
		return err
	}
	reader, err := zip.NewReader(archive, info.Size())
	if err != nil {
		return err
	}
	var binary *zip.File
	for _, entry := range reader.File {
		if entry.Mode().IsRegular() && path.Base(entry.Name) == name {
			if binary != nil {
				return errors.New("ambiguous CLI executable in ZIP archive")
			}
			binary = entry
		}
	}
	if binary == nil {
		return fmt.Errorf("ZIP archive does not contain %s", name)
	}
	file, err := binary.Open()
	if err != nil {
		return err
	}
	defer file.Close()
	return copyBinary(file)
}

func extractRuntimeTar(ctx context.Context, archive io.Reader, name string, copyBinary func(io.Reader) error) error {
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer gz.Close()
	limited := &io.LimitedReader{R: runtimeContextReader{ctx, gz}, N: 2 * maxRuntimeBinarySize}
	reader := tar.NewReader(limited)
	found := false
	for {
		entry, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if entry.FileInfo().Mode().IsRegular() && path.Base(entry.Name) == name {
			if found {
				return errors.New("ambiguous CLI executable in tar archive")
			}
			if err := copyBinary(reader); err != nil {
				return err
			}
			found = true
		}
	}
	if limited.N == 0 {
		return errors.New("expanded CLI archive exceeds size limit")
	}
	if !found {
		return fmt.Errorf("tar archive does not contain %s", name)
	}
	return nil
}

type runtimeContextReader struct {
	ctx context.Context
	io.Reader
}

func (r runtimeContextReader) Read(data []byte) (int, error) {
	if err := context.Cause(r.ctx); err != nil {
		return 0, err
	}
	return r.Reader.Read(data)
}

func acquireRuntimeInstallLock(ctx context.Context, path string) (*os.File, error) {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid runtime install lock %q", path)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0666)
	if err != nil {
		return nil, err
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err = context.Cause(ctx); err != nil {
			break
		}
		var locked bool
		locked, err = tryRuntimeInstallLock(file)
		if locked {
			return file, nil
		}
		if err != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	file.Close()
	return nil, fmt.Errorf("acquire runtime install lock: %w", err)
}
