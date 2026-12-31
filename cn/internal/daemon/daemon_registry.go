package daemon

import "sync"

var registry struct {
	defaultDaemon *daemonImpl

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/daemon-registry.ts  defaultDaemon
	// -------------------------------------------------------------------------
	// Go 的并发启动和关闭通过锁读写同一个默认实例。
	sync.Mutex
}

func registerDefaultDaemon(d *daemonImpl) {
	registry.Lock()
	defer registry.Unlock()
	registry.defaultDaemon = d
}
func currentDefaultDaemon() *daemonImpl {
	registry.Lock()
	defer registry.Unlock()
	return registry.defaultDaemon
}
func clearDefaultDaemon(d *daemonImpl) {
	registry.Lock()
	defer registry.Unlock()
	if registry.defaultDaemon == d {
		registry.defaultDaemon = nil
	}
}
