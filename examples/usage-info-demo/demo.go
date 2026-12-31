package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

// -------------------------------------------------------------------------
// TS 适配层: examples/usage-info-demo/demo.mjs  noPrompt
// -------------------------------------------------------------------------
// 输入等待查询取消，期间可发出配额控制请求。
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
	usage, err := q.GetUsageInfo(ctx)
	if err != nil {
		return err
	}
	output := json.NewEncoder(os.Stdout)
	output.SetIndent("", "  ")
	return output.Encode(usage)
}
