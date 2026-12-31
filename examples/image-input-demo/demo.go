package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

const fallbackPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8/5+hHgAHggJ/PchI7wAAAABJRU5ErkJggg=="

var mimeByExtension = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

func resolveImageSource(arg string) (json.RawMessage, string, error) {
	kind, mediaType, data := "base64", "image/png", fallbackPNGBase64
	lower := strings.ToLower(arg)
	switch {
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		address, err := url.Parse(arg)
		if err != nil || address.Host == "" {
			return nil, "", errors.New("请输入完整的 HTTP(S) 图片 URL")
		}
		raw, err := json.Marshal(map[string]string{"type": "url", "url": address.String()})
		return raw, "source=url origin=" + address.Scheme + "://" + address.Host, err
	case arg != "":
		mediaType = mimeByExtension[strings.ToLower(filepath.Ext(arg))]
		if mediaType == "" {
			return nil, "", fmt.Errorf("不支持的图片扩展名 %q", filepath.Ext(arg))
		}
		bytes, err := os.ReadFile(arg)
		if err != nil {
			return nil, "", err
		}
		data = base64.StdEncoding.EncodeToString(bytes)
	}
	raw, err := json.Marshal(map[string]string{
		"type":       kind,
		"media_type": mediaType,
		"data":       data,
	})
	return raw, fmt.Sprintf("source=base64 media_type=%s base64_bytes=%d", mediaType, len(data)), err
}

// -------------------------------------------------------------------------
// TS 适配层: examples/image-input-demo/demo.mjs  messages
// -------------------------------------------------------------------------
// Go 用单元素切片实现 UserMessages，io.EOF 表示输入结束。
type messages []qoder.SDKUserMessage

func (m *messages) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	if err := ctx.Err(); err != nil {
		return qoder.SDKUserMessage{}, err
	}
	if len(*m) == 0 {
		return qoder.SDKUserMessage{}, io.EOF
	}
	next := (*m)[0]
	*m = (*m)[1:]
	return next, nil
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := os.Args[1:]
	if len(args) > 2 {
		log.Fatal("用法: go run ./examples/image-input-demo [图片文件或 URL] [提示词]")
	}
	var image string
	prompt := "用一句话描述这张图片。"
	if len(args) > 0 {
		image = args[0]
	}
	if len(args) > 1 {
		prompt = args[1]
	}
	if err := run(ctx, image, prompt); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, image, prompt string) (err error) {
	source, description, err := resolveImageSource(image)
	if err != nil {
		return err
	}
	fmt.Println(description)
	input := messages{{Message: qoder.MessageParam{
		Role: "user",
		Content: protocol.BlocksContent{
			{Type: "image", Source: source},
			{Type: "text", Text: &prompt},
		},
	}}}
	turns := 1
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: &input},
		Options: qoder.Options{Auth: qoder.QodercliAuth(), MaxTurns: &turns},
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	for {
		msg, err := q.Next(ctx)
		if errors.Is(err, io.EOF) {
			return errors.New("查询流未返回图片分析结果")
		}
		if err != nil {
			return err
		}
		switch msg := msg.(type) {
		case *qoder.SDKAssistantMessage:
			for _, block := range msg.Message.Content {
				if block.Type == "text" && block.Text != nil {
					fmt.Print(*block.Text)
				}
			}
		case *qoder.SDKResultSuccess:
			if msg.IsError {
				return fmt.Errorf("图片查询失败: %s", msg.Result)
			}
			fmt.Println("\n[result] success")
			return nil
		case *qoder.SDKResultError:
			return fmt.Errorf("图片查询失败 (%s): %v", msg.Subtype, msg.Errors)
		}
	}
}
