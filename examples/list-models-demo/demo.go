package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

// -------------------------------------------------------------------------
// TS 适配层: examples/list-models-demo/demo.mjs  noPrompt
// -------------------------------------------------------------------------
// 让会话等候输入，模型目录查询期间无需发送用户消息。
type idleInput struct{}

func (idleInput) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	<-ctx.Done()
	return qoder.SDKUserMessage{}, ctx.Err()
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) (err error) {
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: idleInput{}},
		Options: qoder.Options{Auth: qoder.QodercliAuth()},
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	if _, err := q.InitializationResult(ctx); err != nil {
		return err
	}

	// -------------------------------------------------------------------------
	// TS 适配层: examples/list-models-demo/demo.mjs  supportedModels
	// -------------------------------------------------------------------------
	// Go 使用 GetAvailableModels 查询运行时模型目录。
	models, err := q.GetAvailableModels(ctx, nil)
	if err != nil {
		return err
	}
	for _, model := range models {
		id := model.Value
		if model.ModelID != nil {
			id = *model.ModelID
		}
		var tags []string
		if model.IsDefault != nil && *model.IsDefault {
			tags = append(tags, "default")
		}
		if model.IsNew != nil && *model.IsNew {
			tags = append(tags, "new")
		}
		if model.Source != nil {
			tags = append(tags, string(*model.Source))
		}
		fmt.Printf("%s\t%s", id, model.DisplayName)
		if len(tags) > 0 {
			fmt.Printf(" [%s]", strings.Join(tags, ", "))
		}
		fmt.Println()
		if model.Description != "" {
			fmt.Println(" ", model.Description)
		}
	}
	return nil
}
