package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-materializer.ts  SESSION_ID_RE
// -------------------------------------------------------------------------
// 正则由 session 包内采用相同 UUID 格式的入口共用。各调用点负责报告自己的错误。
var sessionIDRE = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

const defaultLoadTimeoutMs = 60_000.0

// MaterializedSession 持有从宿主存储恢复的私有 CLI 配置目录。
// -------------------------------------------------------------------------
// TS 适配层: src/session/session-materializer.ts  MaterializedSession
// -------------------------------------------------------------------------
// ID 采用 Go 缩写，cleanup 由方法使用同一个 ConfigDir。
type MaterializedSession struct {
	ConfigDir  string
	ProjectKey string
	SessionID  string
}

func (s *MaterializedSession) Cleanup() error {
	return os.RemoveAll(s.ConfigDir)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-materializer.ts  materializeSessionFromStore
// -------------------------------------------------------------------------
// 具名选项保留 TS 匿名对象的字段。
type MaterializeSessionOptions struct {
	Store         SessionStore
	CWD           *string
	Resume        *string
	Continue      *bool
	LoadTimeoutMs *float64
	Env           map[string]*string
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-materializer.ts  materializeSessionFromStore
// -------------------------------------------------------------------------
// ctx 约束本次恢复以及向下游传递的存储请求。
func MaterializeSessionFromStore(ctx context.Context, options MaterializeSessionOptions) (_ *MaterializedSession, err error) {
	if options.Resume == nil && (options.Continue == nil || !*options.Continue) {
		return nil, nil
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if options.Store == nil {
		return nil, errors.New("SessionStore is required to materialize a session")
	}
	cwd := "."
	if options.CWD != nil {
		cwd = *options.CWD
	}
	canonical, err := canonicalizeDirectory(cwd)
	if err != nil {
		return nil, err
	}
	projectKey := SanitizePath(canonical)
	timeoutMs := defaultLoadTimeoutMs
	if options.LoadTimeoutMs != nil {
		timeoutMs = *options.LoadTimeoutMs
	}
	sessionID := ""
	if options.Resume != nil {
		sessionID = *options.Resume
	} else {
		sessionID, err = resolveContinueSession(ctx, options.Store, projectKey, timeoutMs)
		if err != nil {
			return nil, err
		}
	}
	if !sessionIDRE.MatchString(sessionID) {
		return nil, nil
	}
	mainKey := SessionMainKey{ProjectKey: projectKey, SessionID: sessionID}
	key := SessionKey{ProjectKey: projectKey, SessionID: sessionID}
	mainEntries, err := loadOptional(ctx, options.Store, key, timeoutMs)
	if err != nil || len(mainEntries) == 0 {
		return nil, err
	}
	var subkeys []string
	if lister, ok := options.Store.(SessionStoreSubkeyLister); ok {
		subkeys, err = withLoadTimeout(ctx, func(ctx context.Context) ([]string, error) {
			return lister.ListSubkeys(ctx, mainKey)
		}, timeoutMs, "listSubkeys")
		if err != nil {
			return nil, err
		}
	}
	type storedSubkey struct {
		subpath string
		entries []SessionStoreEntry
	}
	subkeyEntries := make([]storedSubkey, 0, len(subkeys))
	for _, subpath := range subkeys {
		if !isSafeSubpath(subpath) {
			fmt.Fprintf(os.Stderr, "[SessionStore] skipping unsafe subpath from listSubkeys: %s\n", subpath)
			continue
		}
		subkey := key
		subkey.Subpath = &subpath
		entries, err := loadOptional(ctx, options.Store, subkey, timeoutMs)
		if err != nil {
			return nil, err
		}
		if len(entries) > 0 {
			subkeyEntries = append(subkeyEntries, storedSubkey{subpath, entries})
		}
	}

	configDir, err := os.MkdirTemp("", "qoder-session-store-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			if cleanupErr := os.RemoveAll(configDir); cleanupErr != nil {
				err = errors.Join(err, cleanupErr)
			}
		}
	}()
	if err := os.Chmod(configDir, 0o700); err != nil {
		return nil, err
	}
	// Worker 可能报告系统规范路径，镜像的包含检查使用同一个目录身份。
	absolute, err := filepath.Abs(configDir)
	if err != nil {
		return nil, err
	}
	canonicalRoot, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, err
	}
	configDir = canonicalRoot
	sourceConfigDir, err := resolveSourceConfigDir(options.Env)
	if err != nil {
		return nil, err
	}
	if err := copyRuntimeAuthState(sourceConfigDir, configDir); err != nil {
		return nil, err
	}
	projectDir := filepath.Join(configDir, "projects", projectKey)
	sessionDir := filepath.Join(projectDir, sessionID)
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		return nil, err
	}
	if err := writeEntries(filepath.Join(projectDir, sessionID+".jsonl"), mainEntries); err != nil {
		return nil, err
	}
	for _, subkey := range subkeyEntries {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		destination, err := safeSubpath(sessionDir, subkey.subpath+".jsonl")
		if err != nil {
			return nil, err
		}
		var metadata *SessionStoreEntry
		transcriptEntries := make([]SessionStoreEntry, 0, len(subkey.entries))
		for i, entry := range subkey.entries {
			if entry.Type == "agent_metadata" {
				metadata = &subkey.entries[i]
			} else {
				transcriptEntries = append(transcriptEntries, entry)
			}
		}
		if len(transcriptEntries) > 0 {
			if err := writeEntries(destination, transcriptEntries); err != nil {
				return nil, err
			}
		}
		if metadata != nil {
			last, err := json.Marshal(metadata)
			if err != nil {
				return nil, err
			}
			var values map[string]json.RawMessage
			if err := json.Unmarshal(last, &values); err != nil {
				return nil, err
			}
			delete(values, "type")
			content, err := json.Marshal(values)
			if err != nil {
				return nil, err
			}
			if err := writePrivateFile(strings.TrimSuffix(destination, ".jsonl")+".meta.json", content); err != nil {
				return nil, err
			}
		}
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	return &MaterializedSession{
		ConfigDir:  configDir,
		ProjectKey: projectKey,
		SessionID:  sessionID,
	}, nil
}

func resolveSourceConfigDir(env map[string]*string) (string, error) {
	if value := env[ENV_CONFIG_DIR]; value != nil {
		return filepath.Abs(*value)
	}
	if value, ok := os.LookupEnv(ENV_CONFIG_DIR); ok {
		return filepath.Abs(value)
	}
	if value := env[ENV_HOME]; value != nil {
		return filepath.Abs(filepath.Join(*value, BRAND_CONFIG_DIR_INTERNAL))
	}
	if value, ok := os.LookupEnv(ENV_HOME); ok {
		return filepath.Abs(filepath.Join(value, BRAND_CONFIG_DIR_INTERNAL))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(home, BRAND_CONFIG_DIR_INTERNAL))
}

func copyRuntimeAuthState(sourceConfigDir, destinationConfigDir string) error {
	for _, path := range []string{".auth", "oauth_creds.json"} {
		source := filepath.Join(sourceConfigDir, path)
		if _, err := os.Stat(source); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if err := copyAuthPath(source, filepath.Join(destinationConfigDir, path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-materializer.ts  copyRuntimeAuthState
// -------------------------------------------------------------------------
// Go 标准库无 fs.cp，逐层复制目录和文件。相对符号链接按源目录解析，
// Chtimes 保留修改时间，并在缺少可移植访问时间的系统上沿用该时间。
func copyAuthPath(source, destination string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(source)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(source), target)
		}
		return os.Symlink(target, destination)
	case info.IsDir():
		if err := os.Mkdir(destination, 0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if err := copyAuthPath(filepath.Join(source, name), filepath.Join(destination, name)); err != nil {
				return err
			}
		}
		return os.Chmod(destination, info.Mode().Perm())
	case info.Mode().IsRegular():
		src, err := os.Open(source)
		if err != nil {
			return err
		}
		defer src.Close()
		dst, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(dst, src)
		if err := errors.Join(copyErr, dst.Close()); err != nil {
			return err
		}
		if err := os.Chtimes(destination, info.ModTime(), info.ModTime()); err != nil {
			return err
		}
		return os.Chmod(destination, info.Mode().Perm())
	default:
		return fmt.Errorf("cannot copy non-regular runtime authentication file %s", source)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-materializer.ts  canonicalizeDirectory
// -------------------------------------------------------------------------
// 调用方负责提供缺省工作目录。文件系统规范化由同包的导入、恢复和分叉共用。
func canonicalizeDirectory(dir string) (string, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved, nil
	}
	return absolute, nil
}

func resolveContinueSession(ctx context.Context, store SessionStore, projectKey string, timeoutMs float64) (string, error) {
	lister, ok := store.(SessionStoreLister)
	if !ok {
		return "", errors.New("sessionStore.listSessions() is required when options.continue is true")
	}
	sessions, err := withLoadTimeout(ctx, func(ctx context.Context) ([]SessionStoreSession, error) {
		return lister.ListSessions(ctx, projectKey)
	}, timeoutMs, "listSessions")
	if err != nil || len(sessions) == 0 {
		return "", err
	}
	newest := sessions[0]
	for _, candidate := range sessions[1:] {
		if candidate.Mtime > newest.Mtime {
			newest = candidate
		}
	}
	return newest.SessionID, nil
}

func loadOptional(ctx context.Context, store SessionStore, key SessionKey, timeoutMs float64) ([]SessionStoreEntry, error) {
	entries, err := withLoadTimeout(ctx, func(ctx context.Context) ([]SessionStoreEntry, error) {
		return store.Load(ctx, key)
	}, timeoutMs, "load")
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	validated := make([]SessionStoreEntry, len(entries))
	for i, entry := range entries {
		validated[i], err = validateEntry(entry, i)
		if err != nil {
			return nil, err
		}
	}
	return validated, nil
}

func validateEntry(entry SessionStoreEntry, index int) (SessionStoreEntry, error) {
	data, err := json.Marshal(entry)
	if err != nil {
		return SessionStoreEntry{}, fmt.Errorf("SessionStore entry %d is not JSON-safe: %w", index, err)
	}
	var snapshot SessionStoreEntry
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return SessionStoreEntry{}, fmt.Errorf("SessionStore entry %d is not JSON-safe: %w", index, err)
	}
	return snapshot, nil
}

func isSafeSubpath(subpath string) bool {
	if subpath == "" || strings.ContainsAny(subpath, "\x00\\") ||
		strings.HasPrefix(subpath, "/") || driveLetterRE.MatchString(subpath) ||
		!filepath.IsLocal(filepath.FromSlash(subpath)) {
		return false
	}
	for _, segment := range strings.Split(subpath, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
		// Windows 可能把尾随点或空格的组成部分解析为特殊目录。
		if runtime.GOOS == "windows" && strings.TrimRight(segment, " .") == "" {
			return false
		}
	}
	return true
}

var driveLetterRE = regexp.MustCompile(`(?i)^[a-z]:`)

func safeSubpath(sessionDir, subpath string) (string, error) {
	destination := filepath.Join(sessionDir, filepath.FromSlash(subpath))
	fromSession, err := filepath.Rel(sessionDir, destination)
	if err != nil || fromSession == "." || !filepath.IsLocal(fromSession) {
		return "", fmt.Errorf("SessionStore subpath escapes the session: %s", subpath)
	}
	return destination, nil
}

func writeEntries(filePath string, entries []SessionStoreEntry) error {
	var content bytes.Buffer
	encode := json.NewEncoder(&content)
	for _, entry := range entries {
		if err := encode.Encode(entry); err != nil {
			return err
		}
	}
	return writePrivateFile(filePath, content.Bytes())
}

func writePrivateFile(filePath string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(filePath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filePath, content, 0o600); err != nil {
		return err
	}
	return os.Chmod(filePath, 0o600)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-materializer.ts  withLoadTimeout
// -------------------------------------------------------------------------
// 外层超时结束等待。宿主存储调用仍由任务 context 管理，也不会自动重试。
func withLoadTimeout[T any](ctx context.Context, operation func(context.Context) (T, error), timeoutMs float64, operationName string) (T, error) {
	var zero T
	if err := context.Cause(ctx); err != nil {
		return zero, err
	}
	future := utils.StartFuture(ctx, func(ctx context.Context) (value T, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf("SessionStore %s: %v", operationName, recovered)
			}
		}()
		return operation(ctx)
	})
	return utils.AwaitWithTimeout(ctx, future, utils.TimerDelayMillis(timeoutMs),
		fmt.Errorf("SessionStore %s timed out after %gms", operationName, timeoutMs))
}
