package utils

import (
	"context"
	"errors"
	"io"
	"math"
	"sync"
	"time"
)

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.request
// -------------------------------------------------------------------------
// TimerDelayMillis 按 Node 定时器的范围处理毫秒值，并在 Go 定时器中保留可表示的小数精度。
func TimerDelayMillis(ms float64) time.Duration {
	if math.IsNaN(ms) || ms < 1 || ms > math.MaxInt32 {
		return time.Millisecond
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.initialize
// -------------------------------------------------------------------------
// TS 适配层: src/daemon/global-daemon.ts  pendingDefault
// -------------------------------------------------------------------------
// Future 保存一次任务结果，允许多个等待方使用各自的 context。
type Future[T any] struct {
	done   chan struct{}
	result outcome[T]
}

type outcome[T any] struct {
	value T
	err   error
}

func NewFuture[T any]() (*Future[T], func(T, error) bool) {
	future := &Future[T]{done: make(chan struct{})}
	var completeOnce sync.Once
	return future, func(value T, err error) bool {
		completed := false
		completeOnce.Do(func() {
			future.result = outcome[T]{value: value, err: err}
			close(future.done)
			completed = true
		})
		return completed
	}
}

func CompletedFuture[T any](value T, err error) *Future[T] {
	future, complete := NewFuture[T]()
	complete(value, err)
	return future
}

func StartFuture[T any](workCtx context.Context, work func(context.Context) (T, error)) *Future[T] {
	future, complete := NewFuture[T]()
	go func() {
		value, err := work(workCtx)
		complete(value, err)
	}()
	return future
}

func (f *Future[T]) Done() <-chan struct{} { return f.done }

func (f *Future[T]) Await(ctx context.Context) (T, error) {
	var zero T
	if err := context.Cause(ctx); err != nil {
		return zero, err
	}
	select {
	case <-f.done:
		return f.result.value, f.result.err
	case <-ctx.Done():
		return zero, context.Cause(ctx)
	}
}

func AwaitWithTimeout[T any](ctx context.Context, future *Future[T], timeout time.Duration, timeoutErr error) (T, error) {
	waitCtx, cancel := context.WithTimeoutCause(ctx, timeout, timeoutErr)
	defer cancel()
	return future.Await(waitCtx)
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/push-queue.ts  PushQueue
// -------------------------------------------------------------------------
// PushQueue 的零值可用，生产者不等待消费者。每次 Next 单独取消等待。
// readResult 用一个结果通道表示 TS 的 readResolve 和 readReject。mu 保护并发读写。
// core 和 daemon 共享该异步适配，daemon 读取队列时无需反向导入 core。
type PushQueue[T any] struct {
	queue      []T
	readResult chan outcome[T]
	isDone     bool
	errorValue error

	mu sync.Mutex
}

func (q *PushQueue[T]) deliverLocked(result outcome[T]) {
	q.readResult <- result
	q.readResult = nil
}

func (q *PushQueue[T]) Push(value T) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.isDone {
		return
	}
	if q.readResult != nil {
		q.deliverLocked(outcome[T]{value: value})
		return
	}
	q.queue = append(q.queue, value)
}

func (q *PushQueue[T]) Fail(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.errorValue = err
	if q.readResult != nil {
		q.deliverLocked(outcome[T]{err: err})
	}
}

func (q *PushQueue[T]) End() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.isDone = true
	if q.readResult != nil {
		q.deliverLocked(outcome[T]{err: io.EOF})
	}
}

func (q *PushQueue[T]) Next(ctx context.Context) (T, error) {
	var zero T
	if err := context.Cause(ctx); err != nil {
		return zero, err
	}
	q.mu.Lock()
	if len(q.queue) != 0 {
		value := q.queue[0]
		q.queue[0] = zero
		q.queue = q.queue[1:]
		if len(q.queue) == 0 {
			q.queue = nil
		}
		q.mu.Unlock()
		return value, nil
	}
	if q.isDone {
		q.mu.Unlock()
		return zero, io.EOF
	}
	if err := q.errorValue; err != nil {
		q.mu.Unlock()
		return zero, err
	}
	if q.readResult != nil {
		q.mu.Unlock()
		return zero, errors.New("PushQueue already has a pending read")
	}
	readResult := make(chan outcome[T], 1)
	q.readResult = readResult
	q.mu.Unlock()

	select {
	case result := <-readResult:
		return result.value, result.err
	case <-ctx.Done():
		q.mu.Lock()
		if q.readResult == readResult {
			q.readResult = nil
			q.mu.Unlock()
			return zero, context.Cause(ctx)
		}
		q.mu.Unlock()
		result := <-readResult // 生产端先一步交付，保留该条消息或错误。
		return result.value, result.err
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.close
// -------------------------------------------------------------------------
// TS 适配层: src/query/startup.ts  WarmQueryImpl.close, WarmQueryImpl[Symbol.asyncDispose]
// -------------------------------------------------------------------------
// CloseOnce 让并发的关闭调用共享清理结果。AsyncCloser 允许独立取消等待。
type CloseOnce struct {
	once sync.Once
	err  error
}

func (c *CloseOnce) Do(cleanup func() error) error {
	c.once.Do(func() { c.err = cleanup() })
	return c.err
}

type AsyncCloser struct {
	once    sync.Once
	begin   func()
	cleanup func() error
	closed  *Future[struct{}]
}

func NewAsyncCloser(begin func(), cleanup func() error) *AsyncCloser {
	return &AsyncCloser{begin: begin, cleanup: cleanup}
}

func (c *AsyncCloser) Close() {
	c.once.Do(func() {
		if c.begin != nil {
			c.begin()
		}
		c.closed = StartFuture(context.Background(), func(context.Context) (struct{}, error) {
			return struct{}{}, c.cleanup()
		})
	})
}

func (c *AsyncCloser) WaitClosed(ctx context.Context) error {
	c.Close()
	_, err := c.closed.Await(ctx)
	return err
}
