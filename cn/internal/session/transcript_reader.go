package session

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"unicode/utf8"

	"golang.org/x/text/encoding/unicode"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

const parseYieldBytes = 512 * 1024

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcriptReader.ts  parseTranscriptBuffer
// -------------------------------------------------------------------------
// 按完整行解码，沿用 ECMAScript 的 Unicode 空白处理。ctx 取消整个解析任务，
// 定期让出调度器以承接 TS 的 setImmediate，损坏行不会中断后续记录。
// 对象解析成保留原始字段的 map，其他合法值保持 RawMessage，null 使用 nil。
func parseTranscriptBuffer(ctx context.Context, content []byte, onEntry func(any)) error {
	nextYieldOffset := parseYieldBytes
	for offset := 0; offset < len(content); {
		if offset >= nextYieldOffset {
			runtime.Gosched()
			nextYieldOffset = offset + parseYieldBytes
		}
		if err := context.Cause(ctx); err != nil {
			return err
		}
		end := len(content)
		if newline := bytes.IndexByte(content[offset:], '\n'); newline >= 0 {
			end = offset + newline
		}
		line := bytes.Trim(content[offset:end], utils.ECMAScriptWhitespace)
		offset = end + 1
		if len(line) == 0 {
			continue
		}
		line = decodeTranscriptUTF8(line)
		switch {
		case line[0] == '{':
			var entry map[string]json.RawMessage
			if json.Unmarshal(line, &entry) == nil {
				onEntry(entry)
			}
		case bytes.Equal(line, []byte("null")):
			onEntry(nil)
		case json.Valid(line):
			onEntry(json.RawMessage(line))
		}
	}
	return context.Cause(ctx)
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcriptReader.ts  parseTranscriptBuffer
// -------------------------------------------------------------------------
// Node 文件和缓冲区解码按 UTF-8 最大子部分规则替换无效字节。
func decodeTranscriptUTF8(content []byte) []byte {
	if utf8.Valid(content) {
		return content
	}
	decoded, _ := unicode.UTF8.NewDecoder().Bytes(content)
	return decoded
}
