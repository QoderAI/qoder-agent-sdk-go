package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

// -------------------------------------------------------------------------
// TS 适配层: examples/byok-validation-demo/demo.mjs  noPrompt
// -------------------------------------------------------------------------
// 在输入等待时通过查询句柄完成 BYOK 操作。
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
	input := qoder.BYOKModelValidationInput{
		Provider: envOr("BYOK_PROVIDER", "openai"),
		Model:    envOr("BYOK_MODEL", "gpt-4o"),
		APIKey:   envOr("BYOK_API_KEY", "demo-fake-key"),
		URL:      optionalEnv("BYOK_URL"),
		Style:    optionalEnv("BYOK_STYLE"),
	}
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
	providers, err := q.ListByokProviders(ctx)
	if err != nil {
		return err
	}
	fmt.Println("可用 BYOK 供应商")
	if providers == nil {
		fmt.Println("当前运行时未返回目录")
	}
	for _, provider := range providers {
		count := 0
		for _, modelType := range provider.Types {
			count += len(modelType.Models)
		}
		fmt.Printf("%s (%d 个模型)\n", provider.Key, count)
	}
	fmt.Printf("验证 %s/%s\n", input.Provider, input.Model)
	accepted, err := q.ValidateByokModel(ctx, input)
	if err != nil {
		return err
	}
	switch {
	case accepted == nil:
		fmt.Println("当前运行时未提供校验结果")
	case *accepted:
		fmt.Println("验证通过")
	default:
		fmt.Println("模型或密钥验证失败")
	}
	return nil
}

func envOr(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}
	return fallback
}

func optionalEnv(name string) *string {
	if value, ok := os.LookupEnv(name); ok {
		return &value
	}
	return nil
}
