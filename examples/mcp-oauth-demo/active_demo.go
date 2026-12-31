package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sync"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

const serverID = "session:example"

// -------------------------------------------------------------------------
// TS 适配层: examples/mcp-oauth-demo/active-demo.mjs  createFakeCli
// -------------------------------------------------------------------------
// Go 的自定义 Transport 直接往返协议帧。服务状态在收到回调后更新，
// 因此该案例可在本机完整运行，无需真实 CLI、浏览器或账号。
type fakeCLI struct {
	frames     chan protocol.StdoutMessage
	closed     chan struct{}
	closeOnce  sync.Once
	authorized bool // 由 SDK 串行调用 Write 时读写。
}

func createFakeCLI() *fakeCLI {
	return &fakeCLI{
		frames: make(chan protocol.StdoutMessage, 8),
		closed: make(chan struct{}),
	}
}

func (cli *fakeCLI) Create(qoder.QueryTransportCreateOptions) (qoder.Transport, error) {
	return cli, nil
}

func (cli *fakeCLI) Initialize(context.Context) error { return nil }

func (cli *fakeCLI) IsReady() bool {
	select {
	case <-cli.closed:
		return false
	default:
		return true
	}
}

func (cli *fakeCLI) ReadMessages() qoder.StdoutMessages { return cli }
func (cli *fakeCLI) EndInput()                          { _ = cli.Close() }

func (cli *fakeCLI) Close() error {
	cli.closeOnce.Do(func() { close(cli.closed) })
	return nil
}

func (cli *fakeCLI) Next(ctx context.Context) (protocol.StdoutMessage, error) {
	select {
	case message := <-cli.frames:
		return message, nil
	case <-cli.closed:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (cli *fakeCLI) Write(line string) error {
	var frame struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Type        string `json:"type"`
			Subtype     string `json:"subtype"`
			Action      string `json:"action"`
			ServerID    string `json:"server_id"`
			CallbackURL string `json:"callback_url"`
		} `json:"request"`
	}
	if err := json.Unmarshal([]byte(line), &frame); err != nil {
		return err
	}
	if frame.Type != "control_request" {
		return fmt.Errorf("意外的协议帧 %s", frame.Type)
	}
	method := frame.Request.Type
	if method == "" {
		method = frame.Request.Subtype
	}
	response := `{}`
	switch method {
	case "initialize":
		response = `{"commands":[],"agents":[],"models":[]}`
	case "query.mcp.list_servers":
		status := "needs-auth"
		if cli.authorized {
			status = "connected"
		}
		response = fmt.Sprintf(`{"servers":[{"name":"example","server_id":%q,"server_name":"example","status":%q}]}`, serverID, status)
	case "query.mcp.auth":
		if frame.Request.ServerID != serverID {
			return errors.New("模拟服务 ID 不匹配")
		}
		switch frame.Request.Action {
		case "start":
			response = `{"requires_user_action":true,"auth_url":"https://example.com/authorize?state=demo-state"}`
		case "complete":
			callback, err := url.Parse(frame.Request.CallbackURL)
			if err != nil {
				return err
			}
			if callback.Query().Get("state") != "demo-state" || callback.Query().Get("code") != "demo-code" {
				return errors.New("模拟回调参数无效")
			}
			cli.authorized = true
		default:
			return fmt.Errorf("意外的授权动作 %s", frame.Request.Action)
		}
	default:
		return fmt.Errorf("意外的控制请求 %s", method)
	}
	wire := fmt.Sprintf(`{"type":"control_response","response":{"subtype":"success","request_id":%q,"response":%s}}`, frame.RequestID, response)
	message, err := protocol.DecodeStdoutMessage([]byte(wire))
	if err != nil {
		return err
	}
	select {
	case cli.frames <- message:
		return nil
	case <-cli.closed:
		return io.ErrClosedPipe
	}
}

func simulateUserPastingCallbackURL(authURL string) (string, error) {
	address, err := url.Parse(authURL)
	if err != nil {
		return "", err
	}
	state := address.Query().Get("state")
	if state == "" {
		return "", errors.New("授权 URL 缺少 state")
	}
	callback := url.URL{
		Scheme:   "http",
		Host:     "localhost:3118",
		Path:     "/callback",
		RawQuery: url.Values{"code": {"demo-code"}, "state": {state}}.Encode(),
	}
	return callback.String(), nil
}

type idleInput struct{}

func (idleInput) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	<-ctx.Done()
	return qoder.SDKUserMessage{}, ctx.Err()
}

// -------------------------------------------------------------------------
// TS 适配层: examples/mcp-oauth-demo/active-demo.mjs  main
// -------------------------------------------------------------------------
// 通过 q.Mcp().Auth 的 start/complete 分支完成授权，使用列表返回的服务器 ID。
func runDemo(ctx context.Context) (err error) {
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt: qoder.StreamPrompt{Messages: idleInput{}},
		Options: qoder.Options{
			Auth:      qoder.QodercliAuth(),
			Transport: createFakeCLI(),
		},
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	if _, err := q.InitializationResult(ctx); err != nil {
		return err
	}
	api := q.Mcp()
	initial, err := api.ListServers(ctx)
	if err != nil {
		return err
	}
	for _, server := range initial.Servers {
		fmt.Println("[host]", server.ServerName, server.Status)
		if server.Status != protocol.McpStatusNeedsAuth {
			continue
		}
		result, err := api.Auth(ctx, qoder.McpStartAuthRequest{ServerID: server.ServerID})
		if err != nil {
			return err
		}
		if result.RequiresUserAction == nil || !*result.RequiresUserAction {
			continue
		}
		if result.AuthURL == nil {
			return errors.New("需要用户授权时应返回授权 URL")
		}
		callback, err := simulateUserPastingCallbackURL(*result.AuthURL)
		if err != nil {
			return err
		}
		fmt.Println("[host] 提交模拟授权回调")
		if _, err := api.Auth(ctx, qoder.McpCompleteAuthRequest{ServerID: server.ServerID, CallbackURL: callback}); err != nil {
			return err
		}
	}
	final, err := api.ListServers(ctx)
	if err != nil {
		return err
	}
	if len(final.Servers) != 1 || final.Servers[0].Status != protocol.McpStatusConnected {
		return errors.New("授权后模拟服务未连接")
	}
	fmt.Println("[host]", final.Servers[0].ServerName, final.Servers[0].Status)
	return nil
}
