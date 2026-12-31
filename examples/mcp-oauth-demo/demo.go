package main

import (
	"context"
	"log"
	"time"
)

// -------------------------------------------------------------------------
// TS 适配层: examples/mcp-oauth-demo/demo.mjs  main
// -------------------------------------------------------------------------
// 同目录的入口统一运行 active-demo 的宿主驱动授权流程。
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := runDemo(ctx); err != nil {
		log.Fatal(err)
	}
}
