// Run with go run ./examples/rewind-edit-session-demo from the repository root.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
	"github.com/google/uuid"
)

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-session-demo/demo.mjs  createInput
// -------------------------------------------------------------------------
// 每轮只发送一条消息，再等待结果。缓冲通道承接异步迭代器，关闭通道表示输入结束。
type sessionInput chan qoder.SDKUserMessage

func createInput() sessionInput { return make(sessionInput, 1) }

func (input sessionInput) push(ctx context.Context, text, id string) error {
	message := qoder.SDKUserMessage{
		UUID: &id,
		Message: protocol.MessageParam{
			Role:    "user",
			Content: protocol.BlocksContent{{Type: "text", Text: &text}},
		},
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case input <- message:
		return nil
	}
}

func (input sessionInput) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	select {
	case <-ctx.Done():
		return qoder.SDKUserMessage{}, ctx.Err()
	case message, ok := <-input:
		if !ok {
			return qoder.SDKUserMessage{}, io.EOF
		}
		return message, nil
	}
}

type rewindQuery interface {
	Next(context.Context) (qoder.SDKMessage, error)
	Rewind(context.Context, string, *qoder.RewindOptions) (qoder.RewindResult, error)
	Close() error
}

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-session-demo/demo.mjs  drainToResult
// -------------------------------------------------------------------------
// Go 将成功和失败结果建模为两个类型，失败在这里转为可读错误。
func drainToResult(ctx context.Context, q rewindQuery) (*qoder.SDKResultSuccess, error) {
	for {
		message, err := q.Next(ctx)
		if errors.Is(err, io.EOF) {
			return nil, errors.New("query ended before a result message")
		}
		if err != nil {
			return nil, err
		}
		switch result := message.(type) {
		case *qoder.SDKResultError:
			return nil, fmt.Errorf("%s: %s", result.Subtype, strings.Join(result.Errors, "\n"))
		case *qoder.SDKResultSuccess:
			if result.IsError {
				return nil, fmt.Errorf("turn failed: %s", result.Result)
			}
			return result, nil
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-session-demo/demo.mjs  createQuery
// -------------------------------------------------------------------------
// ctx 控制会话生命周期。Go 使用指针表示可选设置，并直接传入每次会话所需的选项。
func createQuery(ctx context.Context, input sessionInput, cwd string, resume *string, enableFileCheckpointing bool, allowedTools []string) (rewindQuery, error) {
	permissionMode, model, maxTurns := qoder.PermissionMode("yolo"), "lite", 4
	options := qoder.Options{
		Auth:           qoder.QodercliAuth(),
		CWD:            &cwd,
		PermissionMode: &permissionMode,
		SettingSources: []qoder.SettingSourceFromOptions{},
		Model:          &model,
		MaxTurns:       &maxTurns,
		Resume:         resume,
		AllowedTools:   allowedTools,
	}
	if enableFileCheckpointing {
		options.EnableFileCheckpointing = &enableFileCheckpointing
	}
	if path := os.Getenv("QODERCLI_PATH"); path != "" {
		options.PathToQoderCLIExecutable = &path
	}
	return qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: input},
		Options: options,
	})
}

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-session-demo/demo.mjs  顶层用例
// -------------------------------------------------------------------------
// 将测试场景放在可执行函数内，以错误返回替代断言，并始终按查询、daemon、临时目录顺序清理。
func runSession(ctx context.Context, cwd string, output io.Writer,
	openQuery func(context.Context, sessionInput, string, *string, bool, []string) (rewindQuery, error),
	getMessages func(context.Context, string, *qoder.GetSessionMessagesOptions) ([]qoder.SessionMessage, error),
) error {
	file := filepath.Join(cwd, "branch.txt")
	firstInputID, originalInputID, editedInputID, resumedInputID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if err := os.WriteFile(file, []byte("BASE"), 0600); err != nil {
		return err
	}
	input := createInput()
	q, err := openQuery(ctx, input, cwd, nil, true, []string{"Write"})
	if err != nil {
		return err
	}
	defer func() {
		if q != nil {
			close(input)
			_ = q.Close()
		}
	}()
	fileContent := func(want string) error {
		got, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if string(got) != want {
			return fmt.Errorf("branch.txt contains %q, want %q", got, want)
		}
		return nil
	}
	writeTurn := func(content, id string) (*qoder.SDKResultSuccess, error) {
		prompt := fmt.Sprintf("Use only the Write tool to overwrite %s with exactly %s and no trailing newline. Do not use shell commands or any other file tool. Then briefly confirm completion.", file, content)
		if err := input.push(ctx, prompt, id); err != nil {
			return nil, err
		}
		result, err := drainToResult(ctx, q)
		if err != nil {
			return nil, err
		}
		return result, fileContent(content)
	}
	firstResult, err := writeTurn("KEEP", firstInputID)
	if err != nil {
		return fmt.Errorf("first turn: %w", err)
	}
	sessionID := firstResult.SessionID
	if sessionID == "" {
		return errors.New("first result did not contain a session ID")
	}
	if _, err := writeTurn("OLD", originalInputID); err != nil {
		return fmt.Errorf("original turn: %w", err)
	}
	scope, dryRun := qoder.RewindScope("both"), true
	preview, err := q.Rewind(ctx, originalInputID, &qoder.RewindOptions{Scope: &scope, DryRun: &dryRun})
	if err != nil {
		return fmt.Errorf("preview rewind: %w", err)
	}
	if preview.Status != "ready" || preview.RemovedMessageIDs == nil || !slices.Contains(*preview.RemovedMessageIDs, originalInputID) {
		return fmt.Errorf("expected rewind preview to remove %s, got status %s", originalInputID, preview.Status)
	}
	if err := fileContent("OLD"); err != nil {
		return fmt.Errorf("after preview: %w", err)
	}
	rewound, err := q.Rewind(ctx, originalInputID, &qoder.RewindOptions{Scope: &scope})
	if err != nil {
		return fmt.Errorf("rewind: %w", err)
	}
	if rewound.Status != "success" {
		return fmt.Errorf("rewind returned status %s", rewound.Status)
	}
	if err := fileContent("KEEP"); err != nil {
		return fmt.Errorf("after rewind: %w", err)
	}
	// The replacement is a new event and has its own UUID.
	if _, err := writeTurn("EDITED", editedInputID); err != nil {
		return fmt.Errorf("edited turn: %w", err)
	}
	close(input)
	err = q.Close()
	q = nil
	if err != nil {
		return err
	}

	resumedInput := createInput()
	resumed, err := openQuery(ctx, resumedInput, cwd, &sessionID, false, nil)
	if err != nil {
		return err
	}
	defer func() {
		if resumed != nil {
			close(resumedInput)
			_ = resumed.Close()
		}
	}()
	if err := resumedInput.push(ctx, "Continue this corrected conversation branch and reply with a short acknowledgement. Do not use tools.", resumedInputID); err != nil {
		return err
	}
	if _, err := drainToResult(ctx, resumed); err != nil {
		return fmt.Errorf("resumed turn: %w", err)
	}
	close(resumedInput)
	err = resumed.Close()
	resumed = nil
	if err != nil {
		return err
	}
	activeMessages, err := getMessages(ctx, sessionID, &qoder.GetSessionMessagesOptions{Dir: &cwd})
	if err != nil {
		return err
	}
	var activeUserMessageIDs []string
	for _, message := range activeMessages {
		if message.Type == "user" {
			activeUserMessageIDs = append(activeUserMessageIDs, message.UUID)
		}
	}
	for _, id := range []string{firstInputID, editedInputID, resumedInputID} {
		if !slices.Contains(activeUserMessageIDs, id) {
			return fmt.Errorf("active transcript is missing %s", id)
		}
	}
	if slices.Contains(activeUserMessageIDs, originalInputID) {
		return fmt.Errorf("original input %s is still active", originalInputID)
	}
	finalFileContent, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(map[string]any{
		"ok":                   true,
		"sessionId":            sessionID,
		"preview":              preview,
		"rewound":              rewound,
		"activeUserMessageIds": activeUserMessageIDs,
		"finalFileContent":     string(finalFileContent),
	})
}

func run(ctx context.Context) error {
	cwd, err := os.MkdirTemp("", "qoder-sdk-rewind-edit-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(cwd)
	defer qoder.ShutdownDaemon()
	return runSession(ctx, cwd, os.Stdout, createQuery, qoder.GetSessionMessages)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
