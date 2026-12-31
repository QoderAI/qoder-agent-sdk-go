package types

import (
	"context"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// -------------------------------------------------------------------------
// TS 适配层: src/types/auth.ts  AccessTokenInput, ServiceAccountKeyInput
// -------------------------------------------------------------------------
// 个人访问令牌和服务账号密钥都可以直接提供字符串，或指定环境变量来源。
type AccessTokenInput interface {
	isAccessTokenInput()
}

type ServiceAccountKeyInput interface {
	isServiceAccountKeyInput()
}

// LiteralCredential 是直接提供的个人访问令牌或服务账号密钥。
type LiteralCredential string

// EnvVarCredential 指定 SDK 读取凭证的环境变量。
type EnvVarCredential struct {
	EnvVar string `json:"envVar"`
}

func (LiteralCredential) isAccessTokenInput()       {}
func (EnvVarCredential) isAccessTokenInput()        {}
func (LiteralCredential) isServiceAccountKeyInput() {}
func (EnvVarCredential) isServiceAccountKeyInput()  {}

type ServiceAccountTokenResult struct {
	Token     string   `json:"token"`
	ExpiresAt *float64 `json:"expiresAt,omitempty"` // ExpiresAt 是令牌过期时间，使用绝对 Unix 毫秒时间戳。
}

// FetchServiceAccountToken 由宿主提供凭证，可返回 nil 或报告获取失败。
// SDK 限制对回调结果的等待时间。回调本身没有取消参数。
type FetchServiceAccountToken func() (*ServiceAccountTokenResult, error)

// -------------------------------------------------------------------------
// TS 适配层: src/types/auth.ts  ServiceAccountCredentials
// -------------------------------------------------------------------------
// ServiceAccountCredentials 用两个具名分支分别承载密钥和令牌回调。
type ServiceAccountCredentials interface {
	isServiceAccountCredentials()
}

type ServiceAccountKeyCredentials struct {
	ServiceAccountKey ServiceAccountKeyInput
}

type ServiceAccountTokenCredentials struct {
	FetchServiceAccountToken FetchServiceAccountToken
}

func (ServiceAccountKeyCredentials) isServiceAccountCredentials()   {}
func (ServiceAccountTokenCredentials) isServiceAccountCredentials() {}

type ServiceAccountAuthOptions struct {
	ServiceAccountCredentials
}

// AuthOptions 是面向 SDK 调用方的认证选项，包括直接或从环境读取的个人访问令牌、
// 只读复用的 qodercli 登录状态以及服务账号。
type AuthOptions interface {
	InternalAuthOptions
	isAuthOptions()
}

type AccessTokenAuthOptions struct {
	AccessToken AccessTokenInput
}

type QodercliAuthOptions struct{}

func (AccessTokenAuthOptions) isAuthOptions()    {}
func (QodercliAuthOptions) isAuthOptions()       {}
func (ServiceAccountAuthOptions) isAuthOptions() {}

type JobTokenRequest struct {
	RequestID string         `json:"requestId"`
	Reason    JobTokenReason `json:"reason"`
	SessionID *string        `json:"sessionId,omitempty"`
}

type JobTokenReason string

const (
	JobTokenReasonInitial      JobTokenReason = "initial"
	JobTokenReasonExpiring     JobTokenReason = "expiring"
	JobTokenReasonUnauthorized JobTokenReason = "unauthorized"
)

type JobTokenResult struct {
	Token     string   `json:"token"`
	ExpiresAt *float64 `json:"expiresAt,omitempty"` // ExpiresAt 是令牌过期时间，使用绝对 Unix 毫秒时间戳。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/auth.ts  FetchJobToken
// -------------------------------------------------------------------------
// FetchJobToken 为宿主提供作业令牌。TS 的 options 仅携带 signal，由首位 context 负责本次令牌请求的取消。
type FetchJobToken func(context.Context, JobTokenRequest) (*JobTokenResult, error)

type JobTokenAuthOptions struct {
	FetchJobToken FetchJobToken
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/auth.ts  AuthOptions, InternalAuthOptions
// -------------------------------------------------------------------------
// Type 从凭证分支派生，保留 TS 的固定判别值。
//
// InternalAuthOptions 是查询可接收的完整认证选项，在 AuthOptions 上增加第一方宿主使用的 JobToken。
type InternalAuthOptions interface {
	Type() string
	isInternalAuthOptions()
}

func (AccessTokenAuthOptions) Type() string    { return "accessToken" }
func (QodercliAuthOptions) Type() string       { return "qodercli" }
func (ServiceAccountAuthOptions) Type() string { return "serviceAccount" }
func (JobTokenAuthOptions) Type() string       { return "jobToken" }

func (AccessTokenAuthOptions) isInternalAuthOptions()    {}
func (QodercliAuthOptions) isInternalAuthOptions()       {}
func (ServiceAccountAuthOptions) isInternalAuthOptions() {}
func (JobTokenAuthOptions) isInternalAuthOptions()       {}

// SDKAuthPayload 编码 CLI 从一次性文件或 daemon 请求接收的凭据。
//
// -------------------------------------------------------------------------
// TS 适配层: src/types/auth.ts  SdkAuthPayload
// -------------------------------------------------------------------------
// 各具名分支编码固定的判别值，服务账号的两个分支分别承载密钥和宿主回调标记。
type SDKAuthPayload interface{ isSDKAuthPayload() }

type SDKAccessTokenAuthPayload struct {
	Type        utils.Literal[SDKAccessTokenAuthPayload] `json:"type"`
	AccessToken string                                   `json:"accessToken"`
}

type SDKQodercliAuthPayload struct {
	Type utils.Literal[SDKQodercliAuthPayload] `json:"type"`
}

type SDKJobTokenAuthPayload struct {
	Type             utils.Literal[SDKJobTokenAuthPayload] `json:"type"`
	JobTokenProvider utils.Literal[hostAuthProvider]       `json:"jobTokenProvider"`
}

type SDKServiceAccountKeyAuthPayload struct {
	Type              utils.Literal[SDKServiceAccountKeyAuthPayload] `json:"type"`
	ServiceAccountKey string                                         `json:"serviceAccountKey"`
}

type SDKServiceAccountTokenAuthPayload struct {
	Type                        utils.Literal[SDKServiceAccountTokenAuthPayload] `json:"type"`
	ServiceAccountTokenProvider utils.Literal[hostAuthProvider]                  `json:"serviceAccountTokenProvider"`
}

type hostAuthProvider struct{}

func (SDKAccessTokenAuthPayload) JSONLiteral() string         { return `"accessToken"` }
func (SDKQodercliAuthPayload) JSONLiteral() string            { return `"qodercli"` }
func (SDKJobTokenAuthPayload) JSONLiteral() string            { return `"jobToken"` }
func (SDKServiceAccountKeyAuthPayload) JSONLiteral() string   { return `"serviceAccount"` }
func (SDKServiceAccountTokenAuthPayload) JSONLiteral() string { return `"serviceAccount"` }
func (hostAuthProvider) JSONLiteral() string                  { return `"host"` }

func (SDKAccessTokenAuthPayload) isSDKAuthPayload()         {}
func (SDKQodercliAuthPayload) isSDKAuthPayload()            {}
func (SDKJobTokenAuthPayload) isSDKAuthPayload()            {}
func (SDKServiceAccountKeyAuthPayload) isSDKAuthPayload()   {}
func (SDKServiceAccountTokenAuthPayload) isSDKAuthPayload() {}
