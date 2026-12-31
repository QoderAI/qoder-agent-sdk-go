package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: examples/memory-runtime-state-demo/demo.mjs  noInput
// -------------------------------------------------------------------------
// 空输入流只执行初始化和记忆加载。Next 的 context 由查询负责。
type noInput struct{}

func (noInput) Next(context.Context) (qoder.SDKUserMessage, error) {
	return qoder.SDKUserMessage{}, io.EOF
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) (err error) {
	sdkRoot, err := os.Getwd()
	if err != nil {
		return err
	}
	cliPath := strings.TrimSpace(os.Getenv("QODERCLI_PATH"))
	if cliPath == "" {
		cliPath = filepath.Join(sdkRoot, "..", "qodercli", "packages", "cli", "dist", "index.js")
	}
	cliPath, err = filepath.Abs(cliPath)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	workspace := filepath.Join(home, ".qoder-test", "memory-runtime-states", "workspace")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		return err
	}
	fmt.Printf("SDK: %s\nCLI: %s\nWorkspace: %s\n", sdkRoot, cliPath, workspace)

	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()
	options := qoder.Options{
		Auth:                     qoder.QodercliAuth(),
		CWD:                      &workspace,
		PathToQoderCLIExecutable: &cliPath,
	}
	switch strings.ToLower(filepath.Ext(cliPath)) {
	case ".js", ".mjs", ".cjs":
		node := "node"
		options.Executable = &node
	}
	options.Memory = qoder.DisabledMemoryOptions{}
	if err := checkMemory(ctx, options, "empty memory", nil); err != nil {
		return err
	}
	fmt.Println("✓ DisabledMemoryOptions{} 不启用 SDK Memory")

	disabled := false
	cases := []struct {
		name   string
		memory qoder.NativeMemoryOptions
		roots  []string
	}{
		{
			name:   "native default",
			memory: qoder.NativeMemoryOptions{},
			roots:  []string{"user", "project"},
		},
		{
			name:   "native project-only",
			memory: qoder.NativeMemoryOptions{UserScope: &disabled},
			roots:  []string{"project"},
		},
		{
			name:   "native user-only",
			memory: qoder.NativeMemoryOptions{ProjectScope: &disabled},
			roots:  []string{"user"},
		},
	}
	for _, test := range cases {
		options.Memory = test.memory
		if err := checkMemory(ctx, options, test.name, test.roots); err != nil {
			return err
		}
		fmt.Printf("✓ %s roots=%v\n", test.name, test.roots)
	}

	if err := checkBothScopesDisabled(ctx, options); err != nil {
		return err
	}
	fmt.Println("✓ SDK native 同时关闭 PROJECT + USER 会提示改用 DisabledMemoryOptions{}")
	fmt.Println("✓ Dream 强制关闭由 CLI 状态 Demo 验证。SDK 初始化协议当前不返回 Dream 字段。")
	fmt.Println("\nAll SDK Memory runtime state checks passed.")
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: examples/memory-runtime-state-demo/demo.mjs  initializationResult / onResult
// -------------------------------------------------------------------------
// Go 的初始化等待与结果回调并发完成。通过带缓冲的通道接收加载结果，不依赖回调和初始化响应的到达顺序。
func checkMemory(ctx context.Context, options qoder.Options, name string, expectedRoots []string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	consumption := make(chan qoder.MemoryConsumptionResult, 2)
	if native, ok := options.Memory.(qoder.NativeMemoryOptions); ok {
		native.Consumption = &qoder.NativeMemoryConsumptionOptions{
			OnResult: func(result qoder.MemoryConsumptionResult) error {
				select {
				case consumption <- result:
				default:
				}
				return nil
			},
		}
		options.Memory = native
	}
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: noInput{}},
		Options: options,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	initial, err := q.InitializationResult(ctx)
	if err != nil {
		return fmt.Errorf("%s initialization: %w", name, err)
	}
	if initial.Capabilities != nil && expectedRoots == nil {
		fmt.Printf("[initialize capabilities] %v\n", *initial.Capabilities)
	}
	if err := printJSON(name+" initialize.memory", initial.Memory); err != nil {
		return err
	}
	if expectedRoots == nil {
		if initial.Memory != nil {
			return errors.New("disabled Memory returned effective configuration")
		}
		return nil
	}
	if err := validateNativeMemory(initial.Memory, expectedRoots); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	select {
	case <-ctx.Done():
		return fmt.Errorf("%s consumption callback: %w", name, ctx.Err())
	case result := <-consumption:
		if err := printJSON(name+" consumption", result); err != nil {
			return err
		}
		if err := validateConsumption(result, expectedRoots); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if len(consumption) != 0 {
		return fmt.Errorf("%s received more than one initialization consumption result", name)
	}
	return nil
}

func validateNativeMemory(memory *qoder.EffectiveMemoryConfig, expectedRoots []string) error {
	if memory == nil || memory.Mode == nil || *memory.Mode != protocol.MemoryModeNative {
		return errors.New("initialization did not return native Memory configuration")
	}
	// Requester 在协议中是固定的 "sdk" 字面量。
	if !memory.GenerationEnabled || !memory.TurnCompleteEnabled || !memory.ConsumptionEnabled {
		return fmt.Errorf("unexpected native Memory defaults: %+v", memory)
	}
	roots := make([]string, len(memory.Roots))
	for i, root := range memory.Roots {
		roots[i] = root.ID
	}
	if !slices.Equal(roots, expectedRoots) {
		return fmt.Errorf("Memory roots = %v, want %v", roots, expectedRoots)
	}
	return nil
}

func validateConsumption(result qoder.MemoryConsumptionResult, expectedRoots []string) error {
	ids := make([]string, len(result.Files))
	for i, file := range result.Files {
		ids[i] = file.ID
		switch file.Status {
		case "loaded", "missing", "truncated":
		default:
			return fmt.Errorf("Memory file %q has unexpected status %q", file.ID, file.Status)
		}
	}
	if !slices.Equal(ids, expectedRoots) {
		return fmt.Errorf("consumption file IDs = %v, want %v", ids, expectedRoots)
	}
	return nil
}

func checkBothScopesDisabled(ctx context.Context, options qoder.Options) error {
	disabled := false
	options.Memory = qoder.NativeMemoryOptions{ProjectScope: &disabled, UserScope: &disabled}
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: noInput{}},
		Options: options,
	})
	if err == nil {
		return errors.Join(errors.New("native Memory accepted both scopes disabled"), q.Close())
	}
	const expected = "native mode requires at least one enabled scope; use memory: {} to disable SDK memory"
	if !strings.Contains(err.Error(), expected) {
		return fmt.Errorf("unexpected native Memory validation error: %w", err)
	}
	fmt.Printf("[native both scopes disabled error] %v\n", err)
	return nil
}

func printJSON(label string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	fmt.Printf("[%s] %s\n", label, data)
	return nil
}
