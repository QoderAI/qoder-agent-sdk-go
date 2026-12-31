package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

const defaultCallbackTimeoutMs = 30_000

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-auth-rpc.ts  createDaemonAuthRequestHandler
// -------------------------------------------------------------------------
// daemon 启动与重新认证都使用 TS 的缺省回调预算，具体超时由下层取令牌函数接收。
func createDaemonAuthRequestHandler(auth types.InternalAuthOptions) daemonRequestHandler {
	return func(ctx context.Context, request daemonControlRequestFrame) (wireObject, error) {
		switch method := request.Request.str("type"); method {
		case "daemon.auth.fetch_job_token":
			return fetchJobToken(ctx, auth, request, defaultCallbackTimeoutMs)
		case "daemon.auth.fetch_service_account_token":
			return fetchServiceAccountToken(ctx, auth, request, defaultCallbackTimeoutMs)
		default:
			return nil, requestError("METHOD_NOT_FOUND", "SDK has no handler for daemon method: "+method, false)
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-auth-rpc.ts  fetchJobToken, fetchServiceAccountToken
// -------------------------------------------------------------------------
// ctx 限制反向请求的生命周期，withTimeout 将单次令牌超时传给 JobToken 的 signal。
func fetchJobToken(ctx context.Context, auth types.InternalAuthOptions, request daemonControlRequestFrame, timeoutMs int) (wireObject, error) {
	var fetch types.FetchJobToken
	switch options := auth.(type) {
	case types.JobTokenAuthOptions:
		fetch = options.FetchJobToken
	case *types.JobTokenAuthOptions:
		if options != nil {
			fetch = options.FetchJobToken
		}
	}
	if fetch == nil {
		return nil, requestError("DAEMON_AUTH_CALLBACK_UNAVAILABLE", "Host job token callback is not configured", false)
	}
	params, err := requireParams(request, []string{"type", "reason", "session_id"})
	if err != nil {
		return nil, err
	}
	reason, err := requireReason(params.str("reason"))
	if err != nil {
		return nil, err
	}
	sessionID, err := optionalString(params, "session_id")
	if err != nil {
		return nil, err
	}
	result, err := withTimeout(ctx, func(ctx context.Context) (*types.JobTokenResult, error) {
		return fetch(ctx, types.JobTokenRequest{
			RequestID: request.RequestID,
			Reason:    reason,
			SessionID: sessionID,
		})
	}, timeoutMs)
	if err != nil {
		return nil, requestError("DAEMON_AUTH_CALLBACK_FAILED", "Host job token callback failed", true)
	}
	if result == nil || result.Token == "" {
		return nil, requestError("DAEMON_AUTH_CALLBACK_FAILED", "Host job token callback did not provide a token", false)
	}
	if result.ExpiresAt != nil && (math.IsNaN(*result.ExpiresAt) || math.IsInf(*result.ExpiresAt, 0) || *result.ExpiresAt < 1_000_000_000_000) {
		return nil, requestError("DAEMON_AUTH_CALLBACK_FAILED", "Host job token callback returned invalid expiresAt", false)
	}
	return tokenResponse(result.Token, result.ExpiresAt), nil
}

func fetchServiceAccountToken(ctx context.Context, auth types.InternalAuthOptions, request daemonControlRequestFrame, timeoutMs int) (wireObject, error) {
	var credentials types.ServiceAccountCredentials
	switch options := auth.(type) {
	case types.ServiceAccountAuthOptions:
		credentials = options.ServiceAccountCredentials
	case *types.ServiceAccountAuthOptions:
		if options != nil {
			credentials = options.ServiceAccountCredentials
		}
	}
	var fetch types.FetchServiceAccountToken
	switch source := credentials.(type) {
	case types.ServiceAccountTokenCredentials:
		fetch = source.FetchServiceAccountToken
	case *types.ServiceAccountTokenCredentials:
		if source != nil {
			fetch = source.FetchServiceAccountToken
		}
	}
	if fetch == nil {
		return nil, requestError("DAEMON_AUTH_CALLBACK_UNAVAILABLE", "Host Service Account token callback is not configured", false)
	}
	params, err := requireParams(request, []string{"type", "reason", "required_scopes"})
	if err != nil {
		return nil, err
	}
	if _, err := requireReason(params.str("reason")); err != nil {
		return nil, err
	}
	if _, err := requireStringArray(params, "required_scopes"); err != nil {
		return nil, requestError("DAEMON_AUTH_INVALID_REQUEST", err.Error(), false)
	}
	result, err := withTimeout(ctx, func(context.Context) (*types.ServiceAccountTokenResult, error) {
		return fetch()
	}, timeoutMs)
	if err != nil {
		return nil, requestError("DAEMON_AUTH_CALLBACK_FAILED", "Host Service Account token callback failed", true)
	}
	if result == nil || result.Token == "" {
		return nil, requestError("DAEMON_AUTH_CALLBACK_FAILED", "Host Service Account token callback did not provide a token", false)
	}
	if result.ExpiresAt != nil && (math.IsNaN(*result.ExpiresAt) || math.IsInf(*result.ExpiresAt, 0) || *result.ExpiresAt < 1_000_000_000_000) {
		return nil, requestError("DAEMON_AUTH_CALLBACK_FAILED", "Host Service Account token callback returned invalid expiresAt", false)
	}
	return tokenResponse(result.Token, result.ExpiresAt), nil
}

func requireParams(request daemonControlRequestFrame, allowedKeys []string) (parsedObject, error) {
	params := parsedObject{wireObject: request.Request, raw: request.rawRequest}
	if err := requireOnlyKeys(params, allowedKeys, "request"); err != nil {
		return parsedObject{}, requestError("DAEMON_AUTH_INVALID_REQUEST", err.Error(), false)
	}
	return params, nil
}

func requireReason(value string) (types.JobTokenReason, error) {
	switch reason := types.JobTokenReason(value); reason {
	case types.JobTokenReasonInitial, types.JobTokenReasonUnauthorized:
		return reason, nil
	default:
		return "", requestError("DAEMON_AUTH_INVALID_REQUEST", "reason must be initial or unauthorized", false)
	}
}

func optionalString(params parsedObject, name string) (*string, error) {
	if params.wireObject[name] == nil {
		return nil, nil
	}
	value, err := requireNonEmptyString(params, name)
	if err != nil {
		return nil, requestError("DAEMON_AUTH_INVALID_REQUEST", err.Error(), false)
	}
	return &value, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-auth-rpc.ts  withTimeout
// -------------------------------------------------------------------------
// Future 让 SDK 在取消或超时后结束等待，即使宿主回调不响应取消。
func withTimeout[T any](ctx context.Context, operation func(context.Context) (T, error), timeoutMs int) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()
	return utils.StartFuture(ctx, func(ctx context.Context) (value T, err error) {
		defer func() {
			if recover() != nil {
				err = errors.New("daemon auth callback panicked")
			}
		}()
		return operation(ctx)
	}).Await(ctx)
}

func requestError(code, message string, retryable bool) *daemonRequestError {
	return &daemonRequestError{
		code:      code,
		message:   message,
		retryable: retryable,
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-auth-rpc.ts  fetchJobToken, fetchServiceAccountToken
// -------------------------------------------------------------------------
// Go 将两个回调共用的响应字段编码为 JSON，expires_at 缺省时不写字段。
func tokenResponse(token string, expiresAt *float64) wireObject {
	rawToken, _ := json.Marshal(token)
	response := wireObject{"token": rawToken}
	if expiresAt != nil {
		response["expires_at"], _ = json.Marshal(*expiresAt)
	}
	return response
}
