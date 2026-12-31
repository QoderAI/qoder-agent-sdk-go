package session

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

var transcriptEntryTypes = map[string]struct{}{
	"user":       {},
	"assistant":  {},
	"system":     {},
	"progress":   {},
	"attachment": {},
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  TranscriptEntry
// -------------------------------------------------------------------------
// type 在 Go 中是关键字，读取为 entryType。sessionId 和 session_id 合并为 sessionID。
// 原始对象单独保存，供投影和分叉写回。JSON 字符串指针区分空字符串和 null/缺省，
// 父链接只在存在非空 UUID 时参与回溯。
type transcriptEntry struct {
	entryType          string
	uuid               string
	sessionID          *string
	parentUUID         string
	logicalParentUUID  *string
	isSidechain        bool
	isMeta             bool
	isCompactSummary   bool
	isCompactionPrefix bool
	teamName           string
	timestamp          string
	subtype            string
	message            json.RawMessage
	isAPIErrorMessage  bool
	toolUseResult      json.RawMessage
	toolDenialKind     json.RawMessage
	userFeedback       json.RawMessage
	compactMetadata    *transcriptCompactMetadata

	record map[string]json.RawMessage
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  TranscriptEntry.compactMetadata
// -------------------------------------------------------------------------
// 读取时将同一字段的两种拼写归入一个具名字段。原始拼写及扩展字段仍由
// transcriptEntry.record 保留，供分叉写回。
type transcriptCompactMetadata struct {
	trigger            *types.SessionCompactTrigger
	preTokens          *int
	postTokens         *int
	messagesSummarized *int
	durationMS         *float64
	preservedSegment   *sessionCompactPreservedSegment
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  isRecord
// -------------------------------------------------------------------------
// 将 JSON 对象解为原始字段，个别错型的可选字段不会丢弃同一行的有效内容。
func isRecord(value json.RawMessage) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(value, &fields)
	return fields
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  SESSION_ID_RE, isValidSessionId
// -------------------------------------------------------------------------
// 共用 session_materializer.go 的 UUID 正则，符合 Go 的 ID 大写约定。
func isValidSessionID(sessionID string) bool {
	return sessionIDRE.MatchString(sessionID)
}

type activeLeafSelection struct {
	leafUUID  *string
	sessionID string
}

// readActiveLeafSelection 让磁盘和存储使用相同的分支标记校验。
func readActiveLeafSelection(entry map[string]json.RawMessage, sessionID string) *activeLeafSelection {
	if stringValue(entry["type"]) != "active-leaf" {
		return nil
	}
	markerSessionID := sessionIDField(entry)
	if markerSessionID == nil || *markerSessionID != sessionID {
		return nil
	}
	leaf, ok := entry["leafUuid"]
	if !ok {
		leaf = entry["leaf_uuid"]
	}
	leafUUID := stringField(leaf)
	if leafUUID == nil && !bytes.Equal(bytes.TrimSpace(leaf), []byte("null")) {
		return nil
	}
	return &activeLeafSelection{leafUUID: leafUUID, sessionID: sessionID}
}

// ctx 约束本次 transcript 解析任务。
func parseTranscript(ctx context.Context, content []byte, sessionID string) ([]*transcriptEntry, *activeLeafSelection, error) {
	entries := make([]*transcriptEntry, 0)
	var activeLeaf *activeLeafSelection
	err := parseTranscriptBuffer(ctx, content, func(value any) {
		entry, _ := value.(map[string]json.RawMessage)
		if selection := readActiveLeafSelection(entry, sessionID); selection != nil {
			activeLeaf = selection
		}
		if parsed := readTranscriptEntry(entry); parsed != nil {
			entries = append(entries, parsed)
		}
	})
	return entries, activeLeaf, err
}

func messageContentBlocks(entry *transcriptEntry) []map[string]json.RawMessage {
	var content []json.RawMessage
	_ = json.Unmarshal(isRecord(entry.message)["content"], &content)
	blocks := make([]map[string]json.RawMessage, 0, len(content))
	for _, value := range content {
		if block := isRecord(value); block != nil {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

var toolNonExecutionKinds = map[protocol.SDKToolNonExecutionKind]struct{}{
	"user-rejected":          {},
	"permission-rule":        {},
	"automode-blocked":       {},
	"automode-unavailable":   {},
	"automode-parsing-error": {},
	"interrupted":            {},
	"cancelled":              {},
}

func asToolNonExecutionKind(value json.RawMessage) (protocol.SDKToolNonExecutionKind, bool) {
	kind := protocol.SDKToolNonExecutionKind(stringValue(value))
	_, ok := toolNonExecutionKinds[kind]
	return kind, ok
}

func buildToolResultMeta(entry *transcriptEntry) *[]protocol.SDKToolResultMeta {
	if entry.entryType != "user" {
		return nil
	}
	var toolResults []string
	for _, block := range messageContentBlocks(entry) {
		if id := stringField(block["tool_use_id"]); stringValue(block["type"]) == "tool_result" && id != nil {
			toolResults = append(toolResults, *id)
		}
	}
	if len(toolResults) == 0 {
		return nil
	}
	alignedValues := func(value json.RawMessage) []json.RawMessage {
		value = bytes.TrimSpace(value)
		var list []json.RawMessage
		if len(value) != 0 && value[0] == '[' && json.Unmarshal(value, &list) == nil {
			return list
		}
		if len(toolResults) == 1 {
			return []json.RawMessage{value}
		}
		return nil
	}
	denialKinds := alignedValues(entry.toolDenialKind)
	userFeedback := alignedValues(entry.userFeedback)
	var metadata []protocol.SDKToolResultMeta
	for index, id := range toolResults {
		if index >= len(denialKinds) {
			break
		}
		if kind, ok := asToolNonExecutionKind(denialKinds[index]); ok {
			meta := protocol.SDKToolResultMeta{ID: id, NonExecutionKind: kind}
			if index < len(userFeedback) {
				meta.UserFeedback = stringField(userFeedback[index])
			}
			metadata = append(metadata, meta)
		}
	}
	if len(metadata) == 0 {
		return nil
	}
	return &metadata
}

func nestedAssistantMessageID(entry *transcriptEntry) string {
	if entry.entryType != "assistant" {
		return ""
	}
	return getNestedMessageID(entry)
}

func isToolResultMessage(entry *transcriptEntry) bool {
	if entry.entryType != "user" || entry.parentUUID == "" {
		return false
	}
	for _, block := range messageContentBlocks(entry) {
		if stringValue(block["type"]) == "tool_result" {
			return true
		}
	}
	return false
}

// v1.0.0 之前的 transcript 可能把模型消息 ID 存为 parentUuid。
// 先将旧引用转换为条目 UUID，再沿链回溯。
func getNestedMessageID(entry *transcriptEntry) string {
	return stringValue(isRecord(entry.message)["id"])
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  normalizeLegacyParentLinks
// -------------------------------------------------------------------------
// Go map 的遍历无顺序，按条目第一次出现的 UUID 顺序进行 TS Map 的遍历。
func normalizeLegacyParentLinks(entriesByUUID map[string]*transcriptEntry, orderByUUID map[string]int, orderedUUIDs []string) {
	nestedMessageIDToUUIDs := make(map[string][]string)
	for _, id := range orderedUUIDs {
		if nestedID := getNestedMessageID(entriesByUUID[id]); nestedID != "" {
			nestedMessageIDToUUIDs[nestedID] = append(nestedMessageIDToUUIDs[nestedID], id)
		}
	}
	for _, id := range orderedUUIDs {
		entry := entriesByUUID[id]
		entry.parentUUID = normalizeLegacyParentReference(entry, entry.parentUUID, entriesByUUID, nestedMessageIDToUUIDs, orderByUUID)
	}
}

func normalizeLegacyParentReference(
	entry *transcriptEntry,
	parentUUID string,
	entriesByUUID map[string]*transcriptEntry,
	nestedMessageIDToUUIDs map[string][]string,
	orderByUUID map[string]int,
) string {
	if parentUUID == "" || entriesByUUID[parentUUID] != nil {
		return parentUUID
	}
	candidates := nestedMessageIDToUUIDs[parentUUID]
	switch len(candidates) {
	case 0:
		return parentUUID
	case 1:
		return candidates[0]
	}
	if matched := resolveLegacyParentFromToolResultMatch(entry, candidates, entriesByUUID); matched != "" {
		return matched
	}
	if last := resolveLegacyParentFromSplitMessageGroup(entry, candidates, entriesByUUID, orderByUUID); last != "" {
		return last
	}
	return parentUUID
}

// 同一模型响应拆成多条时，用 tool_result 的工具 ID 匹配对应的 tool_use 记录。
func resolveLegacyParentFromToolResultMatch(entry *transcriptEntry, candidateUUIDs []string, entriesByUUID map[string]*transcriptEntry) string {
	if !isToolResultMessage(entry) {
		return ""
	}
	var toolUseIDs []string
	for _, block := range messageContentBlocks(entry) {
		if id := stringField(block["tool_use_id"]); stringValue(block["type"]) == "tool_result" && id != nil {
			toolUseIDs = append(toolUseIDs, *id)
		}
	}
	if len(toolUseIDs) == 0 {
		return ""
	}
	var matched string
	for _, candidateID := range candidateUUIDs {
		for _, block := range messageContentBlocks(entriesByUUID[candidateID]) {
			if stringValue(block["type"]) == "tool_use" && slices.Contains(toolUseIDs, stringValue(block["id"])) {
				if matched != "" {
					return ""
				}
				matched = candidateID
				break
			}
		}
	}
	return matched
}

// 选择分组中在子条目之前出现的最后一项，其余拆分项由并行结果恢复补回。
func resolveLegacyParentFromSplitMessageGroup(entry *transcriptEntry, candidateUUIDs []string, entriesByUUID map[string]*transcriptEntry, orderByUUID map[string]int) string {
	for index := len(candidateUUIDs) - 1; index >= 0; index-- {
		candidate := entriesByUUID[candidateUUIDs[index]]
		if candidate != nil && orderByUUID[candidate.uuid] < orderByUUID[entry.uuid] {
			return candidate.uuid
		}
	}
	return ""
}

func relinkCompactPreservedSegments(entriesByUUID map[string]*transcriptEntry, orderedUUIDs []string) {
	// 旧子链遗漏了上下文附件；缺失的锚点只能退回同边界已落盘的前缀尾节点。
	sidechainPrefixTails := make(map[string]string)
	var sidechainBoundary string
	for _, id := range orderedUUIDs {
		entry := entriesByUUID[id]
		if entry.entryType == "system" && entry.subtype == "compact_boundary" {
			sidechainBoundary = ""
			if entry.isSidechain {
				sidechainBoundary = entry.uuid
			}
		} else if sidechainBoundary != "" && (entry.isCompactionPrefix || entry.isCompactSummary) {
			tail := sidechainPrefixTails[sidechainBoundary]
			if tail == "" {
				tail = sidechainBoundary
			}
			if entry.parentUUID == tail {
				sidechainPrefixTails[sidechainBoundary] = entry.uuid
			}
		}
	}
	for _, id := range orderedUUIDs {
		entry := entriesByUUID[id]
		if entry.entryType != "system" || entry.subtype != "compact_boundary" {
			continue
		}
		if entry.compactMetadata == nil || entry.compactMetadata.preservedSegment == nil {
			continue
		}
		preserved := entry.compactMetadata.preservedSegment
		headUUID := preserved.HeadUUID
		anchorUUID := preserved.AnchorUUID
		if anchorUUID != "" && entriesByUUID[anchorUUID] == nil && entry.isSidechain {
			if tail := sidechainPrefixTails[entry.uuid]; tail != "" {
				anchorUUID = tail
			}
		}
		tailUUID := preserved.TailUUID
		if headUUID == "" || anchorUUID == "" || tailUUID == "" {
			continue
		}
		if head := entriesByUUID[headUUID]; head != nil {
			head.parentUUID = anchorUUID
		}
		for _, candidate := range entriesByUUID {
			if candidate.uuid != headUUID && candidate.parentUUID == anchorUUID {
				candidate.parentUUID = tailUUID
			}
		}
	}
}

func compareByTimestampThenOrder(left, right *transcriptEntry, orderByUUID map[string]int) int {
	if delta := strings.Compare(left.timestamp, right.timestamp); delta != 0 {
		return delta
	}
	return orderByUUID[left.uuid] - orderByUUID[right.uuid]
}

func recoverOrphanedParallelToolResults(entriesByUUID map[string]*transcriptEntry, orderedUUIDs []string, chain []*transcriptEntry, seen map[string]bool) []*transcriptEntry {
	var chainAssistants []*transcriptEntry
	for _, entry := range chain {
		if entry.entryType == "assistant" {
			chainAssistants = append(chainAssistants, entry)
		}
	}
	if len(chainAssistants) == 0 {
		return chain
	}

	orderByUUID := make(map[string]int, len(orderedUUIDs))
	for order, id := range orderedUUIDs {
		orderByUUID[id] = order
	}
	anchorByMessageID := make(map[string]*transcriptEntry)
	for _, assistant := range chainAssistants {
		if messageID := nestedAssistantMessageID(assistant); messageID != "" {
			anchorByMessageID[messageID] = assistant
		}
	}
	siblingsByMessageID := make(map[string][]*transcriptEntry)
	toolResultsByAssistantUUID := make(map[string][]*transcriptEntry)
	for _, id := range orderedUUIDs {
		entry := entriesByUUID[id]
		if messageID := nestedAssistantMessageID(entry); messageID != "" {
			siblingsByMessageID[messageID] = append(siblingsByMessageID[messageID], entry)
		} else if isToolResultMessage(entry) {
			parent := entry.parentUUID
			toolResultsByAssistantUUID[parent] = append(toolResultsByAssistantUUID[parent], entry)
		}
	}

	processedMessageIDs := make(map[string]bool)
	inserts := make(map[string][]*transcriptEntry)
	compare := func(left, right *transcriptEntry) int {
		return compareByTimestampThenOrder(left, right, orderByUUID)
	}
	for _, assistant := range chainAssistants {
		messageID := nestedAssistantMessageID(assistant)
		if messageID == "" || processedMessageIDs[messageID] {
			continue
		}
		processedMessageIDs[messageID] = true

		group := siblingsByMessageID[messageID]
		if len(group) == 0 {
			group = []*transcriptEntry{assistant}
		}
		orphanedSiblings := slices.ContainsFunc(group, func(entry *transcriptEntry) bool { return !seen[entry.uuid] })
		var orphanedToolResults []*transcriptEntry
		for _, sibling := range group {
			for _, result := range toolResultsByAssistantUUID[sibling.uuid] {
				if !seen[result.uuid] {
					orphanedToolResults = append(orphanedToolResults, result)
				}
			}
		}
		if !orphanedSiblings && len(orphanedToolResults) == 0 {
			continue
		}
		anchor := anchorByMessageID[messageID]
		groupOrdered := slices.Clone(group)
		slices.SortStableFunc(groupOrdered, compare)
		slices.SortStableFunc(orphanedToolResults, compare)

		var recovered []*transcriptEntry
		for _, sibling := range groupOrdered {
			if !seen[sibling.uuid] {
				recovered = append(recovered, sibling)
			}
		}
		recovered = append(recovered, orphanedToolResults...)
		for _, entry := range recovered {
			seen[entry.uuid] = true
		}
		inserts[anchor.uuid] = recovered
	}
	if len(inserts) == 0 {
		return chain
	}

	result := make([]*transcriptEntry, 0, len(chain))
	for _, entry := range chain {
		var after []*transcriptEntry
		for _, candidate := range inserts[entry.uuid] {
			isBefore := entry.entryType == "assistant" && candidate.entryType == "assistant" &&
				nestedAssistantMessageID(candidate) == nestedAssistantMessageID(entry) &&
				orderByUUID[candidate.uuid] < orderByUUID[entry.uuid]
			if isBefore {
				result = append(result, candidate)
			} else {
				after = append(after, candidate)
			}
		}
		result = append(result, entry)
		result = append(result, after...)
	}
	return result
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  buildConversationChain
// -------------------------------------------------------------------------
// 通过独立的 UUID 插入顺序和最后一条记录顺序复现 JS Map 的去重与遍历。
func buildConversationChain(entries []*transcriptEntry, activeLeaf *activeLeafSelection, view types.SessionMessageView) []*transcriptEntry {
	if len(entries) == 0 {
		return nil
	}
	entriesByUUID := make(map[string]*transcriptEntry, len(entries))
	orderByUUID := make(map[string]int, len(entries))
	orderedUUIDs := make([]string, 0, len(entries))
	for index, entry := range entries {
		if entriesByUUID[entry.uuid] == nil {
			orderedUUIDs = append(orderedUUIDs, entry.uuid)
		}
		entriesByUUID[entry.uuid] = entry
		orderByUUID[entry.uuid] = index
	}
	if view == types.SessionMessageViewRuntime {
		relinkCompactPreservedSegments(entriesByUUID, orderedUUIDs)
	}
	normalizeLegacyParentLinks(entriesByUUID, orderByUUID, orderedUUIDs)

	var leaf *transcriptEntry
	if activeLeaf != nil {
		if activeLeaf.leafUUID == nil {
			return nil
		}
		markedLeaf := entriesByUUID[*activeLeaf.leafUUID]
		if markedLeaf != nil && (markedLeaf.sessionID == nil || *markedLeaf.sessionID == activeLeaf.sessionID) {
			leaf = markedLeaf
		}
	}

	// 旧记录或无效分支标记退回物理顺序最新的主链叶节点。
	if leaf == nil {
		parentUUIDs := make(map[string]bool)
		for _, entry := range entriesByUUID {
			if entry.parentUUID != "" {
				parentUUIDs[entry.parentUUID] = true
			}
		}
		var leaves, mainLeaves []*transcriptEntry
		for _, id := range orderedUUIDs {
			if parentUUIDs[id] {
				continue
			}
			seen := make(map[string]bool)
			for current := entriesByUUID[id]; current != nil; current = entriesByUUID[current.parentUUID] {
				if seen[current.uuid] {
					break
				}
				seen[current.uuid] = true
				if current.entryType == "user" || current.entryType == "assistant" {
					leaves = append(leaves, current)
					if !current.isSidechain && current.teamName == "" && !current.isMeta {
						mainLeaves = append(mainLeaves, current)
					}
					break
				}
				if current.parentUUID == "" {
					break
				}
			}
		}
		candidates := leaves
		if len(mainLeaves) != 0 {
			candidates = mainLeaves
		}
		for _, candidate := range candidates {
			if leaf == nil || orderByUUID[candidate.uuid] > orderByUUID[leaf.uuid] {
				leaf = candidate
			}
		}
		if leaf == nil {
			return nil
		}
	}

	var chain []*transcriptEntry
	seen := make(map[string]bool)
	for current := leaf; current != nil; {
		if seen[current.uuid] {
			break
		}
		seen[current.uuid] = true
		chain = append(chain, current)
		parentUUID := current.parentUUID
		if view == types.SessionMessageViewHistorical && current.entryType == "system" &&
			current.subtype == "compact_boundary" && current.logicalParentUUID != nil {
			parentUUID = *current.logicalParentUUID
		}
		if parentUUID == "" {
			break
		}
		current = entriesByUUID[parentUUID]
	}
	slices.Reverse(chain)
	selectedChain := chain
	if view == types.SessionMessageViewRuntime {
		selectedChain = selectLatestRuntimeChain(chain)
	}
	clear(seen)
	for _, entry := range selectedChain {
		seen[entry.uuid] = true
	}
	return recoverOrphanedParallelToolResults(entriesByUUID, orderedUUIDs, selectedChain, seen)
}

func selectLatestRuntimeChain(chain []*transcriptEntry) []*transcriptEntry {
	for index := len(chain) - 1; index >= 0; index-- {
		entry := chain[index]
		if entry.entryType == "system" && entry.subtype == "compact_boundary" {
			return chain[index:]
		}
	}
	return chain
}

func isCompactInternalEntry(entry *transcriptEntry) bool {
	return entry.isCompactSummary || entry.entryType == "system" && entry.subtype == "compact_boundary"
}

// buildSessionTranscriptChain 为公开阅读接口和持久分叉构建活动分支。
func buildSessionTranscriptChain(entries []map[string]json.RawMessage, sessionID string, view types.SessionMessageView) []*transcriptEntry {
	transcriptEntries := make([]*transcriptEntry, 0, len(entries))
	for _, entry := range entries {
		if parsed := readTranscriptEntry(entry); parsed != nil {
			transcriptEntries = append(transcriptEntries, parsed)
		}
	}
	var activeLeaf *activeLeafSelection
	for _, entry := range entries {
		if selection := readActiveLeafSelection(entry, sessionID); selection != nil {
			activeLeaf = selection
		}
	}
	return buildConversationChain(transcriptEntries, activeLeaf, view)
}

func shouldIncludeSessionMessage(entry *transcriptEntry, includeSystem bool, view types.SessionMessageView) bool {
	if view == types.SessionMessageViewHistorical && isCompactInternalEntry(entry) {
		return false
	}
	isConversation := entry.entryType == "user" || entry.entryType == "assistant"
	isSystem := includeSystem && entry.entryType == "system"
	return (isConversation || isSystem) && !entry.isMeta && !entry.isSidechain && entry.teamName == ""
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  normalizeCompactMetadata
// -------------------------------------------------------------------------
// 类型别名采用公开字段的匿名结构，保持 SDK SessionMessage 形状。
type sessionCompactPreservedSegment = struct {
	HeadUUID   string `json:"head_uuid"`
	AnchorUUID string `json:"anchor_uuid"`
	TailUUID   string `json:"tail_uuid"`
}

type sessionCompactMetadata = struct {
	Trigger            *types.SessionCompactTrigger    `json:"trigger,omitempty"`
	PreTokens          *int                            `json:"pre_tokens,omitempty"`
	PostTokens         *int                            `json:"post_tokens,omitempty"`
	MessagesSummarized *int                            `json:"messages_summarized,omitempty"`
	DurationMS         *float64                        `json:"duration_ms,omitempty"`
	PreservedSegment   *sessionCompactPreservedSegment `json:"preserved_segment,omitempty"`
}

func normalizeCompactMetadata(meta *transcriptCompactMetadata) *sessionCompactMetadata {
	if meta == nil {
		return nil
	}
	normalized := &sessionCompactMetadata{
		Trigger:            meta.trigger,
		PreTokens:          meta.preTokens,
		PostTokens:         meta.postTokens,
		MessagesSummarized: meta.messagesSummarized,
		DurationMS:         meta.durationMS,
	}
	if preserved := meta.preservedSegment; preserved != nil && preserved.HeadUUID != "" && preserved.AnchorUUID != "" && preserved.TailUUID != "" {
		segment := *preserved
		normalized.PreservedSegment = &segment
	}
	return normalized
}

func apiErrorMessageMarker(entry *transcriptEntry) *bool {
	if entry.entryType == "assistant" && entry.isAPIErrorMessage {
		value := true
		return &value
	}
	return nil
}

func toolUseResultProjection(entry *transcriptEntry) json.RawMessage {
	if entry.entryType == "user" {
		return slices.Clone(entry.toolUseResult)
	}
	return nil
}

func toSessionMessage(entry *transcriptEntry) types.SessionMessage {
	message := types.SessionMessage{
		Type:              types.SessionMessageType(entry.entryType),
		UUID:              entry.uuid,
		Message:           slices.Clone(entry.message),
		IsAPIErrorMessage: apiErrorMessageMarker(entry),
		ToolUseResult:     toolUseResultProjection(entry),
		ToolResultMeta:    buildToolResultMeta(entry),
	}
	if entry.sessionID != nil {
		message.SessionID = *entry.sessionID
	}
	if entry.timestamp != "" {
		message.Timestamp = &entry.timestamp
	}
	if entry.entryType == "system" {
		if entry.subtype != "" {
			message.Subtype = &entry.subtype
		}
		message.CompactMetadata = normalizeCompactMetadata(entry.compactMetadata)
	}
	return message
}

func applyMessagePagination(messages []types.SessionMessage, limit, offset *int) []types.SessionMessage {
	from := max(0, intValue(offset))
	if limit != nil && *limit > 0 {
		return slicePage(messages, from, limit)
	}
	return slicePage(messages, from, nil)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  canonicalizeDir
// -------------------------------------------------------------------------
// 与 session-materializer.ts 的 canonicalizeDirectory 使用同一套绝对路径和 realpath 回退。
func canonicalizeDir(dir string) (string, error) {
	return canonicalizeDirectory(dir)
}

// findSessionDirs 收集候选项目目录，Git worktree 目录按需包含。
func findSessionDirs(ctx context.Context, dir *string, includeWorktrees bool) []string {
	var dirs []string
	for candidate := range iterateSessionDirs(ctx, dir, includeWorktrees) {
		dirs = append(dirs, candidate)
	}
	return dirs
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  iterateSessionDirs
// -------------------------------------------------------------------------
// Go 迭代器依次产出目录，先提供当前项目。读取命中时提前退出，
// 无需启动 Git。ctx 约束目录查询，并给可选 Git 查询单独的一秒超时。
func iterateSessionDirs(ctx context.Context, dir *string, includeWorktrees bool) iter.Seq[string] {
	return func(yield func(string) bool) {
		projectsDir := GetTranscriptProjectsDir()
		if dir != nil && *dir != "" {
			canonicalDir, err := canonicalizeDir(*dir)
			if err != nil || !yield(filepath.Join(projectsDir, SanitizePath(canonicalDir))) || !includeWorktrees {
				return
			}
			gitCtx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			cmd := exec.CommandContext(gitCtx, "git", "worktree", "list", "--porcelain")
			cmd.Dir = *dir
			cmd.WaitDelay = 100 * time.Millisecond
			stdout, err := cmd.Output()
			if err != nil {
				return // Git 缺席、失败或超时不影响当前项目。
			}
			var roots []string
			for _, line := range strings.Split(string(stdout), "\n") {
				path, ok := strings.CutPrefix(line, "worktree ")
				if path = strings.Trim(path, utils.ECMAScriptWhitespace); !ok || path == "" {
					continue
				}
				if root, err := canonicalizeDir(path); err == nil {
					roots = append(roots, root)
				}
			}
			// 普通 Git 子目录保持隔离，只有工作树根目录才搜索相邻工作树。
			if slices.Contains(roots, canonicalDir) {
				for _, root := range roots {
					if root != canonicalDir && !yield(filepath.Join(projectsDir, SanitizePath(root))) {
						return
					}
				}
			}
			return
		}
		entries, err := os.ReadDir(projectsDir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.IsDir() && !yield(filepath.Join(projectsDir, entry.Name())) {
				return
			}
		}
	}
}

// parseSessionFile 从 JSONL 抽取元数据，文件名是会话 ID 的来源。
func parseSessionFile(ctx context.Context, filePath string) *types.SDKSessionInfo {
	contentFuture := utils.StartFuture(ctx, func(context.Context) ([]byte, error) { return os.ReadFile(filePath) })
	statFuture := utils.StartFuture(ctx, func(context.Context) (os.FileInfo, error) { return os.Stat(filePath) })
	content, err := contentFuture.Await(ctx)
	if err != nil {
		return nil
	}
	fileStat, err := statFuture.Await(ctx)
	if err != nil {
		return nil
	}
	var entries []map[string]json.RawMessage
	for _, line := range bytes.Split(bytes.Trim(decodeTranscriptUTF8(content), utils.ECMAScriptWhitespace), []byte{'\n'}) {
		if entry := isRecord(line); entry != nil {
			entries = append(entries, entry)
		}
	}
	sessionID := strings.TrimSuffix(filepath.Base(filePath), ".jsonl")
	// TS 适配层: src/session/session-manager.ts  parseSessionFile
	// 对应 fs.stat 的 mtimeMs，保留亚毫秒部分。
	mtime := fileStat.ModTime()
	lastModified := float64(mtime.Unix())*1000 + float64(mtime.Nanosecond())/float64(time.Millisecond)
	fileSize := fileStat.Size()
	return parseSessionInfoEntries(sessionID, entries, &lastModified, &fileSize, nil)
}

type subagentTranscriptFile struct {
	agentID  string
	filePath string
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  ConversationEntry
// -------------------------------------------------------------------------
// 复用 TranscriptEntry 保留压缩链处理需要的字段，isConversationEntry 负责投影前收窄。
type conversationEntry = transcriptEntry

func getSubagentTranscriptDir(dir, sessionID string) string {
	return filepath.Join(dir, sessionID, "subagents")
}

func isConversationEntry(entry *transcriptEntry) bool {
	return entry.entryType == "user" || entry.entryType == "assistant"
}

func findSubagentTranscriptFiles(dir string) []subagentTranscriptFile {
	var files []subagentTranscriptFile
	var visit func(string)
	visit = func(currentDir string) {
		entries, err := os.ReadDir(currentDir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			entryPath := filepath.Join(currentDir, entry.Name())
			if entry.IsDir() {
				visit(entryPath)
				continue
			}
			if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), "agent-") && strings.HasSuffix(entry.Name(), ".jsonl") {
				agentID := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), "agent-"), ".jsonl")
				if agentID != "" {
					files = append(files, subagentTranscriptFile{agentID: agentID, filePath: entryPath})
				}
			}
		}
	}
	visit(dir)
	return files
}

type subagentMetadata struct {
	parentToolUseID *string
	parentAgentID   *string
}

func readSubagentMetadata(transcriptPath string) subagentMetadata {
	raw, err := os.ReadFile(strings.TrimSuffix(transcriptPath, ".jsonl") + ".meta.json")
	if err != nil {
		return subagentMetadata{}
	}
	metadata := isRecord(decodeTranscriptUTF8(raw))
	parentToolUseID := stringField(metadata["toolUseId"])
	parentAgentID := stringField(metadata["parentAgentId"])
	if parentToolUseID != nil && *parentToolUseID == "" {
		parentToolUseID = nil
	}
	if parentAgentID != nil && *parentAgentID == "" {
		parentAgentID = nil
	}
	return subagentMetadata{parentToolUseID: parentToolUseID, parentAgentID: parentAgentID}
}

func buildSubagentMessageChain(entries []map[string]json.RawMessage, sessionID string) []*conversationEntry {
	// 子链也先按压缩边界接回保留段，再投影公开消息和分页。
	chain := buildSessionTranscriptChain(entries, sessionID, types.SessionMessageViewRuntime)
	return slices.DeleteFunc(chain, func(entry *transcriptEntry) bool { return !isConversationEntry(entry) })
}

func readSubagentMessagesFromFile(ctx context.Context, filePath, sessionID string, options *types.GetSubagentMessagesOptions[SessionStore]) ([]types.SessionMessage, error) {
	contentFuture := utils.StartFuture(ctx, func(context.Context) ([]byte, error) { return os.ReadFile(filePath) })
	metadataFuture := utils.StartFuture(ctx, func(context.Context) (subagentMetadata, error) { return readSubagentMetadata(filePath), nil })
	content, err := contentFuture.Await(ctx)
	if err != nil {
		return nil, err
	}
	metadata, err := metadataFuture.Await(ctx)
	if err != nil {
		return nil, err
	}
	var entries []map[string]json.RawMessage
	err = parseTranscriptBuffer(ctx, content, func(value any) {
		if entry, ok := value.(map[string]json.RawMessage); ok {
			entries = append(entries, entry)
		}
	})
	if err != nil {
		return nil, err
	}
	chain := buildSubagentMessageChain(entries, sessionID)
	messages := make([]types.SessionMessage, 0, len(chain))
	for _, entry := range chain {
		messages = append(messages, toSubagentSessionMessage(entry, sessionID, metadata))
	}
	return slicePage(messages, intValue(options.Offset), options.Limit), nil
}

func storeProjectKey(dir *string) (string, error) {
	var path string
	if dir != nil {
		path = *dir
	}
	canonical, err := canonicalizeDir(path)
	if err != nil {
		return "", err
	}
	return SanitizePath(canonical), nil
}

func storeMainKey(projectKey, sessionID string) SessionKey {
	return SessionKey{ProjectKey: projectKey, SessionID: sessionID}
}

// TS 的对象存储记录可直接投影，逐字段保留 RawMessage，无需再次串成 JSONL。
func storeEntriesToTranscript(entries []SessionStoreEntry) []map[string]json.RawMessage {
	result := make([]map[string]json.RawMessage, 0, len(entries))
	for _, entry := range entries {
		result = append(result, sessionStoreRecord(entry))
	}
	return result
}

func storeEntryTimestamp(entries []map[string]json.RawMessage) int64 {
	var latest int64
	for _, entry := range entries {
		if timestamp, ok := parseTranscriptDate(entry["timestamp"]); ok {
			latest = max(latest, timestamp)
		}
	}
	return latest
}

func storeTailTimestamp(entries []map[string]json.RawMessage) int64 {
	if len(entries) != 0 {
		if timestamp, ok := parseTranscriptDate(entries[len(entries)-1]["timestamp"]); ok {
			return timestamp
		}
	}
	return time.Now().UnixMilli()
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  UNSAFE_TAG_CHARACTERS, sanitizeSessionTag
// -------------------------------------------------------------------------
// Go 的 Unicode 表没有 Cn，使用其余通用类别的并集识别未分配码位。
func sanitizeSessionTag(value string) string {
	current := value
	for attempt := 0; attempt < 10; attempt++ {
		sanitized := strings.Map(func(r rune) rune {
			if unicode.In(r, unicode.Cf, unicode.Co) || !unicode.In(r, unicode.Cc, unicode.Cs,
				unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z) {
				return -1
			}
			return r
		}, norm.NFKC.String(current))
		if sanitized == current {
			return sanitized
		}
		current = sanitized
	}
	return current
}

var (
	autoGeneratedPrompt = regexp.MustCompile(`^(?:<[a-z][\w-]*[> ` + utils.ECMAScriptWhitespace + `]|\[Request interrupted by user[^\]]*\])`)
	commandName         = regexp.MustCompile(`<command-name>(.*?)</command-name>`)
	bashInput           = regexp.MustCompile(`(?s)<bash-input>(.*?)</bash-input>`)
)

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  truncatePrompt
// -------------------------------------------------------------------------
// 按 UTF-16 单元限制长度，省略号前不保留被截断的高代理项。
func truncatePrompt(value string) string {
	units := utf16.Encode([]rune(value))
	if len(units) <= 200 {
		return value
	}
	units = units[:200]
	if last := units[len(units)-1]; last >= 0xd800 && last <= 0xdbff {
		units = units[:len(units)-1]
	}
	return strings.Trim(string(utf16.Decode(units)), utils.ECMAScriptWhitespace) + "…"
}

func extractPrompt(entry map[string]json.RawMessage, commandFallback **string) *string {
	if stringValue(entry["type"]) != "user" || isTrue(entry["isMeta"]) || isTrue(entry["isCompactSummary"]) {
		return nil
	}
	content := isRecord(entry["message"])["content"]
	var texts []string
	if text := stringField(content); text != nil {
		texts = append(texts, *text)
	} else {
		var blocks []json.RawMessage
		_ = json.Unmarshal(content, &blocks)
		for _, value := range blocks {
			block := isRecord(value)
			switch stringValue(block["type"]) {
			case "tool_result":
				return nil
			case "text":
				if text := stringField(block["text"]); text != nil {
					texts = append(texts, *text)
				}
			}
		}
	}
	for _, text := range texts {
		normalized := strings.Trim(strings.ReplaceAll(text, "\n", " "), utils.ECMAScriptWhitespace)
		if normalized == "" {
			continue
		}
		if command := commandName.FindStringSubmatch(normalized); command != nil {
			if *commandFallback == nil {
				*commandFallback = &command[1]
			}
			continue
		}
		if input := bashInput.FindStringSubmatch(normalized); input != nil {
			prompt := "! " + strings.Trim(input[1], utils.ECMAScriptWhitespace)
			return &prompt
		}
		if !autoGeneratedPrompt.MatchString(normalized) {
			prompt := truncatePrompt(normalized)
			return &prompt
		}
	}
	return nil
}

func parseSessionInfoEntries(sessionID string, entries []map[string]json.RawMessage, lastModified *float64, fileSize *int64, defaultCWD *string) *types.SDKSessionInfo {
	if len(entries) == 0 || isTrue(entries[0]["isSidechain"]) {
		return nil
	}
	var firstPrompt, commandFallback, customTitle, aiTitle, lastPrompt, summaryHint, gitBranch, cwd, tag *string
	var createdAt *int64
	for _, record := range entries {
		if createdAt == nil {
			if parsed, ok := parseTranscriptDate(record["timestamp"]); ok {
				createdAt = &parsed
			}
		}
		if firstPrompt == nil {
			firstPrompt = extractPrompt(record, &commandFallback)
		}
		entryType := stringValue(record["type"])
		if title := stringField(record["customTitle"]); entryType == "custom-title" && title != nil {
			customTitle = title
		}
		if title := stringField(record["aiTitle"]); entryType == "ai-title" && title != nil {
			aiTitle = title
		}
		if last := stringField(record["lastPrompt"]); last != nil {
			lastPrompt = last
		}
		if summary := stringField(record["summary"]); summary != nil {
			summaryHint = summary
		}
		if entryType == "tag" {
			tag = stringField(record["tag"])
			if tag != nil && *tag == "" {
				tag = nil
			}
		}
		if branch := stringField(record["gitBranch"]); branch != nil {
			gitBranch = branch
		}
		if cwd == nil {
			cwd = stringField(record["cwd"])
		}
		if relocated := stringField(record["relocatedCwd"]); entryType == "relocated" && relocated != nil {
			cwd = relocated
		}
	}
	visibleFirstPrompt := firstPrompt
	if visibleFirstPrompt == nil {
		visibleFirstPrompt = commandFallback
	}
	title := aiTitle
	if customTitle != nil && *customTitle != "" {
		title = customTitle
	}
	var summary string
	for _, candidate := range []*string{title, lastPrompt, summaryHint, visibleFirstPrompt} {
		if candidate != nil && *candidate != "" {
			summary = *candidate
			break
		}
	}
	if summary == "" {
		return nil
	}
	if lastModified == nil {
		timestamp := float64(storeEntryTimestamp(entries))
		lastModified = &timestamp
	}
	if cwd == nil || *cwd == "" {
		cwd = defaultCWD
	}
	return &types.SDKSessionInfo{
		SessionID:    sessionID,
		Summary:      summary,
		LastModified: *lastModified,
		FileSize:     fileSize,
		CustomTitle:  title,
		FirstPrompt:  visibleFirstPrompt,
		GitBranch:    gitBranch,
		CWD:          cwd,
		Tag:          tag,
		CreatedAt:    createdAt,
	}
}

func loadStoreMain(ctx context.Context, store SessionStore, sessionID string, dir *string) ([]map[string]json.RawMessage, error) {
	projectKey, err := storeProjectKey(dir)
	if err != nil {
		return nil, err
	}
	entries, err := store.Load(ctx, storeMainKey(projectKey, sessionID))
	if err != nil || entries == nil {
		return nil, err
	}
	return storeEntriesToTranscript(entries), nil
}

// ListSessions 按最后修改时间从近到远列出会话，支持按目录筛选及分页。
// 使用外部存储时需要其提供 ListSessions。ctx 约束本次查询及下游存储请求。
func ListSessions(ctx context.Context, options *types.ListSessionsOptions[SessionStore]) ([]types.SDKSessionInfo, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if options == nil {
		options = &types.ListSessionsOptions[SessionStore]{}
	}
	if store := options.SessionStore; store != nil {
		lister, ok := store.(SessionStoreLister)
		if !ok {
			return nil, errors.New("sessionStore.listSessions() is required by listSessions()")
		}
		dir := stringOptionValue(options.Dir)
		projectPath, err := canonicalizeDir(dir)
		if err != nil {
			return nil, err
		}
		projectKey := SanitizePath(projectPath)
		listed, err := lister.ListSessions(ctx, projectKey)
		if err != nil {
			return nil, err
		}
		listed = slices.Clone(listed)
		slices.SortStableFunc(listed, func(left, right SessionStoreSession) int {
			return cmp.Compare(right.Mtime, left.Mtime)
		})
		offset := max(0, intValue(options.Offset))
		var limit *int
		if intValue(options.Limit) > 0 {
			limit = options.Limit
		}
		page := slicePage(listed, offset, limit)
		futures := make([]*utils.Future[*types.SDKSessionInfo], len(page))
		for index, item := range page {
			futures[index] = utils.StartFuture(ctx, func(ctx context.Context) (*types.SDKSessionInfo, error) {
				entries, err := store.Load(ctx, storeMainKey(projectKey, item.SessionID))
				if err != nil || entries == nil {
					return nil, err
				}
				return parseSessionInfoEntries(item.SessionID, storeEntriesToTranscript(entries), &item.Mtime, nil, &projectPath), nil
			})
		}
		// Promise.allSettled 的输入顺序也用于外部存储的部分失败回退。
		result := make([]types.SDKSessionInfo, 0, len(page))
		for index, future := range futures {
			info, err := future.Await(ctx)
			if cause := context.Cause(ctx); cause != nil {
				return nil, cause
			}
			if err != nil {
				item := page[index]
				result = append(result, types.SDKSessionInfo{SessionID: item.SessionID, LastModified: item.Mtime})
			} else if info != nil {
				result = append(result, *info)
			}
		}
		return result, nil
	}

	includeWorktrees := options.IncludeWorktrees == nil || *options.IncludeWorktrees
	dirs := findSessionDirs(ctx, options.Dir, includeWorktrees)
	pathLists := make([]*utils.Future[[]string], len(dirs))
	for index, dir := range dirs {
		pathLists[index] = utils.StartFuture(ctx, func(context.Context) ([]string, error) {
			var paths []string
			entries, _ := os.ReadDir(dir)
			for _, entry := range entries {
				if strings.HasSuffix(entry.Name(), ".jsonl") {
					paths = append(paths, filepath.Join(dir, entry.Name()))
				}
			}
			return paths, nil
		})
	}
	var filePaths []string
	for _, future := range pathLists {
		paths, err := future.Await(ctx)
		if err != nil {
			return nil, err
		}
		filePaths = append(filePaths, paths...)
	}
	parsed := make([]*utils.Future[*types.SDKSessionInfo], len(filePaths))
	for index, filePath := range filePaths {
		parsed[index] = utils.StartFuture(ctx, func(ctx context.Context) (*types.SDKSessionInfo, error) {
			return parseSessionFile(ctx, filePath), nil
		})
	}

	// 同一会话在多个目录存在时保留最新的副本，排序相同时遵循首次出现顺序。
	indices := make(map[string]int)
	sorted := make([]types.SDKSessionInfo, 0)
	for _, future := range parsed {
		info, err := future.Await(ctx)
		if err != nil {
			return nil, err
		}
		if info == nil {
			continue
		}
		if index, ok := indices[info.SessionID]; ok {
			if info.LastModified > sorted[index].LastModified {
				sorted[index] = *info
			}
		} else {
			indices[info.SessionID] = len(sorted)
			sorted = append(sorted, *info)
		}
	}
	slices.SortStableFunc(sorted, func(left, right types.SDKSessionInfo) int {
		return cmp.Compare(right.LastModified, left.LastModified)
	})
	return slicePage(sorted, intValue(options.Offset), options.Limit), context.Cause(ctx)
}

// GetSessionInfo 读取指定 UUID 的会话元数据，找不到会话时结果为 nil。
// ctx 约束本次读取及下游存储请求。
func GetSessionInfo(ctx context.Context, sessionID string, options *types.GetSessionInfoOptions[SessionStore]) (*types.SDKSessionInfo, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if options == nil {
		options = &types.GetSessionInfoOptions[SessionStore]{}
	}
	if store := options.SessionStore; store != nil {
		if !isValidSessionID(sessionID) {
			return nil, nil
		}
		entries, err := loadStoreMain(ctx, store, sessionID, options.Dir)
		if err != nil || entries == nil {
			return nil, err
		}
		tailTimestamp := float64(storeTailTimestamp(entries))
		return parseSessionInfoEntries(sessionID, entries, &tailTimestamp, nil, nil), nil
	}
	if !isLocalSessionName(sessionID) {
		return nil, nil
	}
	for _, dir := range findSessionDirs(ctx, options.Dir, true) {
		filePath := filepath.Join(dir, sessionID+".jsonl")
		if info := parseSessionFile(ctx, filePath); info != nil {
			return info, nil
		}
	}
	return nil, context.Cause(ctx)
}

// GetSessionMessages 沿已保存的活动叶节点按时间顺序读取可见消息，旧记录回退到最新主叶节点。
// 支持分页，找不到会话时返回空列表。ctx 约束本次读取及下游存储请求。
func GetSessionMessages(ctx context.Context, sessionID string, options *types.GetSessionMessagesOptions[SessionStore]) ([]types.SessionMessage, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if !isValidSessionID(sessionID) {
		return []types.SessionMessage{}, nil
	}
	if options == nil {
		options = &types.GetSessionMessagesOptions[SessionStore]{}
	}
	includeSystem := options.IncludeSystemMessages != nil && *options.IncludeSystemMessages
	view := types.SessionMessageViewRuntime
	if options.View != nil {
		view = *options.View
	}
	if store := options.SessionStore; store != nil {
		entries, err := loadStoreMain(ctx, store, sessionID, options.Dir)
		if err != nil {
			return nil, err
		}
		chain := buildSessionTranscriptChain(entries, sessionID, view)
		return applyMessagePagination(projectSessionMessages(chain, includeSystem, view), options.Limit, options.Offset), nil
	}
	for dir := range iterateSessionDirs(ctx, options.Dir, true) {
		filePath := filepath.Join(dir, sessionID+".jsonl")
		content, err := os.ReadFile(filePath)
		if err != nil {
			continue
		}
		entries, activeLeaf, err := parseTranscript(ctx, content, sessionID)
		if err != nil {
			return nil, err
		}
		chain := buildConversationChain(entries, activeLeaf, view)
		return applyMessagePagination(projectSessionMessages(chain, includeSystem, view), options.Limit, options.Offset), nil
	}
	return []types.SessionMessage{}, context.Cause(ctx)
}

// RenameSession 追加自定义标题记录，列表将优先展示该标题。找不到本地会话或标题为空时返回错误。
// ctx 约束本次修改及下游存储请求。
func RenameSession(ctx context.Context, sessionID, title string, options *types.SessionMutationOptions[SessionStore]) error {
	if !isValidSessionID(sessionID) {
		return fmt.Errorf("Invalid sessionId: %s", sessionID)
	}
	stripped := strings.Trim(title, utils.ECMAScriptWhitespace)
	if stripped == "" {
		return errors.New("title must be non-empty")
	}
	return appendSessionMetadata(ctx, sessionID, "custom-title", "customTitle", stripped, options)
}

// TagSession 追加会话标签，nil 清除标签。找不到本地会话或标签清洗后为空时返回错误。
// ctx 约束本次修改及下游存储请求。
func TagSession(ctx context.Context, sessionID string, tag *string, options *types.SessionMutationOptions[SessionStore]) error {
	if !isValidSessionID(sessionID) {
		return fmt.Errorf("Invalid sessionId: %s", sessionID)
	}
	var normalizedTag string
	if tag != nil {
		normalizedTag = strings.Trim(sanitizeSessionTag(*tag), utils.ECMAScriptWhitespace)
		if normalizedTag == "" {
			return errors.New("tag must be non-empty (use null to clear)")
		}
	}
	// CLI TagEntry 的 tag 是必填字段，清除时仍写入空字符串。
	return appendSessionMetadata(ctx, sessionID, "tag", "tag", normalizedTag, options)
}

// ListSubagents 列出指定会话的子代理 ID。使用外部存储时需要其提供 ListSubkeys。
// ctx 约束本次查询及下游存储请求。
func ListSubagents(ctx context.Context, sessionID string, options *types.ListSubagentsOptions[SessionStore]) ([]string, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if options == nil {
		options = &types.ListSubagentsOptions[SessionStore]{}
	}
	seen := make(map[string]bool)
	result := make([]string, 0)
	if store := options.SessionStore; store != nil {
		if !isValidSessionID(sessionID) {
			return result, nil
		}
		lister, ok := store.(SessionStoreSubkeyLister)
		if !ok {
			return nil, errors.New("sessionStore.listSubkeys() is required by listSubagents()")
		}
		projectKey, err := storeProjectKey(options.Dir)
		if err != nil {
			return nil, err
		}
		subkeys, err := lister.ListSubkeys(ctx, SessionMainKey{ProjectKey: projectKey, SessionID: sessionID})
		if err != nil {
			return nil, err
		}
		for _, subpath := range subkeys {
			if !strings.HasPrefix(subpath, "subagents/") {
				continue
			}
			last := subpath[strings.LastIndexByte(subpath, '/')+1:]
			if agentID, ok := strings.CutPrefix(last, "agent-"); ok && !seen[agentID] {
				seen[agentID] = true
				result = append(result, agentID)
			}
		}
		return result, nil
	}
	if !isLocalSessionName(sessionID) {
		return result, nil
	}
	for _, dir := range findSessionDirs(ctx, options.Dir, true) {
		sessionFilePath := filepath.Join(dir, sessionID+".jsonl")
		if _, err := os.Stat(sessionFilePath); err != nil {
			continue
		}
		files := findSubagentTranscriptFiles(getSubagentTranscriptDir(dir, sessionID))
		for _, file := range files {
			if !seen[file.agentID] {
				seen[file.agentID] = true
				result = append(result, file.agentID)
			}
		}
		return result, nil
	}
	return result, context.Cause(ctx)
}

// GetSubagentMessages 沿活动或最新的父 UUID 链读取子代理记录，按时间顺序返回用户和助手消息。
// ctx 约束本次读取及下游存储请求。
func GetSubagentMessages(ctx context.Context, sessionID, agentID string, options *types.GetSubagentMessagesOptions[SessionStore]) ([]types.SessionMessage, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if options == nil {
		options = &types.GetSubagentMessagesOptions[SessionStore]{}
	}
	if store := options.SessionStore; store != nil {
		if !isValidSessionID(sessionID) || agentID == "" {
			return []types.SessionMessage{}, nil
		}
		projectKey, err := storeProjectKey(options.Dir)
		if err != nil {
			return nil, err
		}
		target := "agent-" + agentID
		subpath := "subagents/" + target
		if lister, ok := store.(SessionStoreSubkeyLister); ok {
			subkeys, err := lister.ListSubkeys(ctx, SessionMainKey{ProjectKey: projectKey, SessionID: sessionID})
			if err != nil {
				return nil, err
			}
			subpath = ""
			for _, candidate := range subkeys {
				if strings.HasPrefix(candidate, "subagents/") && candidate[strings.LastIndexByte(candidate, '/')+1:] == target {
					subpath = candidate
					break
				}
			}
			if subpath == "" {
				return []types.SessionMessage{}, nil
			}
		}
		stored, err := store.Load(ctx, SessionKey{
			ProjectKey: projectKey,
			SessionID:  sessionID,
			Subpath:    &subpath,
		})
		if err != nil {
			return nil, err
		}
		if stored == nil {
			return []types.SessionMessage{}, nil
		}
		var metadata subagentMetadata
		for index := len(stored) - 1; index >= 0; index-- {
			if entry := stored[index]; entry.Type == "agent_metadata" {
				metadata.parentToolUseID = stringField(entry.Extra["toolUseId"])
				metadata.parentAgentID = stringField(entry.Extra["parentAgentId"])
				break
			}
		}
		chain := buildSubagentMessageChain(storeEntriesToTranscript(stored), sessionID)
		messages := make([]types.SessionMessage, 0, len(chain))
		for _, entry := range chain {
			messages = append(messages, toSubagentSessionMessage(entry, sessionID, metadata))
		}
		return slicePage(messages, max(0, intValue(options.Offset)), options.Limit), nil
	}
	if !isLocalSessionName(sessionID) {
		return []types.SessionMessage{}, nil
	}
	for _, dir := range findSessionDirs(ctx, options.Dir, true) {
		sessionFilePath := filepath.Join(dir, sessionID+".jsonl")
		if _, err := os.Stat(sessionFilePath); err != nil {
			continue
		}
		files := findSubagentTranscriptFiles(getSubagentTranscriptDir(dir, sessionID))
		index := slices.IndexFunc(files, func(file subagentTranscriptFile) bool { return file.agentID == agentID })
		if index < 0 {
			return []types.SessionMessage{}, nil
		}
		messages, err := readSubagentMessagesFromFile(ctx, files[index].filePath, sessionID, options)
		if err == nil {
			return messages, nil
		}
		if cause := context.Cause(ctx); cause != nil {
			return nil, cause
		}
	}
	return []types.SessionMessage{}, context.Cause(ctx)
}

// DeleteSession 从本地或外部存储删除会话及其子记录。外部存储必须提供 Delete。
// ctx 约束本次删除及下游存储请求。
func DeleteSession(ctx context.Context, sessionID string, options *types.SessionMutationOptions[SessionStore]) error {
	if !isValidSessionID(sessionID) {
		return fmt.Errorf("Invalid sessionId: %s", sessionID)
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if options == nil {
		options = &types.SessionMutationOptions[SessionStore]{}
	}
	if store := options.SessionStore; store != nil {
		deleter, ok := store.(SessionStoreDeleter)
		if !ok {
			return errors.New("SessionStore does not support delete()")
		}
		projectKey, err := storeProjectKey(options.Dir)
		if err != nil {
			return err
		}
		return deleter.Delete(ctx, storeMainKey(projectKey, sessionID))
	}
	for _, dir := range findSessionDirs(ctx, options.Dir, true) {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		filePath := filepath.Join(dir, sessionID+".jsonl")
		info, err := os.Stat(filePath)
		if err != nil {
			continue
		}
		removeMain := utils.StartFuture(ctx, func(context.Context) (struct{}, error) {
			if info.IsDir() {
				return struct{}{}, fmt.Errorf("session transcript is a directory: %s", filePath)
			}
			err := os.Remove(filePath)
			if os.IsNotExist(err) {
				err = nil
			}
			return struct{}{}, err
		})
		removeSubagents := utils.StartFuture(ctx, func(context.Context) (struct{}, error) {
			return struct{}{}, os.RemoveAll(filepath.Join(dir, sessionID))
		})
		_, mainErr := removeMain.Await(ctx)
		_, subagentsErr := removeSubagents.Await(ctx)
		if mainErr == nil && subagentsErr == nil {
			return nil
		}
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	return fmt.Errorf("Session %s not found", sessionID)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  TranscriptEntry, renameSession, tagSession
// -------------------------------------------------------------------------
// 适配辅助函数保留 JSON 原始字段和可选元数据，统一 Go 的文件、分页及类型读取操作。

func readTranscriptEntry(record map[string]json.RawMessage) *transcriptEntry {
	entryType, id := stringValue(record["type"]), stringField(record["uuid"])
	if _, ok := transcriptEntryTypes[entryType]; !ok || id == nil {
		return nil
	}
	return &transcriptEntry{
		entryType:          entryType,
		uuid:               *id,
		sessionID:          sessionIDField(record),
		parentUUID:         stringValue(record["parentUuid"]),
		logicalParentUUID:  stringField(record["logicalParentUuid"]),
		isSidechain:        isTrue(record["isSidechain"]),
		isMeta:             isTrue(record["isMeta"]),
		isCompactSummary:   isTrue(record["isCompactSummary"]),
		isCompactionPrefix: isTrue(record["isCompactionPrefix"]),
		teamName:           stringValue(record["teamName"]),
		timestamp:          stringValue(record["timestamp"]),
		subtype:            stringValue(record["subtype"]),
		message:            record["message"],
		isAPIErrorMessage:  isTrue(record["isApiErrorMessage"]),
		toolUseResult:      record["toolUseResult"],
		toolDenialKind:     record["toolDenialKind"],
		userFeedback:       record["userFeedback"],
		compactMetadata:    readCompactMetadata(record["compactMetadata"]),
		record:             record,
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-manager.ts  TranscriptEntry.compactMetadata, normalizeCompactMetadata
// -------------------------------------------------------------------------
// 先按 TS 的空值合并规则选择键，再逐项解码为 Go 字段。单个错型值按缺省
// 处理，避免影响同一对象中的其他字段和转录记录。
func readCompactMetadata(raw json.RawMessage) *transcriptCompactMetadata {
	meta := isRecord(raw)
	if meta == nil {
		return nil
	}
	metadata := &transcriptCompactMetadata{
		trigger:            readCompactMetadataField[types.SessionCompactTrigger](meta["trigger"]),
		preTokens:          readCompactMetadataField[int](nullishRaw(meta["preTokens"], meta["pre_tokens"])),
		postTokens:         readCompactMetadataField[int](nullishRaw(meta["postTokens"], meta["post_tokens"])),
		messagesSummarized: readCompactMetadataField[int](nullishRaw(meta["messagesSummarized"], meta["messages_summarized"])),
		durationMS:         readCompactMetadataField[float64](nullishRaw(meta["durationMs"], meta["duration_ms"])),
	}
	if preserved := isRecord(meta["preservedSegment"]); preserved != nil {
		metadata.preservedSegment = &sessionCompactPreservedSegment{
			HeadUUID:   stringValue(preserved["headUuid"]),
			AnchorUUID: stringValue(preserved["anchorUuid"]),
			TailUUID:   stringValue(preserved["tailUuid"]),
		}
	}
	return metadata
}

func readCompactMetadataField[T types.SessionCompactTrigger | int | float64](raw json.RawMessage) *T {
	var field *T
	if err := json.Unmarshal(raw, &field); err != nil {
		return nil
	}
	return field
}

func sessionIDField(record map[string]json.RawMessage) *string {
	return stringField(nullishRaw(record["sessionId"], record["session_id"]))
}

func nullishRaw(primary, fallback json.RawMessage) json.RawMessage {
	if len(primary) != 0 && !bytes.Equal(bytes.TrimSpace(primary), []byte("null")) {
		return primary
	}
	return fallback
}

func stringField(value json.RawMessage) *string {
	var text *string
	if json.Unmarshal(value, &text) != nil {
		return nil
	}
	return text
}

func stringOptionValue(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func stringValue(value json.RawMessage) string {
	return stringOptionValue(stringField(value))
}

func isTrue(value json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(value), []byte("true"))
}

func intValue(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

// slicePage 复现 Array.slice 的负索引及空结果，索引相加时防止 Go 整数溢出。
func slicePage[T any](items []T, offset int, limit *int) []T {
	bound := func(index int) int {
		if index < 0 {
			return max(0, len(items)+index)
		}
		return min(len(items), index)
	}
	start := bound(offset)
	end := len(items)
	if limit != nil {
		switch {
		case *limit > 0 && offset > math.MaxInt-*limit:
			end = len(items)
		case *limit < 0 && offset < math.MinInt-*limit:
			end = 0
		default:
			end = bound(offset + *limit)
		}
	}
	return items[start:max(start, end)]
}

func sessionStoreRecord(entry SessionStoreEntry) map[string]json.RawMessage {
	record := make(map[string]json.RawMessage, len(entry.Extra)+3)
	maps.Copy(record, entry.Extra)
	record["type"] = marshalTranscriptString(entry.Type)
	delete(record, "uuid")
	delete(record, "timestamp")
	if entry.UUID != nil {
		record["uuid"] = marshalTranscriptString(*entry.UUID)
	}
	if entry.Timestamp != nil {
		record["timestamp"] = marshalTranscriptString(*entry.Timestamp)
	}
	return record
}

func (entry *transcriptEntry) transcriptRecord() map[string]json.RawMessage {
	record := maps.Clone(entry.record)
	if entry.parentUUID != stringValue(record["parentUuid"]) {
		record["parentUuid"] = marshalTranscriptString(entry.parentUUID)
	}
	return record
}

func marshalTranscriptString(value string) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}

func parseTranscriptDate(value json.RawMessage) (int64, bool) {
	date := stringValue(value)
	for _, layout := range [...]string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", time.DateOnly} {
		if timestamp, err := time.Parse(layout, date); err == nil {
			return timestamp.UnixMilli(), true
		}
	}
	return 0, false
}

// formatISOString 保留 JS Date 的 UTC、三位毫秒和扩展年份格式。
func formatISOString(t time.Time) string {
	t = t.UTC()
	year := t.Year()
	if year >= 0 && year <= 9999 {
		return t.Format("2006-01-02T15:04:05.000Z")
	}
	return fmt.Sprintf("%+07d%s", year, t.Format("-01-02T15:04:05.000Z"))
}

// 保留旧本地记录的简单文件名，阻止会话 ID 改写查找目录。
func isLocalSessionName(sessionID string) bool {
	return sessionID != "" && sessionID != "." && sessionID != ".." &&
		!strings.ContainsAny(sessionID, "/\\") && filepath.IsLocal(sessionID+".jsonl")
}

func projectSessionMessages(chain []*transcriptEntry, includeSystem bool, view types.SessionMessageView) []types.SessionMessage {
	messages := make([]types.SessionMessage, 0, len(chain))
	for _, entry := range chain {
		if shouldIncludeSessionMessage(entry, includeSystem, view) {
			messages = append(messages, toSessionMessage(entry))
		}
	}
	return messages
}

func toSubagentSessionMessage(entry *conversationEntry, sessionID string, metadata subagentMetadata) types.SessionMessage {
	if session := stringField(entry.record["sessionId"]); session != nil {
		sessionID = *session
	}
	return types.SessionMessage{
		Type:              types.SessionMessageType(entry.entryType),
		UUID:              entry.uuid,
		SessionID:         sessionID,
		Message:           slices.Clone(entry.message),
		ParentToolUseID:   metadata.parentToolUseID,
		ParentAgentID:     metadata.parentAgentID,
		IsAPIErrorMessage: apiErrorMessageMarker(entry),
		ToolUseResult:     toolUseResultProjection(entry),
		ToolResultMeta:    buildToolResultMeta(entry),
	}
}

// 本地和存储的元数据记录线格式相同，外部存储另外接收用于幂等追加的 UUID。
func appendSessionMetadata(ctx context.Context, sessionID, entryType, field, value string, options *types.SessionMutationOptions[SessionStore]) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if options == nil {
		options = &types.SessionMutationOptions[SessionStore]{}
	}
	makeEntry := func() SessionStoreEntry {
		timestamp := formatISOString(time.Now())
		return SessionStoreEntry{
			Type:      entryType,
			Timestamp: &timestamp,
			Extra:     map[string]json.RawMessage{"sessionId": marshalTranscriptString(sessionID), field: marshalTranscriptString(value)},
		}
	}
	if store := options.SessionStore; store != nil {
		projectKey, err := storeProjectKey(options.Dir)
		if err != nil {
			return err
		}
		entry := makeEntry()
		entryID := uuid.NewString()
		entry.UUID = &entryID
		return store.Append(ctx, storeMainKey(projectKey, sessionID), []SessionStoreEntry{entry})
	}
	for _, dir := range findSessionDirs(ctx, options.Dir, true) {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		filePath := filepath.Join(dir, sessionID+".jsonl")
		if _, err := os.Stat(filePath); err != nil {
			continue
		}
		raw, err := json.Marshal(makeEntry())
		if err != nil {
			return err
		}
		// 不以 O_CREATE 打开，避免并发删除时重新创建已移除的 transcript。
		file, err := os.OpenFile(filePath, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			continue
		}
		_, writeErr := file.Write(append(raw, '\n'))
		closeErr := file.Close()
		if writeErr == nil && closeErr == nil {
			return nil
		}
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	return fmt.Errorf("Session %s not found", sessionID)
}
