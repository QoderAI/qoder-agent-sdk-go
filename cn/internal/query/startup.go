package query

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

const startupCloseTimeoutBufferMs = 1_000

// -------------------------------------------------------------------------
// TS 适配层: src/query/startup.ts  WarmQuery
// -------------------------------------------------------------------------
// WaitClosed 对应 AsyncDisposable 等待资源释放的入口。
// Query 复用常规查询的 Prompt 联合类型。
type WarmQuery interface {
	Query(Prompt) (QueryHandle, error) // Query 提交提示词并返回已经预热的会话。已关闭或已激活时返回错误。
	Close()                            // Close 发起关闭，丢弃尚未使用的提示词。
	WaitClosed(context.Context) error  // WaitClosed 等待会话清理。ctx 只约束本次等待。
}

type StartupParams struct {
	Options             Options
	InitializeTimeoutMs *float64 // InitializeTimeoutMs 是初始化等待预算，默认为 60 秒。
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/startup.ts  PromptGate
// -------------------------------------------------------------------------
// resolvePrompt 完成 prompt 的 Future，其一次性完成状态兼作 TS 的 settled。
// 初始化时即安装迭代器；激活前不产生输入。丢弃未激活的提示词产生 EOF。
type promptGate struct {
	resolvePrompt func(Prompt)
	prompt        *utils.Future[Prompt]

	// Go 的 Next 跨调用保存 TS 异步生成器 yield* 正在读取的迭代器。
	stream UserMessages
}

func newPromptGate() *promptGate {
	f, complete := utils.NewFuture[Prompt]()
	return &promptGate{
		resolvePrompt: func(prompt Prompt) { complete(prompt, nil) },
		prompt:        f,
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/startup.ts  PromptGate[Symbol.asyncIterator]
// -------------------------------------------------------------------------
// ctx 约束本次读取。文本分支复用 query.go 的单条消息迭代器。
func (g *promptGate) Next(ctx context.Context) (types.SDKUserMessage, error) {
	if g.stream == nil {
		prompt, err := g.prompt.Await(ctx)
		if err != nil {
			return types.SDKUserMessage{}, err
		}
		switch p := prompt.(type) {
		case TextPrompt:
			g.stream = textInput(string(p), nil)
		case *TextPrompt:
			g.stream = textInput(string(*p), nil)
		case StreamPrompt:
			g.stream = p.Messages
		case *StreamPrompt:
			g.stream = p.Messages
		default:
			return types.SDKUserMessage{}, io.EOF
		}
	}
	return g.stream.Next(ctx)
}

func (g *promptGate) Close() error {
	if closer, ok := g.stream.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/startup.ts  WarmQueryImpl
// -------------------------------------------------------------------------
// Go 可并发激活和关闭。mu 保护 used 与 closed，closer 在 Close 与 WaitClosed 之间共享清理结果。
type warmQueryImpl struct {
	used    bool
	closed  bool
	session QueryHandle
	gate    *promptGate

	mu     sync.Mutex
	closer *utils.AsyncCloser
}

func (w *warmQueryImpl) Query(prompt Prompt) (QueryHandle, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, errors.New("WarmQuery is closed")
	}
	if w.used {
		return nil, errors.New("WarmQuery can only be queried once")
	}
	if err := validatePrompt(prompt); err != nil {
		return nil, err
	}
	w.used = true
	w.gate.resolvePrompt(prompt)
	return w.session, nil
}

func (w *warmQueryImpl) beginClose() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	w.gate.resolvePrompt(nil)
}

func (w *warmQueryImpl) Close() {
	w.closer.Close()
}

func (w *warmQueryImpl) WaitClosed(ctx context.Context) error {
	return w.closer.WaitClosed(ctx)
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/startup.ts  startup
// -------------------------------------------------------------------------
// Startup 预热查询，等待初始化后返回可激活一次的会话。
// ctx 控制预热会话的生命周期。InitializeTimeoutMs 独立约束初始化等待。
// 初始化失败时会尝试在单独的时限内等待清理，并返回原错误。
func Startup(ctx context.Context, params *StartupParams) (WarmQuery, error) {
	if params == nil {
		params = &StartupParams{}
	}
	timeoutMs := 60_000.0
	if params.InitializeTimeoutMs != nil {
		timeoutMs = *params.InitializeTimeoutMs
	}
	if math.IsNaN(timeoutMs) || math.IsInf(timeoutMs, 0) || timeoutMs <= 0 {
		return nil, errors.New("initializeTimeoutMs must be a positive finite number")
	}
	if params.Options.ExperimentalCloudAgent != nil {
		return nil, errors.New("startup is not supported by the experimental Cloud Agent runtime")
	}
	gate := newPromptGate()
	session, err := Query(ctx, QueryParams{Prompt: StreamPrompt{Messages: gate}, Options: params.Options})
	if err != nil {
		return nil, err
	}
	warm := &warmQueryImpl{session: session, gate: gate}
	warm.closer = utils.NewAsyncCloser(warm.beginClose, session.Close)
	timeoutErr := fmt.Errorf("Qoder Agent SDK startup timed out after %gms while waiting for qodercli initialization. Check authentication and network connectivity, then retry.", timeoutMs)
	waitCtx, cancel := context.WithTimeoutCause(ctx, utils.TimerDelayMillis(timeoutMs), timeoutErr)
	_, err = session.InitializationResult(waitCtx)
	cancel()
	if err == nil {
		return warm, nil
	}
	closeGraceMs := 2000.0
	if v := params.Options.CloseGraceMs; v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) {
		closeGraceMs = max(0, *v)
	}
	cleanupCtx, stop := context.WithTimeout(context.Background(), utils.TimerDelayMillis(closeGraceMs+startupCloseTimeoutBufferMs))
	defer stop()
	_ = warm.WaitClosed(cleanupCtx)
	return nil, err
}
