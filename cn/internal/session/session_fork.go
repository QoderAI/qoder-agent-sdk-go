package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type forkSource struct {
	transcript          []*transcriptEntry
	contentReplacements []json.RawMessage
	relocatedCWD        string
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-fork.ts  findSessionFile
// -------------------------------------------------------------------------
// 使用 session_import.go 中等价的源文件查找和路径规范化。分叉只使用返回的文件路径。
func findSessionFile(sessionID string, dir *string) (string, error) {
	resolved, err := resolveSessionFile(sessionID, dir)
	if err != nil || resolved == nil {
		return "", err
	}
	return resolved.filePath, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-fork.ts  TRANSCRIPT_TYPES, collectForkSource
// -------------------------------------------------------------------------
// 转录记录的类型集合与 session_manager.go 相同，直接共用该集合。
func collectForkSource(entries []map[string]json.RawMessage, sourceSessionID string) forkSource {
	var source forkSource
	for _, entry := range entries {
		if stringValue(entry["sessionId"]) != sourceSessionID {
			continue
		}
		switch stringValue(entry["type"]) {
		case "content-replacement":
			var replacements []json.RawMessage
			if json.Unmarshal(entry["replacements"], &replacements) == nil {
				source.contentReplacements = append(source.contentReplacements, replacements...)
			}
		case "relocated":
			if value := stringField(entry["relocatedCwd"]); value != nil {
				source.relocatedCWD = *value
			}
		}
	}
	for _, entry := range buildSessionTranscriptChain(entries, sourceSessionID, types.SessionMessageViewHistorical) {
		if _, ok := transcriptEntryTypes[entry.entryType]; ok {
			source.transcript = append(source.transcript, entry)
		}
	}
	return source
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-fork.ts  parseForkSource
// -------------------------------------------------------------------------
// 共用 transcript 的逐行解析，并返回原始条目给标题推导，避免重复解码。
// ctx 约束本次解析工作。
func parseForkSource(ctx context.Context, content []byte, sourceSessionID string) (forkSource, []map[string]json.RawMessage, error) {
	var entries []map[string]json.RawMessage
	err := parseTranscriptBuffer(ctx, content, func(entry any) {
		if record, ok := entry.(map[string]json.RawMessage); ok {
			entries = append(entries, record)
		}
	})
	if err != nil {
		return forkSource{}, nil, err
	}
	return collectForkSource(entries, sourceSessionID), entries, nil
}

func firstPrompt(entries []map[string]json.RawMessage) *string {
	for _, entry := range entries {
		if stringValue(entry["type"]) != "user" || isTrue(entry["isMeta"]) || isTrue(entry["isCompactSummary"]) {
			continue
		}
		content := isRecord(entry["message"])["content"]
		if text := stringField(content); text != nil {
			if stripped := strings.Trim(*text, utils.ECMAScriptWhitespace); stripped != "" {
				return &stripped
			}
			continue
		}
		var blocks []json.RawMessage
		if json.Unmarshal(content, &blocks) != nil {
			continue
		}
		var segments []string
		hasToolResult := false
		for _, value := range blocks {
			block := isRecord(value)
			switch stringValue(block["type"]) {
			case "tool_result":
				hasToolResult = true
			case "text":
				if text := stringField(block["text"]); text != nil {
					segments = append(segments, *text)
				}
			}
		}
		if !hasToolResult {
			if text := strings.Trim(strings.Join(segments, "\n"), utils.ECMAScriptWhitespace); text != "" {
				return &text
			}
		}
	}
	return nil
}

func deriveTitle(entries []map[string]json.RawMessage) *string {
	var customTitle, aiTitle *string
	for _, entry := range entries {
		if title := stringField(entry["customTitle"]); title != nil && *title != "" {
			customTitle = title
		}
		if title := stringField(entry["aiTitle"]); title != nil && *title != "" {
			aiTitle = title
		}
	}
	if customTitle != nil {
		return customTitle
	}
	if aiTitle != nil {
		return aiTitle
	}
	return firstPrompt(entries)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-fork.ts  buildForkEntries
// -------------------------------------------------------------------------
// 结构化记录保留固定字段和未知字段，结果与待写入记录用独立返回值传递。
func buildForkEntries(
	source forkSource,
	sourceSessionID string,
	options *types.ForkSessionOptions[SessionStore],
	sourceEntries []map[string]json.RawMessage,
) (types.ForkSessionResult, []SessionStoreEntry, error) {
	transcript := make([]*transcriptEntry, 0, len(source.transcript))
	for _, entry := range source.transcript {
		if !entry.isSidechain {
			transcript = append(transcript, entry)
		}
	}
	if len(transcript) == 0 {
		return types.ForkSessionResult{}, nil, fmt.Errorf("Session %s has no messages to fork", sourceSessionID)
	}
	if options.UpToMessageID != nil && *options.UpToMessageID != "" {
		cutoff := slices.IndexFunc(transcript, func(entry *transcriptEntry) bool {
			return entry.uuid == *options.UpToMessageID
		})
		if cutoff < 0 {
			return types.ForkSessionResult{}, nil, fmt.Errorf("Message %s not found in session %s", *options.UpToMessageID, sourceSessionID)
		}
		transcript = transcript[:cutoff+1]
	}
	uuidMap := make(map[string]string, len(transcript))
	byUUID := make(map[string]*transcriptEntry, len(transcript))
	writable := make([]*transcriptEntry, 0, len(transcript))
	for _, entry := range transcript {
		uuidMap[entry.uuid] = uuid.NewString()
		byUUID[entry.uuid] = entry
		if entry.entryType != "progress" {
			writable = append(writable, entry)
		}
	}
	if len(writable) == 0 {
		return types.ForkSessionResult{}, nil, fmt.Errorf("Session %s has no messages to fork", sourceSessionID)
	}
	sessionID := uuid.NewString()
	now := formatISOString(time.Now())
	entries := make([]SessionStoreEntry, 0, len(writable)+3)
	for i, original := range writable {
		record := original.transcriptRecord()
		parentUUID := json.RawMessage("null")
		sourceParent := original.parentUUID
		for explored := 0; sourceParent != "" && explored < len(transcript); explored++ {
			parent := byUUID[sourceParent]
			if parent == nil {
				break
			}
			if parent.entryType != "progress" {
				if mapped, ok := uuidMap[sourceParent]; ok {
					parentUUID = marshalTranscriptString(mapped)
				}
				break
			}
			sourceParent = parent.parentUUID
		}
		logicalParentUUID := record["logicalParentUuid"]
		if source := stringField(logicalParentUUID); source != nil {
			if mapped, ok := uuidMap[*source]; ok {
				logicalParentUUID = marshalTranscriptString(mapped)
			} else {
				logicalParentUUID = nil
			}
		}
		if logicalParentUUID == nil {
			logicalParentUUID = json.RawMessage("null")
		}
		if original.entryType == "system" && original.subtype == "model_refusal_fallback" {
			record["neutralizedByFork"] = json.RawMessage("true")
		}
		record["parentUuid"] = parentUUID
		record["logicalParentUuid"] = logicalParentUUID
		record["sessionId"] = marshalTranscriptString(sessionID)
		record["isSidechain"] = json.RawMessage("false")
		record["forkedFrom"], _ = json.Marshal(struct {
			SessionID   string `json:"sessionId"`
			MessageUUID string `json:"messageUuid"`
		}{sourceSessionID, original.uuid})
		timestamp := stringField(record["timestamp"])
		if i == len(writable)-1 || timestamp == nil {
			timestamp = &now
		}
		mapped := uuidMap[original.uuid]
		for _, field := range []string{"type", "uuid", "timestamp", "teamName", "agentName", "sessionKind", "slug", "sourceToolAssistantUUID"} {
			delete(record, field)
		}
		entries = append(entries, SessionStoreEntry{
			Type:      original.entryType,
			UUID:      &mapped,
			Timestamp: timestamp,
			Extra:     record,
		})
	}

	if len(source.contentReplacements) > 0 {
		var replacements []map[string]json.RawMessage
		for _, item := range source.contentReplacements {
			replacement := isRecord(item)
			messageUUID := stringField(replacement["messageUuid"])
			if messageUUID == nil {
				continue
			}
			if forkedUUID, ok := uuidMap[*messageUUID]; ok {
				replacement["messageUuid"] = marshalTranscriptString(forkedUUID)
				replacements = append(replacements, replacement)
			}
		}
		if len(replacements) > 0 {
			raw, err := json.Marshal(replacements)
			if err != nil {
				return types.ForkSessionResult{}, nil, err
			}
			replacementUUID := uuid.NewString()
			entries = append(entries, SessionStoreEntry{
				Type:      "content-replacement",
				UUID:      &replacementUUID,
				Timestamp: &now,
				Extra:     map[string]json.RawMessage{"sessionId": marshalTranscriptString(sessionID), "replacements": raw},
			})
		}
	}
	if source.relocatedCWD != "" {
		entries = append(entries, SessionStoreEntry{
			Type: "relocated",
			Extra: map[string]json.RawMessage{
				"sessionId": marshalTranscriptString(sessionID), "relocatedCwd": marshalTranscriptString(source.relocatedCWD),
			},
		})
	}
	title := strings.Trim(stringOptionValue(options.Title), utils.ECMAScriptWhitespace)
	if title == "" {
		title = "Forked session"
		if derived := deriveTitle(sourceEntries); derived != nil {
			title = *derived
		}
		title += " (fork)"
	}
	titleUUID := uuid.NewString()
	entries = append(entries, SessionStoreEntry{
		Type:      "custom-title",
		UUID:      &titleUUID,
		Timestamp: &now,
		Extra:     map[string]json.RawMessage{"sessionId": marshalTranscriptString(sessionID), "customTitle": marshalTranscriptString(title)},
	})
	return types.ForkSessionResult{SessionID: sessionID}, entries, nil
}

// ForkSession 从源记录创建独立会话并重新分配消息 ID。源会话缺失或 ID 无效时返回错误。
// ctx 约束本次分支任务及下游存储请求。
// -------------------------------------------------------------------------
// TS 适配层: src/session/session-fork.ts  SESSION_ID_RE, canonicalizeDirectory, forkSession
// -------------------------------------------------------------------------
// UUID 正则和目录规范化共用 session_materializer.go 的实现。ctx 约束本次分叉及其存储请求。
func ForkSession(ctx context.Context, sessionID string, options *types.ForkSessionOptions[SessionStore]) (types.ForkSessionResult, error) {
	if !sessionIDRE.MatchString(sessionID) {
		return types.ForkSessionResult{}, fmt.Errorf("Invalid sessionId: %s", sessionID)
	}
	if options == nil {
		options = &types.ForkSessionOptions[SessionStore]{}
	}
	if value := options.UpToMessageID; value != nil && *value != "" && !sessionIDRE.MatchString(*value) {
		return types.ForkSessionResult{}, fmt.Errorf("Invalid upToMessageId: %s", *value)
	}
	if err := context.Cause(ctx); err != nil {
		return types.ForkSessionResult{}, err
	}
	if options.SessionStore != nil {
		dir := "."
		if options.Dir != nil {
			dir = *options.Dir
		}
		canonical, err := canonicalizeDirectory(dir)
		if err != nil {
			return types.ForkSessionResult{}, err
		}
		projectKey := SanitizePath(canonical)
		sourceEntries, err := options.SessionStore.Load(ctx, SessionKey{ProjectKey: projectKey, SessionID: sessionID})
		if err != nil {
			return types.ForkSessionResult{}, err
		}
		if len(sourceEntries) == 0 {
			return types.ForkSessionResult{}, fmt.Errorf("Session %s not found", sessionID)
		}
		records := make([]map[string]json.RawMessage, 0, len(sourceEntries))
		for _, source := range sourceEntries {
			records = append(records, sessionStoreRecord(source))
		}
		forked, entries, err := buildForkEntries(collectForkSource(records, sessionID), sessionID, options, records)
		if err != nil {
			return types.ForkSessionResult{}, err
		}
		if err := context.Cause(ctx); err != nil {
			return types.ForkSessionResult{}, err
		}
		if err := options.SessionStore.Append(ctx, SessionKey{ProjectKey: projectKey, SessionID: forked.SessionID}, entries); err != nil {
			return types.ForkSessionResult{}, err
		}
		return forked, nil
	}

	sourceFile, err := findSessionFile(sessionID, options.Dir)
	if err != nil {
		return types.ForkSessionResult{}, err
	}
	if sourceFile == "" {
		return types.ForkSessionResult{}, fmt.Errorf("Session %s not found", sessionID)
	}
	content, err := os.ReadFile(sourceFile)
	if err != nil {
		return types.ForkSessionResult{}, err
	}
	source, records, err := parseForkSource(ctx, content, sessionID)
	if err != nil {
		return types.ForkSessionResult{}, err
	}
	forked, entries, err := buildForkEntries(source, sessionID, options, records)
	if err != nil {
		return types.ForkSessionResult{}, err
	}
	if err := writeForkEntries(ctx, filepath.Join(filepath.Dir(sourceFile), forked.SessionID+".jsonl"), entries); err != nil {
		return types.ForkSessionResult{}, err
	}
	return forked, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-fork.ts  forkSession
// -------------------------------------------------------------------------
// 先编码完整文件内容，再用 O_EXCL 创建目标。写入失败时清除本次创建的部分文件。
func writeForkEntries(ctx context.Context, path string, entries []SessionStoreEntry) error {
	var content bytes.Buffer
	encode := json.NewEncoder(&content)
	for _, entry := range entries {
		if err := encode.Encode(entry); err != nil {
			return err
		}
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := content.WriteTo(file)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
