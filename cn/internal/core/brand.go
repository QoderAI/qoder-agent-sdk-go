package core

// -------------------------------------------------------------------------
// TS 适配层: src/core/brand.ts  SDK_BRAND, SDK_BRAND_ENV_PREFIX, SDK_VPC_ENDPOINT_ENV, SDK_BRAND_CONFIG
// -------------------------------------------------------------------------
// Go 在发布模块时选定品牌并替换对应常量。用户目录随品牌变化，项目目录沿用 .qoder。
const (
	SDKRuntimeBrand      = "cn"
	sdkBrandEnvPrefix    = "QODERCN_"
	SDK_VPC_ENDPOINT_ENV = sdkBrandEnvPrefix + "VPC_ENDPOINT"

	SDKRuntimeCLIName     = "qoderclicn"
	SDKRuntimeCLIAlias    = "qodercn"
	SDKRuntimeCLIPathEnv  = "QODERCN_PATH"
	SDKRuntimeCacheDirEnv = "QODERCN_RUNTIME_CACHE_DIR"

	SDK_CONFIG_DIR_NAME         = ".qoder-cn"
	SDK_PROJECT_CONFIG_DIR_NAME = ".qoder"
	SDK_CONFIG_DIR_ENV          = sdkBrandEnvPrefix + "CONFIG_DIR"
	SDK_CONFIG_DIR_NAME_ENV     = sdkBrandEnvPrefix + "CONFIG_DIR_NAME"
	SDK_CLI_HOME_ENV            = sdkBrandEnvPrefix + "CLI_HOME"
	SDK_ACCESS_TOKEN_ENV        = sdkBrandEnvPrefix + "PERSONAL_ACCESS_TOKEN"
	SDK_SERVICE_ACCOUNT_ENV     = sdkBrandEnvPrefix + "SERVICE_ACCOUNT_KEY"
)
