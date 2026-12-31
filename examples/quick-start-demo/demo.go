package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/quick-start-demo/demo.mjs  query
// -------------------------------------------------------------------------
// 沿用根 README 的查询生命周期。编辑示例使用临时工作目录里的 README。
func run(ctx context.Context) (err error) {
	cwd, err := os.MkdirTemp("", "qoder-quick-start-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(cwd)) }()
	readme := filepath.Join(cwd, "README.md")
	if err := os.WriteFile(readme, []byte("# 示例项目\n"), 0o600); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()

	mode := qoder.PermissionMode("acceptEdits")
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt: qoder.TextPrompt("查看当前目录，然后在 README.md 末尾追加一行 Hello World。"),
		Options: qoder.Options{
			Auth:           qoder.QodercliAuth(),
			CWD:            &cwd,
			Tools:          qoder.ToolNames{"Read", "Write", "Edit", "Glob", "Grep"},
			PermissionMode: &mode,
		},
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()

	for {
		message, err := q.Next(ctx)
		if errors.Is(err, io.EOF) {
			return errors.New("查询流未返回轮次结果")
		}
		if err != nil {
			return err
		}
		switch message := message.(type) {
		case *qoder.SDKAssistantMessage:
			for _, block := range message.Message.Content {
				switch block.Type {
				case "text":
					if block.Text != nil {
						fmt.Println(*block.Text)
					}
				case "tool_use":
					if block.Name != nil {
						fmt.Println("工具", *block.Name)
					}
				}
			}
		case *qoder.SDKResultSuccess:
			if message.IsError {
				return fmt.Errorf("查询失败: %s", message.Result)
			}
			content, err := os.ReadFile(readme)
			if err != nil {
				return err
			}
			text := strings.ReplaceAll(string(content), "\r\n", "\n")
			if !strings.Contains(text, "\nHello World\n") && !strings.HasSuffix(text, "\nHello World") {
				return errors.New("README.md 没有新增 Hello World")
			}
			fmt.Println("README.md 已添加 Hello World")
			return nil
		case *qoder.SDKResultError:
			return fmt.Errorf("查询失败 (%s): %v", message.Subtype, message.Errors)
		}
	}
}
