package session

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

const defaultBatchSize = 500

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-import.ts  MAX_BATCH_BYTES
// -------------------------------------------------------------------------
// 加入 Import 区分同一个 Go 包里的导入上限和镜像上限。
const maxImportBatchBytes = 1024 * 1024

type ImportSessionToStoreOptions struct {
	Dir              *string // Dir 将源记录查找限制在指定工作目录。
	IncludeSubagents *bool   // IncludeSubagents 缺省为 true，包含子代理记录和可读的 sidecar 元数据。
	BatchSize        *int    // BatchSize 是每批最多记录数。缺省或小于等于零时为 500。累计达到 1 MiB 时也提交批次。
}

type resolvedSessionFile struct {
	filePath   string
	projectKey string
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-import.ts  canonicalizeDirectory, resolveSessionFile
// -------------------------------------------------------------------------
// 源文件查找共用 session_materializer.go 的路径规范化，将无法解析当前工作目录的错误交给调用方。
func resolveSessionFile(sessionID string, dir *string) (*resolvedSessionFile, error) {
	projectsDir := GetTranscriptProjectsDir()
	if dir != nil && *dir != "" {
		canonical, err := canonicalizeDirectory(*dir)
		if err != nil {
			return nil, err
		}
		projectKey := SanitizePath(canonical)
		filePath := filepath.Join(projectsDir, projectKey, sessionID+".jsonl")
		if info, err := os.Stat(filePath); err == nil && info.Size() > 0 {
			return &resolvedSessionFile{filePath, projectKey}, nil
		}
		return nil, nil
	}

	projects, err := os.ReadDir(projectsDir)
	if err != nil {
		return nil, nil
	}
	for _, project := range projects {
		if !project.IsDir() && project.Type()&os.ModeSymlink == 0 {
			continue
		}
		filePath := filepath.Join(projectsDir, project.Name(), sessionID+".jsonl")
		if info, err := os.Stat(filePath); err == nil && info.Size() > 0 {
			return &resolvedSessionFile{filePath, project.Name()}, nil
		}
	}
	return nil, nil
}

func collectJSONLFiles(directory string) []string {
	collator := collate.New(language.Und)
	var files []string
	var visit func(string)
	visit = func(current string) {
		entries, err := os.ReadDir(current)
		if err != nil {
			return
		}
		slices.SortStableFunc(entries, func(a, b os.DirEntry) int {
			return collator.CompareString(a.Name(), b.Name())
		})
		for _, entry := range entries {
			entryPath := filepath.Join(current, entry.Name())
			if entry.IsDir() {
				visit(entryPath)
			} else if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".jsonl") {
				files = append(files, entryPath)
			}
		}
	}
	visit(directory)
	return files
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-import.ts  appendJsonlFile
// -------------------------------------------------------------------------
// Reader 按行流式读取，兼容 CRLF、CR 与末行没有换行的记录，且不设 Scanner 单条大小上限。
// ctx 约束本次导入和下游 append。整批已提交后才继续从文件读取。
func appendJSONLFile(ctx context.Context, filePath string, key SessionKey, store SessionStore, batchSize int) error {
	input, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer input.Close()
	lines := bufio.NewReader(input)
	var entries []SessionStoreEntry
	bytes := 0
	for {
		segment, readErr := lines.ReadString('\n')
		for _, line := range strings.Split(strings.TrimSuffix(segment, "\n"), "\r") {
			if err := context.Cause(ctx); err != nil {
				return err
			}
			if strings.Trim(line, utils.ECMAScriptWhitespace) == "" {
				continue
			}
			raw := decodeTranscriptUTF8([]byte(line))
			trimmed := strings.TrimLeft(line, " \t")
			if trimmed[0] != '{' && json.Valid(raw) {
				fmt.Fprintf(os.Stderr, "importSessionToStore: skipping non-object line in %s\n", filePath)
				continue
			}
			var entry SessionStoreEntry
			if err := json.Unmarshal(raw, &entry); err != nil {
				fmt.Fprintf(os.Stderr, "importSessionToStore: skipping unparseable line in %s: %v\n", filePath, err)
				continue
			}
			entries = append(entries, entry)
			bytes += len(raw)
			if len(entries) >= batchSize || bytes >= maxImportBatchBytes {
				if err := store.Append(ctx, key, entries); err != nil {
					return err
				}
				entries = nil
				bytes = 0
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if len(entries) > 0 {
		return store.Append(ctx, key, entries)
	}
	return nil
}

// ImportSessionToStore 将本地会话及子代理记录分批追加到宿主存储。
// 会话 ID 无效或找不到源记录时返回错误。ctx 约束本次导入任务及下游存储请求。
// -------------------------------------------------------------------------
// TS 适配层: src/session/session-import.ts  SESSION_ID_RE, importSessionToStore
// -------------------------------------------------------------------------
// 沿用 session_materializer.go 的 UUID 正则。
// Go 通过指针表示缺省选项。可读的 sidecar 新增 agent_metadata 记录。
func ImportSessionToStore(ctx context.Context, sessionID string, store SessionStore, options *ImportSessionToStoreOptions) error {
	if !sessionIDRE.MatchString(sessionID) {
		return fmt.Errorf("Invalid sessionId: %s", sessionID)
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if store == nil {
		return errors.New("SessionStore is required to import a session")
	}
	if options == nil {
		options = &ImportSessionToStoreOptions{}
	}
	resolved, err := resolveSessionFile(sessionID, options.Dir)
	if err != nil {
		return err
	}
	if resolved == nil {
		return fmt.Errorf("Session %s not found", sessionID)
	}
	batchSize := defaultBatchSize
	if options.BatchSize != nil && *options.BatchSize > 0 {
		batchSize = *options.BatchSize
	}
	key := SessionKey{ProjectKey: resolved.projectKey, SessionID: sessionID}
	if err := appendJSONLFile(ctx, resolved.filePath, key, store, batchSize); err != nil {
		return err
	}
	if options.IncludeSubagents != nil && !*options.IncludeSubagents {
		return nil
	}
	sessionDirectory := strings.TrimSuffix(resolved.filePath, ".jsonl")
	for _, filePath := range collectJSONLFiles(filepath.Join(sessionDirectory, "subagents")) {
		relative, err := filepath.Rel(sessionDirectory, filePath)
		if err != nil {
			return err
		}
		subpath := strings.TrimSuffix(filepath.ToSlash(relative), ".jsonl")
		subkey := key
		subkey.Subpath = &subpath
		if err := appendJSONLFile(ctx, filePath, subkey, store, batchSize); err != nil {
			return err
		}
		metadataPath := strings.TrimSuffix(filePath, ".jsonl") + ".meta.json"
		err = appendAgentMetadata(ctx, metadataPath, subkey, store)
		if canceled := context.Cause(ctx); canceled != nil {
			return canceled
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "importSessionToStore: skipping unreadable sidecar %s: %v\n", metadataPath, err)
		}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-import.ts  importSessionToStore
// -------------------------------------------------------------------------
// 将单个 sidecar 的读取、解码和追加提取到一个错误处理边界，保留外层继续导入的行为。
func appendAgentMetadata(ctx context.Context, filePath string, key SessionKey, store SessionStore) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	data = decodeTranscriptUTF8(data)
	var entry SessionStoreEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return err
	}
	// UnmarshalJSON 先解码到零值，检查原字段以区分缺省和显式空字符串。
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(data, &metadata); err != nil {
		return err
	}
	if _, ok := metadata["type"]; !ok {
		entry.Type = "agent_metadata"
	}
	return store.Append(ctx, key, []SessionStoreEntry{entry})
}
