package feedback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// SubmitFeedbackParams 携带反馈内容和可选的关联信息。
type SubmitFeedbackParams struct {
	Content       string    // Content 是必填的反馈内容。
	SessionID     *string   // SessionID 将反馈与对应会话关联。
	Workdir       *string   // Workdir 是产生反馈时的工作目录。
	Include       *[]string // Include 是要随反馈提交的诊断路径。
	ImagePaths    *[]string // ImagePaths 是截图路径，CLI 最多接受 5 张。
	Email         *string   // Email 是联系邮箱。
	CallerVersion *string   // CallerVersion 缺省或为空时，CLI 使用自己的版本。
}

// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  IntegrationMode
// -------------------------------------------------------------------------
// IntegrationMode 是反馈遥测中上报的集成形态，支持宿主自定义字符串。
// Go 用具名字符串和常量保留 TS 字符串联合。启动子进程时设置对应的集成模式环境变量。
type IntegrationMode string

const (
	IntegrationModeQoderWork IntegrationMode = "qoder_work"
	IntegrationModeQuest     IntegrationMode = "quest"
)

// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  SubmitFeedbackOptions
// -------------------------------------------------------------------------
// SubmitFeedbackOptions 控制用于提交反馈的 CLI 进程。Timeout 用 Go duration 表达 TS 的毫秒值。
type SubmitFeedbackOptions struct {
	CLIPath         *string            // CLIPath 省略时自动发现 qodercli。
	Env             map[string]*string // Env 为 nil 时继承当前进程环境，nil 值对应 TS 的 undefined。
	Timeout         *time.Duration     // Timeout 默认 60 秒，对应 TS timeout 的 60000 毫秒。
	StorageDir      *string            // StorageDir 经 --storage-dir 传入，保持认证状态所在目录一致。
	IntegrationMode *IntegrationMode   // IntegrationMode 用于反馈的 ide_type。qoder_work 和 quest 分别上报为 QoderWork 和 Quest。
}

// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  SendHostActionEventOptions
// -------------------------------------------------------------------------
// SendHostActionEventOptions 描述备用 CLI 的启动路径、凭据和运行环境。
// Go 复用查询已经准备好的子进程环境，并以 time.Duration 表达退出超时。
type SendHostActionEventOptions struct {
	Auth    types.InternalAuthOptions
	Proxy   *string
	CLIPath string   // 查询的启动配置已解析本次提交使用的 CLI 入口。
	Env     []string // 查询传入已准备的 os/exec 启动环境。
	CWD     *string
	Timeout *time.Duration // 缺省为 125 秒。
}

// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  resolveHostActionStorageDir
// -------------------------------------------------------------------------
// 将动作结果关联保存在物化会话的临时目录之外。nil env 继承进程环境，显式环境的 nil 项对应 undefined。
func ResolveHostActionStorageDir(env map[string]*string) (string, error) {
	lookup := func(name string) (string, bool) {
		if env == nil {
			return os.LookupEnv(name)
		}
		if value := env[name]; value != nil {
			return *value, true
		}
		return "", false
	}
	if path, ok := lookup("QODERCLI_HOST_ACTION_STORAGE_DIR"); ok {
		return filepath.Abs(path)
	}
	if path, ok := lookup(core.SDK_CONFIG_DIR_ENV); ok {
		return filepath.Abs(path)
	}
	home, ok := lookup(core.SDK_CLI_HOME_ENV)
	if !ok {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", err
		}
	}
	name, ok := lookup(core.SDK_CONFIG_DIR_NAME_ENV)
	if !ok {
		name = core.SDK_CONFIG_DIR_NAME
	}
	if filepath.IsAbs(name) {
		return filepath.Abs(name)
	}
	return filepath.Abs(filepath.Join(home, name))
}

// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  sendHostActionEvent
// -------------------------------------------------------------------------
// ctx 约束本次备用提交。Go 用子进程上下文实施退出超时，通过 stdin 独自传输动作和凭据。
func SendHostActionEvent(ctx context.Context, event protocol.HostActionEvent, options SendHostActionEventOptions) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	cliPath := options.CLIPath
	cwd := ""
	if options.CWD != nil {
		cwd = *options.CWD
	}
	if cliPath == "" {
		var err error
		cliPath, err = core.ResolveProcessCLI(ctx, nil, cwd, options.Env)
		if err != nil {
			return err
		}
	}
	timeout := 125 * time.Second
	if options.Timeout != nil {
		timeout = *options.Timeout
	}
	args := []string{"feedback", "action", "send", "--json"}
	if options.Proxy != nil {
		args = append(args, "--proxy", *options.Proxy)
	}
	credential, err := resolveHostActionCredential(ctx, event, options.Auth, timeout)
	if err != nil {
		return err
	}
	env := options.Env
	if core.IsQoderWorkerRuntimePath(cliPath) {
		cliPath, err = core.PrepareQoderWorkerRuntimePath(cliPath, "")
		if err != nil {
			return err
		}
		if env == nil {
			env = os.Environ()
		}
		env = append(slices.Clone(env), core.WorkerRuntimeAssetRootEnv+"="+filepath.Dir(cliPath))
	}
	var payload any = event
	if credential != nil {
		payload = struct {
			Event      protocol.HostActionEvent `json:"event"`
			Credential *hostActionCredential    `json:"credential"`
		}{Event: event, Credential: credential}
	}
	wire, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	command := cliPath
	// 原生 CLI 按子进程的 PATH 查找，脚本通过宿主 Node 执行。
	if core.IsScriptFile(command) {
		args = append([]string{command}, args...)
		command = "node"
	} else {
		command, err = utils.ChildProcessExecutable(command, cwd, env)
		if err != nil {
			return err
		}
	}
	processCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(processCtx, command, args...)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(append(wire, '\n'))
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if processCtx.Err() != nil {
			return errors.New("Host action fallback timed out")
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if code := exit.ExitCode(); code >= 0 {
				return fmt.Errorf("Host action fallback exited with %d", code)
			}
			return fmt.Errorf("Host action fallback exited with %s", exit.ProcessState)
		}
		return err
	}
	return nil
}

type hostActionCredential struct {
	Type      string   `json:"type"`
	Token     string   `json:"token"`
	ExpiresAt *float64 `json:"expiresAt,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  resolveHostActionCredential
// -------------------------------------------------------------------------
// 作业令牌回调的上下文与 Promise.race 一样独立于随后启动的 CLI。超时后不等待宿主回调退出。
func resolveHostActionCredential(ctx context.Context, event protocol.HostActionEvent, auth types.InternalAuthOptions, timeout time.Duration) (*hostActionCredential, error) {
	if auth == nil {
		return nil, nil
	}
	if auth.Type() == "serviceAccount" {
		return nil, errors.New("Host actions are not supported for Service Account authentication")
	}
	var fetch types.FetchJobToken
	switch value := auth.(type) {
	case types.JobTokenAuthOptions:
		fetch = value.FetchJobToken
	case *types.JobTokenAuthOptions:
		fetch = value.FetchJobToken
	default:
		return nil, nil
	}
	authErr := errors.New("Host action authentication failed")
	if fetch == nil {
		return nil, authErr
	}
	requestCtx, cancel := context.WithTimeout(ctx, min(timeout, 30*time.Second))
	defer cancel()
	request := types.JobTokenRequest{
		RequestID: uuid.NewString(),
		Reason:    types.JobTokenReasonInitial,
		SessionID: &event.SessionID,
	}
	future, complete := utils.NewFuture[*types.JobTokenResult]()
	go func() {
		result, err := fetch(requestCtx, request)
		complete(result, err)
	}()
	result, err := future.Await(requestCtx)
	if err != nil || result == nil || strings.Trim(result.Token, utils.ECMAScriptWhitespace) == "" ||
		result.ExpiresAt != nil && (math.IsNaN(*result.ExpiresAt) || math.IsInf(*result.ExpiresAt, 0) || *result.ExpiresAt <= float64(time.Now().UnixMilli())) {
		// 宿主回调失败可能包含凭据详情；保留统一错误文案。
		return nil, authErr
	}
	return &hostActionCredential{
		Type:      auth.Type(),
		Token:     result.Token,
		ExpiresAt: result.ExpiresAt,
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  submitFeedback
// -------------------------------------------------------------------------
// SubmitFeedback 为每次反馈启动一个 qodercli 进程，无需活跃查询。
// ctx 约束本次提交任务。CLI 拒绝或内容缺失时由 FeedbackResult 携带失败详情。
// 主进程负责超时及容量限制。Windows 脚本入口由 Node 执行。
func SubmitFeedback(ctx context.Context, params SubmitFeedbackParams, options *SubmitFeedbackOptions) (types.FeedbackResult, error) {
	if params.Content == "" {
		return types.FeedbackResult{Success: false, Message: "Feedback content is required"}, nil
	}
	if err := context.Cause(ctx); err != nil {
		return types.FeedbackResult{}, err
	}
	if options == nil {
		options = &SubmitFeedbackOptions{}
	}
	timeout := 60 * time.Second
	if options.Timeout != nil {
		timeout = *options.Timeout
	}
	if timeout < 0 {
		return types.FeedbackResult{}, errors.New("feedback timeout must be non-negative")
	}
	args := []string{"feedback", "-c", params.Content, "--json"}
	if options.StorageDir != nil && *options.StorageDir != "" {
		args = append(args, "--storage-dir", *options.StorageDir)
	}
	if params.SessionID != nil && *params.SessionID != "" {
		args = append(args, "-s", *params.SessionID)
	}
	if params.Workdir != nil && *params.Workdir != "" {
		args = append(args, "--workdir", *params.Workdir)
	}
	if params.Email != nil && *params.Email != "" {
		args = append(args, "--email", *params.Email)
	}
	if params.Include != nil {
		for _, path := range *params.Include {
			args = append(args, "--include", path)
		}
	}
	if params.ImagePaths != nil {
		for _, path := range *params.ImagePaths {
			args = append(args, "--images", path)
		}
	}
	if params.CallerVersion != nil && *params.CallerVersion != "" {
		args = append(args, "--caller-version", *params.CallerVersion)
	}
	if options.IntegrationMode != nil && *options.IntegrationMode != "" {
		ideType := string(*options.IntegrationMode)
		switch *options.IntegrationMode {
		case IntegrationModeQoderWork:
			ideType = "QoderWork"
		case IntegrationModeQuest:
			ideType = "Quest"
		}
		args = append(args, "--ide-type", ideType)
	}

	var env []string
	if options.Env != nil {
		env = make([]string, 0, len(options.Env))
		for name, value := range options.Env {
			if value != nil {
				env = append(env, name+"="+*value)
			}
		}
	}
	cliPath, err := core.ResolveProcessCLI(ctx, options.CLIPath, "", env)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return types.FeedbackResult{}, cause
		}
		return types.FeedbackResult{Success: false, Message: err.Error()}, nil
	}
	var processCtx context.Context
	var cancel context.CancelFunc
	if timeout == 0 { // Node execFile 的 0 表示不限时。
		processCtx, cancel = context.WithCancel(ctx)
	} else {
		processCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	command := cliPath
	if core.IsScriptFile(cliPath) {
		command = "node"
		args = append([]string{cliPath}, args...)
	}
	executable, err := utils.ChildProcessExecutable(command, "", env)
	if err != nil {
		return types.FeedbackResult{Success: false, Message: err.Error()}, nil
	}
	cmd := exec.CommandContext(processCtx, executable, args...)
	stdout, stderr := feedbackOutput{onLimit: cancel}, feedbackOutput{onLimit: cancel}
	cmd.Env, cmd.Stdout, cmd.Stderr = env, &stdout, &stderr
	cmd.WaitDelay = 250 * time.Millisecond
	runErr := cmd.Run()
	if err := context.Cause(ctx); err != nil {
		return types.FeedbackResult{}, err
	}
	trimmed := strings.Trim(stdout.buffer.String(), utils.ECMAScriptWhitespace)
	if trimmed != "" {
		var decoded any
		if json.Unmarshal([]byte(trimmed), &decoded) == nil && decoded != nil {
			response, _ := decoded.(map[string]any)
			success := utils.JSONTruthy(response["success"])
			message, _ := response["message"].(string)
			if success && message == "" {
				message = "Feedback submitted successfully"
			}
			if !success {
				if rejected, ok := response["error"].(string); ok && rejected != "" {
					message = rejected
				}
				if message == "" {
					message = "Failed to submit feedback"
				}
			}
			var requestID *string
			if id, ok := response["request_id"].(string); ok {
				requestID = &id
			}
			return types.FeedbackResult{
				Success:   success,
				Message:   message,
				RequestID: requestID,
			}, nil
		}
	}
	switch {
	case stdout.exceeded:
		return types.FeedbackResult{Success: false, Message: "stdout maxBuffer length exceeded"}, nil
	case stderr.exceeded:
		return types.FeedbackResult{Success: false, Message: "stderr maxBuffer length exceeded"}, nil
	case errors.Is(processCtx.Err(), context.DeadlineExceeded):
		return types.FeedbackResult{Success: false, Message: "Feedback submission timed out"}, nil
	case runErr != nil:
		message := runErr.Error()
		if detail := strings.TrimSpace(stderr.buffer.String()); detail != "" {
			message += "\n" + detail
		}
		return types.FeedbackResult{Success: false, Message: message}, nil
	default:
		if trimmed == "" {
			trimmed = "Feedback submitted successfully"
		}
		return types.FeedbackResult{Success: true, Message: trimmed}, nil
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/feedback.ts  submitFeedback
// -------------------------------------------------------------------------
// 用有界写入器承接 execFile.maxBuffer。达到 1 MiB 后保留已收集输出并取消子进程。
type feedbackOutput struct {
	buffer   bytes.Buffer
	onLimit  context.CancelFunc
	exceeded bool
}

func (output *feedbackOutput) Write(data []byte) (int, error) {
	const maxBuffer = 1024 * 1024
	remaining := maxBuffer - output.buffer.Len()
	if len(data) <= remaining {
		return output.buffer.Write(data)
	}
	_, _ = output.buffer.Write(data[:remaining])
	output.exceeded = true
	output.onLimit()
	return len(data), nil
}
