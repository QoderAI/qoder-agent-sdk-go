package daemon

import (
	"context"
	"os"
	"sync"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

var defaultLifecycle struct {
	pendingDefault  *lazyDaemon
	shutdownPromise *utils.Future[struct{}]

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/global-daemon.ts  pendingDefault, shutdownPromise
	// -------------------------------------------------------------------------
	// 进程级默认实例的两项登记共用同一把锁。
	sync.Mutex
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/global-daemon.ts  acquireDefaultDaemon
// -------------------------------------------------------------------------
// core.ProcessTransport → daemon.acquireDefaultDaemon → core.RuntimeLaunchOptionsBuilder。
// core.daemonLaunchPreparation 通过 Prepare 隐式实现此最小接口，只由赢得启动权的调用方准备产物。
type launchPreparation interface {
	Prepare() (PreparedDaemonLaunch, error)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/global-daemon.ts  acquireDefaultDaemon
// -------------------------------------------------------------------------
// TS 的 options 在前；source 只供取得启动权的一方准备进程。并发隐式启动共享初始化任务。
func AcquireDefaultDaemon(options StartDaemonOptions, source launchPreparation) Daemon {
	defaultLifecycle.Lock()
	defer defaultLifecycle.Unlock()
	if d := currentDefaultDaemon(); d != nil && d.State() == DaemonStateReady {
		return d
	}
	if d := defaultLifecycle.pendingDefault; d != nil {
		return d
	}
	f, complete := utils.NewFuture[*daemonImpl]()
	env := os.Environ()
	if options.Env != nil {
		env = make([]string, 0, len(options.Env))
		for k, v := range options.Env {
			if v != nil {
				env = append(env, k+"="+*v)
			}
		}
	}
	lazy := &lazyDaemon{
		initialization: f,
		initialProxy:   trimDaemonProxy(options.Proxy),
		auth:           options.Auth,
		env:            env,
		hostActionLaunch: hostActionLaunch{
			cliPath: cloneString(options.PathToQoderCLIExecutable),
			env:     cloneEnvOverrides(options.Env),
		},
	}
	defaultLifecycle.pendingDefault = lazy
	go func() {
		var d *daemonImpl
		launch, err := source.Prepare()
		if err == nil {
			var started Daemon
			started, err = StartPreparedDaemon(context.Background(), options, launch)
			if err == nil {
				d = started.(*daemonImpl)
			}
		}
		defaultLifecycle.Lock()
		complete(d, err)
		if defaultLifecycle.pendingDefault == lazy {
			defaultLifecycle.pendingDefault = nil
		}
		defaultLifecycle.Unlock()
	}()
	return lazy
}

// ShutdownDaemon 等待正在启动的默认 daemon，并停止调用时登记的实例。
func ShutdownDaemon() error {
	defaultLifecycle.Lock()
	if f := defaultLifecycle.shutdownPromise; f != nil {
		defaultLifecycle.Unlock()
		_, err := f.Await(context.Background())
		return err
	}
	f, complete := utils.NewFuture[struct{}]()
	defaultLifecycle.shutdownPromise = f
	d, pending := currentDefaultDaemon(), defaultLifecycle.pendingDefault
	defaultLifecycle.Unlock()
	var pendingDaemon *daemonImpl
	if pending != nil {
		pendingDaemon, _ = pending.await(context.Background())
	}
	var err error
	if d != nil {
		err = d.Stop()
		clearDefaultDaemon(d)
	}
	if err == nil && pendingDaemon != nil && pendingDaemon != d {
		err = pendingDaemon.Stop()
		clearDefaultDaemon(pendingDaemon)
	}
	defaultLifecycle.Lock()
	complete(struct{}{}, err)
	defaultLifecycle.shutdownPromise = nil
	defaultLifecycle.Unlock()
	return err
}

type lazyDaemon struct {
	initialization *utils.Future[*daemonImpl]
	initialProxy   *string

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/global-daemon.ts  LazyDaemon
	// -------------------------------------------------------------------------
	// initialization 保存 resolved 或 failed 结果。订阅在启动完成后交给真实实例；
	// Go 在等待期间保留创建查询所需的认证与环境。
	auth             types.InternalAuthOptions
	env              []string
	hostActionLaunch hostActionLaunch

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/global-daemon.ts  LazyDaemon.onMcpServerUpdated
	// -------------------------------------------------------------------------
	// 用一个待启动的桥接订阅确保多个 Go 调用按登记顺序收到事件。
	mcpServerUpdatedListeners mcpEventListeners[types.DaemonMcpServerUpdatedEvent]
	mcpServerUpdateBridge     sync.Once
}

func (d *lazyDaemon) await(ctx context.Context) (*daemonImpl, error) {
	return d.initialization.Await(ctx)
}
func (d *lazyDaemon) State() DaemonState {
	select {
	case <-d.initialization.Done():
		real, err := d.await(context.Background())
		if err != nil {
			return DaemonStateFailed
		}
		return real.State()
	default:
		return DaemonStateReady
	}
}
func (d *lazyDaemon) OnFailure(listener func(error)) func() {
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var unsubscribe func()
	go func() {
		real, err := d.await(ctx)
		if err != nil {
			return
		}
		off := real.OnFailure(func(err error) {
			if ctx.Err() == nil {
				listener(err)
			}
		})
		mu.Lock()
		if ctx.Err() != nil {
			off()
		} else {
			unsubscribe = off
		}
		mu.Unlock()
	}()
	return func() {
		cancel()
		mu.Lock()
		if unsubscribe != nil {
			unsubscribe()
		}
		mu.Unlock()
	}
}

func (d *lazyDaemon) OnMcpServerUpdated(listener func(types.DaemonMcpServerUpdatedEvent) error) func() {
	off := d.mcpServerUpdatedListeners.subscribe(listener)
	d.mcpServerUpdateBridge.Do(func() {
		attach := func() {
			real, err := d.await(context.Background())
			if err != nil {
				return
			}
			real.OnMcpServerUpdated(func(event types.DaemonMcpServerUpdatedEvent) error {
				for _, listener := range d.mcpServerUpdatedListeners.snapshot() {
					listener.notify(event)
				}
				return nil
			})
		}
		select {
		case <-d.initialization.Done():
			attach()
		default:
			go attach()
		}
	})
	return off
}

func (d *lazyDaemon) ListSessions(ctx context.Context, cwd *string) ([]DaemonSessionInfo, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.ListSessions(ctx, cwd)
}

func (d *lazyDaemon) RenameSession(ctx context.Context, localSessionID, title string, cwd *string) (DaemonSessionInfo, error) {
	real, err := d.await(ctx)
	if err != nil {
		return DaemonSessionInfo{}, err
	}
	return real.RenameSession(ctx, localSessionID, title, cwd)
}

func (d *lazyDaemon) DeleteSession(ctx context.Context, localSessionID string, cwd *string) error {
	real, err := d.await(ctx)
	if err != nil {
		return err
	}
	return real.DeleteSession(ctx, localSessionID, cwd)
}

func (d *lazyDaemon) SetProxy(ctx context.Context, proxy *string, options *SetProxyOptions) (*string, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.SetProxy(ctx, proxy, options)
}

func (d *lazyDaemon) GetProxy() *string {
	select {
	case <-d.initialization.Done():
		if real, err := d.await(context.Background()); err == nil {
			return real.GetProxy()
		}
	default:
	}
	return cloneString(d.initialProxy)
}

func (d *lazyDaemon) GetNoProxy() *string {
	select {
	case <-d.initialization.Done():
		if real, err := d.await(context.Background()); err == nil {
			return real.GetNoProxy()
		}
	default:
	}
	return nil
}

func (d *lazyDaemon) Auth(ctx context.Context, payload types.InternalAuthOptions) (bool, error) {
	real, err := d.await(ctx)
	if err != nil {
		return false, err
	}
	return real.Auth(ctx, payload)
}

func (d *lazyDaemon) GetModels(ctx context.Context, options *DaemonGetModelsParams) ([]protocol.ModelInfo, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.GetModels(ctx, options)
}

func (d *lazyDaemon) GetByokConfig(ctx context.Context) ([]protocol.BYOKProviderInfo, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.GetByokConfig(ctx)
}

func (d *lazyDaemon) ValidateByokModel(ctx context.Context, input DaemonValidateByokModelParams) (bool, error) {
	real, err := d.await(ctx)
	if err != nil {
		return false, err
	}
	return real.ValidateByokModel(ctx, input)
}

func (d *lazyDaemon) ListByokConfigs(ctx context.Context) ([]protocol.ByokConfigInfo, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.ListByokConfigs(ctx)
}

func (d *lazyDaemon) CreateByokConfig(ctx context.Context, input protocol.CreateByokConfigInput) (protocol.ByokConfigReference, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.CreateByokConfig(ctx, input)
}

func (d *lazyDaemon) UpdateByokConfig(ctx context.Context, input protocol.UpdateByokConfigInput) error {
	real, err := d.await(ctx)
	if err != nil {
		return err
	}
	return real.UpdateByokConfig(ctx, input)
}

func (d *lazyDaemon) SetModelPreferences(ctx context.Context, input protocol.SetModelPreferencesInput) error {
	real, err := d.await(ctx)
	if err != nil {
		return err
	}
	return real.SetModelPreferences(ctx, input)
}

func (d *lazyDaemon) DeleteByokConfig(ctx context.Context, target protocol.DeleteByokConfigInput) error {
	real, err := d.await(ctx)
	if err != nil {
		return err
	}
	return real.DeleteByokConfig(ctx, target)
}

func (d *lazyDaemon) CheckByokConfig(ctx context.Context, input protocol.CheckByokConfigInput) (protocol.ByokConfigCheckResult, error) {
	real, err := d.await(ctx)
	if err != nil {
		return protocol.ByokConfigCheckResult{}, err
	}
	return real.CheckByokConfig(ctx, input)
}

func (d *lazyDaemon) ListPlugins(ctx context.Context) ([]types.PluginDetails, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.ListPlugins(ctx)
}

func (d *lazyDaemon) SupportsCapability(capability string) bool {
	select {
	case <-d.initialization.Done():
		real, err := d.await(context.Background())
		return err == nil && real.SupportsCapability(capability)
	default:
		return false
	}
}

func (d *lazyDaemon) ValidatePlugins(ctx context.Context, paths []string, options *ValidatePluginsOptions) ([]types.PluginValidationReport, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.ValidatePlugins(ctx, paths, options)
}

func (d *lazyDaemon) GetUsageInfo(ctx context.Context) (*protocol.UsageInfo, error) {
	real, err := d.await(ctx)
	if err != nil {
		return nil, err
	}
	return real.GetUsageInfo(ctx)
}

func (d *lazyDaemon) AccountInfo(ctx context.Context) (protocol.AccountInfo, error) {
	real, err := d.await(ctx)
	if err != nil {
		return protocol.AccountInfo{}, err
	}
	return real.AccountInfo(ctx)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/global-daemon.ts  LazyDaemon.mcp
// -------------------------------------------------------------------------
// 共享 daemonMcpApi 通过 await 将每次调用转发给已初始化的连接。
func (d *lazyDaemon) Mcp() types.DaemonMcpApi { return daemonMcpApi{daemon: d} }

func (d *lazyDaemon) Stop() error {
	real, err := d.await(context.Background())
	if err != nil {
		return err
	}
	return real.Stop()
}
