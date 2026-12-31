package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

func resolveModel(request qoder.ModelPolicyContext) (*qoder.ModelPolicyResult, error) {
	fmt.Printf("[resolveModel] purpose=%s turn=%d listed=%d\n", request.Purpose, request.TurnIndex, len(request.AvailableModels))
	for _, model := range request.AvailableModels {
		if model.Value == "performance" && (model.IsEnabled == nil || *model.IsEnabled) {
			return &qoder.ModelPolicyResult{Model: qoder.ModelPolicyModelID(model.Value)}, nil
		}
	}
	for _, model := range request.AvailableModels {
		if model.IsDefault != nil && *model.IsDefault && (model.IsEnabled == nil || *model.IsEnabled) {
			return &qoder.ModelPolicyResult{Model: qoder.ModelPolicyModelID(model.Value)}, nil
		}
	}
	return nil, errors.New("模型目录没有可用的 performance 或默认模型")
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	prompt := strings.Join(os.Args[1:], " ")
	if prompt == "" {
		prompt = "简要介绍当前项目。"
	}
	if err := run(ctx, prompt); err != nil {
		log.Fatal(err)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/model-policy-demo/demo.mjs  createDeferredInput
// -------------------------------------------------------------------------
// Startup 在提示词提交前完成握手，WarmQuery 收到提示词时再激活查询。
func run(ctx context.Context, prompt string) (err error) {
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()
	warm, err := qoder.Startup(ctx, &qoder.StartupParams{Options: qoder.Options{
		Auth:         qoder.QodercliAuth(),
		ResolveModel: resolveModel,
	}})
	if err != nil {
		return err
	}
	defer warm.Close()
	q, err := warm.Query(qoder.TextPrompt(prompt))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	for {
		msg, err := q.Next(ctx)
		if errors.Is(err, io.EOF) {
			return errors.New("查询流未返回模型结果")
		}
		if err != nil {
			return err
		}
		switch msg := msg.(type) {
		case *qoder.SDKSystemInitMessage:
			fmt.Println("[system/init]", msg.Model, msg.PermissionMode)
		case *qoder.SDKAssistantMessage:
			for _, block := range msg.Message.Content {
				if block.Type == "text" && block.Text != nil {
					fmt.Println(*block.Text)
				}
			}
		case *qoder.SDKResultSuccess:
			if msg.IsError {
				return fmt.Errorf("查询失败: %s", msg.Result)
			}
			fmt.Println("[result] success", msg.Result)
			return nil
		case *qoder.SDKResultError:
			return fmt.Errorf("查询失败 (%s): %v", msg.Subtype, msg.Errors)
		}
	}
}
