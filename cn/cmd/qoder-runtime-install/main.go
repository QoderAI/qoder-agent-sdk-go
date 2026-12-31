package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/post_install"
)

// main 提供与 SDK 启动共用锁表的离线镜像预装入口。
func main() {
	options := post_install.ManagedRuntimeInstallOptions{
		Brand:         core.SDKRuntimeBrand,
		ConfigDirName: core.SDK_CONFIG_DIR_NAME,
	}
	flag.StringVar(&options.Target, "target", "", "target platform from the runtime lock (default: host)")
	flag.StringVar(&options.CacheDir, "cache-dir", "", "runtime cache directory")
	flag.StringVar(&options.LocalArchive, "local-archive", "", "local copy of the locked CLI archive")
	flag.BoolVar(&options.Offline, "no-download", false, "only use the cache or a local archive")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if options.CacheDir == "" {
		options.CacheDir = os.Getenv(core.SDKRuntimeCacheDirEnv)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	path, err := post_install.InstallManagedRuntime(ctx, options)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(path)
}
