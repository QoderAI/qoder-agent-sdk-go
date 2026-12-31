package auth

import (
	"errors"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
)

// -------------------------------------------------------------------------
// TS 适配层: src/auth.ts  DEFAULT_ACCESS_TOKEN_ENV_VAR, DEFAULT_SERVICE_ACCOUNT_ENV_VAR
// -------------------------------------------------------------------------
// Go 在发布模块时锁定品牌，认证环境变量随品牌选择。
// auth 取 core 的品牌默认值，core 在运行时也直接使用该默认值，以保持 auth → core 单向依赖。
const DEFAULT_ACCESS_TOKEN_ENV_VAR = core.SDK_ACCESS_TOKEN_ENV
const DEFAULT_SERVICE_ACCOUNT_ENV_VAR = core.SDK_SERVICE_ACCOUNT_ENV

// AccessToken 构造使用个人访问令牌的认证配置。
func AccessToken(token string) types.AuthOptions {
	return types.AccessTokenAuthOptions{AccessToken: types.LiteralCredential(token)}
}

// AccessTokenFromEnv 记录个人访问令牌的环境变量名，供运行时读取。
func AccessTokenFromEnv(envVar *string) types.AuthOptions {
	name := DEFAULT_ACCESS_TOKEN_ENV_VAR
	if envVar != nil {
		name = *envVar
	}
	return types.AccessTokenAuthOptions{AccessToken: types.EnvVarCredential{EnvVar: name}}
}

// QodercliAuth 以只读方式复用 qodercli 登录状态。
func QodercliAuth() types.AuthOptions {
	return types.QodercliAuthOptions{}
}

// ServiceAccount 构造服务账号认证配置，恰好需要一个凭证来源。
// 未提供凭证来源或所选分支缺少凭证时返回配置错误。
//
// -------------------------------------------------------------------------
// TS 适配层: src/auth.ts  serviceAccount
// -------------------------------------------------------------------------
// Go 具名联合限制最多一个来源，并以 error 报告 TS 的 TypeError。
// 具名联合的分支可用值或指针提交，密钥分支的检查由 hasServiceAccountKey 共用。
func ServiceAccount(credentials types.ServiceAccountCredentials) (types.ServiceAccountAuthOptions, error) {
	var valid bool
	switch value := credentials.(type) {
	case types.ServiceAccountKeyCredentials:
		valid = hasServiceAccountKey(value.ServiceAccountKey)
	case *types.ServiceAccountKeyCredentials:
		valid = value != nil && hasServiceAccountKey(value.ServiceAccountKey)
	case types.ServiceAccountTokenCredentials:
		valid = value.FetchServiceAccountToken != nil
	case *types.ServiceAccountTokenCredentials:
		valid = value != nil && value.FetchServiceAccountToken != nil
	}
	if !valid {
		return types.ServiceAccountAuthOptions{}, errors.New("serviceAccount() requires exactly one credential source: serviceAccountKey or fetchServiceAccountToken")
	}
	return types.ServiceAccountAuthOptions{ServiceAccountCredentials: credentials}, nil
}

func hasServiceAccountKey(key types.ServiceAccountKeyInput) bool {
	switch value := key.(type) {
	case types.LiteralCredential, types.EnvVarCredential:
		return true
	case *types.LiteralCredential:
		return value != nil
	case *types.EnvVarCredential:
		return value != nil
	default:
		return false
	}
}

// ServiceAccountFromEnv 记录服务账号密钥的环境变量名，供运行时读取。
func ServiceAccountFromEnv(envVar *string) types.ServiceAccountAuthOptions {
	name := DEFAULT_SERVICE_ACCOUNT_ENV_VAR
	if envVar != nil {
		name = *envVar
	}
	return types.ServiceAccountAuthOptions{ServiceAccountCredentials: types.ServiceAccountKeyCredentials{
		ServiceAccountKey: types.EnvVarCredential{EnvVar: name},
	}}
}

// JobToken 为第一方宿主配置作业令牌提供者。
func JobToken(fetchJobToken types.FetchJobToken) types.JobTokenAuthOptions {
	return types.JobTokenAuthOptions{FetchJobToken: fetchJobToken}
}
