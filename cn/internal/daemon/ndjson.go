package daemon

import "bytes"

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/ndjson.ts  escapeJsonLineSeparators, readNdjsonLines
// -------------------------------------------------------------------------
// Go 的原始 JSON 片段可含 U+2028/U+2029。兼容将这两个字符视为换行的 CLI 读取器。
func escapeJSONLineSeparators(line []byte) []byte {
	if bytes.Contains(line, []byte("\u2028")) {
		line = bytes.ReplaceAll(line, []byte("\u2028"), []byte(`\u2028`))
	}
	if bytes.Contains(line, []byte("\u2029")) {
		line = bytes.ReplaceAll(line, []byte("\u2029"), []byte(`\u2029`))
	}
	return line
}

// ndjsonLines 按字节拼接跨 Read 的片段，保留被切开的 UTF-8 字符。只有 LF 结束一行。
type ndjsonLines struct{ buffered []byte }

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/ndjson.ts  readNdjsonLines
// -------------------------------------------------------------------------
// part 是 TS 输入流的一段；末尾的 deliver 代替逐行 yield，逐帧传回下游错误。
func (lines *ndjsonLines) accept(part []byte, deliver func([]byte) error) error {
	for len(part) > 0 {
		before, after, found := bytes.Cut(part, []byte{'\n'})
		size := len(lines.buffered) + len(before)
		// -------------------------------------------------------------------------
		// TS 适配层: src/core/bounded-line-transform.ts  BoundedLineTransform._transform
		// -------------------------------------------------------------------------
		// Go 的读侧按段累加已缓冲字节，超过限制时立即终止连接。
		// 该校验目前随 NDJSON 解帧实现，daemon 对 core 的导入会形成循环。
		if size > maxFrameBytes {
			return &FrameLimit{
				Direction:   "output",
				Limit:       maxFrameBytes,
				ActualBytes: size,
				Source:      "SDK daemon output",
			}
		}
		lines.buffered = append(lines.buffered, before...)
		if !found {
			break
		}
		if err := deliver(bytes.TrimSuffix(lines.buffered, []byte{'\r'})); err != nil {
			return err
		}
		lines.buffered = lines.buffered[:0]
		part = after
	}
	return nil
}
