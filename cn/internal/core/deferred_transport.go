package core

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/core/deferred-transport.ts  PendingAction
// -------------------------------------------------------------------------
// endInput 区分联合类型的两个分支，data 保存 write 分支的字符串。
type pendingAction struct {
	endInput bool
	data     string
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/deferred-transport.ts  DeferredTransport
// -------------------------------------------------------------------------
// 两个 Future 分别等待底层实例创建和启动。Close 可在实例创建后立即关闭底层，
// 上下文取消用于结束仍在加载历史的 bootstrap。CloseOnce 共享关闭与清理的结果。
type deferredTransport struct {
	transport        Transport
	bootstrapPromise *utils.Future[Transport]
	pending          []pendingAction
	closed           bool
	closePromise     utils.CloseOnce
	bootstrap        func(context.Context) (Transport, func() error, error)
	cleanup          func() error
	cleanupPromise   utils.CloseOnce

	mu                    sync.Mutex
	initializationPromise *utils.Future[struct{}]
	cancelBootstrap       context.CancelFunc
	ready                 bool // 待传输动作排空后才接收直写。
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/deferred-transport.ts  DeferredTransport.constructor
// -------------------------------------------------------------------------
// bootstrap 的 context 约束初始化任务，返回值分别交付传输、资源清理函数和启动错误。
func NewDeferredTransport(bootstrap func(context.Context) (Transport, func() error, error)) Transport {
	return &deferredTransport{bootstrap: bootstrap}
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/deferred-transport.ts  DeferredTransport.initialize
// -------------------------------------------------------------------------
// 首次调用从 ctx 派生初始化任务。每次调用都按自己的 ctx 等待同一初始化结果。
func (t *deferredTransport) Initialize(ctx context.Context) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return t.Close()
	}
	if t.initializationPromise == nil {
		workCtx, cancel := context.WithCancel(ctx)
		t.cancelBootstrap = cancel
		bootstrap := t.getTransport(workCtx)
		t.initializationPromise = utils.StartFuture(workCtx, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, t.initialize(ctx, bootstrap)
		})
	}
	initialization := t.initializationPromise
	t.mu.Unlock()
	_, err := initialization.Await(ctx)
	return err
}

func (t *deferredTransport) initialize(ctx context.Context, bootstrap *utils.Future[Transport]) (err error) {
	transport, err := bootstrap.Await(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil && ctx.Err() == nil {
			_ = t.runCleanup()
		}
	}()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := transport.Initialize(ctx); err != nil {
		return err
	}
	for {
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			return context.Canceled
		}
		actions := t.pending
		t.pending = nil
		if len(actions) == 0 {
			t.ready = true
			t.mu.Unlock()
			return nil
		}
		t.mu.Unlock()
		for _, action := range actions {
			if action.endInput {
				transport.EndInput()
			} else if err := transport.Write(action.data); err != nil {
				return err
			}
		}
	}
}

func (t *deferredTransport) Write(data string) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return errors.New("Transport has been closed")
	}
	if !t.ready {
		t.pending = append(t.pending, pendingAction{data: data})
		t.mu.Unlock()
		return nil
	}
	transport := t.transport
	t.mu.Unlock()
	return transport.Write(data)
}

func (t *deferredTransport) Close() error {
	return t.closePromise.Do(func() error {
		t.mu.Lock()
		t.closed = true
		t.pending = nil
		if t.cancelBootstrap != nil {
			t.cancelBootstrap()
		}
		bootstrap := t.bootstrapPromise
		t.mu.Unlock()
		return t.performClose(bootstrap)
	})
}

func (t *deferredTransport) IsReady() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.closed && t.ready && t.transport.IsReady()
}

func (t *deferredTransport) ReadMessages() StdoutMessages {
	return &deferredTransportReader{owner: t}
}

func (t *deferredTransport) EndInput() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	if !t.ready {
		t.pending = append(t.pending, pendingAction{endInput: true})
		t.mu.Unlock()
		return
	}
	transport := t.transport
	t.mu.Unlock()
	transport.EndInput()
}

// getTransport 在持有 mu 时发起一次 bootstrap。
func (t *deferredTransport) getTransport(ctx context.Context) *utils.Future[Transport] {
	t.bootstrapPromise = utils.StartFuture(ctx, func(ctx context.Context) (Transport, error) {
		transport, cleanup, err := t.bootstrap(ctx)
		if err != nil {
			return nil, err
		}
		t.mu.Lock()
		t.transport, t.cleanup = transport, cleanup
		t.mu.Unlock()
		return transport, nil
	})
	return t.bootstrapPromise
}

func (t *deferredTransport) performClose(bootstrap *utils.Future[Transport]) error {
	if bootstrap == nil {
		return nil
	}
	transport, err := bootstrap.Await(context.Background())
	if err != nil {
		return nil
	}
	closeErr := transport.Close()
	return errors.Join(closeErr, t.runCleanup())
}

func (t *deferredTransport) runCleanup() error {
	return t.cleanupPromise.Do(func() error {
		if t.cleanup != nil {
			return t.cleanup()
		}
		return nil
	})
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/deferred-transport.ts  DeferredTransport.readMessages
// -------------------------------------------------------------------------
// Go 的拉取迭代器保留 yield* 的底层读取器，单次读取取消不会提前清理共享传输。
type deferredTransportReader struct {
	owner  *deferredTransport
	reader StdoutMessages
}

func (r *deferredTransportReader) Next(ctx context.Context) (protocol.StdoutMessage, error) {
	if r.reader == nil {
		if err := r.owner.Initialize(ctx); err != nil {
			return nil, err
		}
		r.owner.mu.Lock()
		closed, transport := r.owner.closed, r.owner.transport
		r.owner.mu.Unlock()
		if closed {
			return nil, io.EOF
		}
		r.reader = transport.ReadMessages()
	}
	message, err := r.reader.Next(ctx)
	if err != nil && (ctx.Err() == nil || errors.Is(err, io.EOF)) {
		if cleanupErr := r.owner.runCleanup(); cleanupErr != nil {
			if errors.Is(err, io.EOF) {
				return nil, cleanupErr
			}
			return nil, errors.Join(err, cleanupErr)
		}
	}
	return message, err
}
