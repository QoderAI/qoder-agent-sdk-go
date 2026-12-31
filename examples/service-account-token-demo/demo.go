package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

type brandConfig struct {
	keyEnv  string
	envEnv  string
	apiHost string
}

var brandConfiguration = map[string]brandConfig{
	"global": {
		keyEnv:  "QODER_SERVICE_ACCOUNT_KEY",
		envEnv:  "QODER_ENV",
		apiHost: "openapi.qoder.sh",
	},
	"cn": {
		keyEnv:  "QODERCN_SERVICE_ACCOUNT_KEY",
		envEnv:  "QODERCN_ENV",
		apiHost: "openapi.qoder.com.cn",
	},
}

type demoConfig struct {
	brand        string
	brandConfig  brandConfig
	environment  string
	serviceKey   string
	exchangeURL  string
	requireQueue bool
	attempts     int
	model        string
	cliPath      *string
}

func readBooleanEnvironment(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func readPositiveIntegerEnvironment(name string, fallback int) (int, error) {
	value, ok := os.LookupEnv(name)
	if !ok {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s 应为正整数", name)
	}
	return parsed, nil
}

func resolveBrand() (string, error) {
	if explicit, ok := os.LookupEnv("QODER_SA_DEMO_BRAND"); ok {
		explicit = strings.ToLower(strings.TrimSpace(explicit))
		if _, ok := brandConfiguration[explicit]; !ok {
			return "", errors.New("QODER_SA_DEMO_BRAND 应为 global 或 cn")
		}
		return explicit, nil
	}
	var brand string
	for candidate, config := range brandConfiguration {
		if os.Getenv(config.keyEnv) != "" {
			if brand != "" {
				return "", errors.New("两个服务账号密钥变量均已设置，请用 QODER_SA_DEMO_BRAND 选择")
			}
			brand = candidate
		}
	}
	if brand == "" {
		return "", errors.New("请设置 QODER_SERVICE_ACCOUNT_KEY 或 QODERCN_SERVICE_ACCOUNT_KEY")
	}
	return brand, nil
}

func readConfig() (demoConfig, error) {
	brand, err := resolveBrand()
	if err != nil {
		return demoConfig{}, err
	}
	conf := brandConfiguration[brand]
	key := os.Getenv(conf.keyEnv)
	if key == "" {
		return demoConfig{}, fmt.Errorf("请设置 %s", conf.keyEnv)
	}

	environment, ok := os.LookupEnv(conf.envEnv)
	if !ok {
		environment, ok = os.LookupEnv("QODER_ENV")
		if !ok {
			environment = "prod"
		}
	}
	environment, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(environment)), "-")
	apiHost := conf.apiHost
	switch environment {
	case "prod":
	case "daily", "test":
		apiHost = environment + "-" + apiHost
	default:
		return demoConfig{}, fmt.Errorf("%s 应选择 prod、daily 或 test", conf.envEnv)
	}
	attempts, err := readPositiveIntegerEnvironment("QODER_SA_DEMO_ATTEMPTS", 1)
	if err != nil {
		return demoConfig{}, err
	}
	model := strings.TrimSpace(os.Getenv("QODER_SA_DEMO_MODEL"))
	if model == "" {
		model = "auto"
	}
	requireQueue := readBooleanEnvironment("QODER_SA_DEMO_REQUIRE_QUEUE")
	var cliPath *string
	if path := os.Getenv("QODERCLI_PATH"); path != "" {
		cliPath = &path
	}
	if requireQueue && cliPath == nil {
		return demoConfig{}, errors.New("验证排队恢复时请用 QODERCLI_PATH 指定目标 CLI")
	}
	return demoConfig{
		brand:        brand,
		brandConfig:  conf,
		environment:  environment,
		serviceKey:   key,
		exchangeURL:  "https://" + apiHost + "/api/v1/serviceToken/exchange",
		requireQueue: requireQueue,
		attempts:     attempts,
		model:        model,
		cliPath:      cliPath,
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: examples/service-account-token-demo/demo.mjs  fetchServiceAccountToken
// -------------------------------------------------------------------------
// Go 的 SAT 回调无 context 参数，回调捕获本次演示的任务 context 来取消 HTTP 请求。
func fetchServiceAccountToken(ctx context.Context, client *http.Client, endpoint, key string) (*qoder.ServiceAccountTokenResult, error) {
	const payload = `{"grant_type":"client_credentials","audience":"qoder","scope":"models.read chat.completions","ttl_seconds":3600}`
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+key)
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("SAT 交换失败: HTTP %d", response.StatusCode)
	}
	var body struct {
		Token     string `json:"access_token"`
		ExpiresIn *int64 `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("SAT 响应解析失败: %w", err)
	}
	if strings.TrimSpace(body.Token) == "" {
		return nil, errors.New("SAT 响应缺少令牌")
	}
	result := &qoder.ServiceAccountTokenResult{Token: body.Token}
	if body.ExpiresIn != nil && *body.ExpiresIn > 0 && *body.ExpiresIn <= math.MaxInt64/int64(time.Second) {
		expiresAt := float64(time.Now().Add(time.Duration(*body.ExpiresIn) * time.Second).UnixMilli())
		result.ExpiresAt = &expiresAt
	}
	return result, nil
}

func createCLIEnvironment(conf demoConfig) map[string]*string {
	environment := make(map[string]*string)
	for _, name := range []string{
		"QODER_AUTH_E2E_SERVICE_ACCOUNT_KEY",
		"QODER_SERVICE_ACCOUNT_KEY", "QODERCN_SERVICE_ACCOUNT_KEY",
		"QODER_PERSONAL_ACCESS_TOKEN", "QODERCN_PERSONAL_ACCESS_TOKEN",
		"QODER_JOB_TOKEN", "QODERCN_JOB_TOKEN",
		"QODER_API_KEY", "QODERCN_API_KEY",
	} {
		environment[name] = nil
	}
	environment["QODERCLI_SITE"] = &conf.brand
	environment[conf.brandConfig.envEnv] = &conf.environment
	return environment
}

func runAttempt(ctx context.Context, attempt int, options qoder.Options) (observed bool, err error) {
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.TextPrompt("用一句话说明可靠软件的特点。"),
		Options: options,
	})
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	if _, err := q.InitializationResult(ctx); err != nil {
		return false, err
	}
	models, err := q.GetAvailableModels(ctx, nil)
	if err != nil {
		return false, err
	}
	if len(models) == 0 {
		return false, errors.New("SAT 模型目录为空")
	}
	return observeInference(ctx, q, attempt)
}

func observeInference(ctx context.Context, q qoder.QueryHandle, attempt int) (bool, error) {
	queueStates := make(map[string]string)
	assistantSeen := false
	for {
		message, err := q.Next(ctx)
		if errors.Is(err, io.EOF) {
			return false, errors.New("查询流未返回轮次结果")
		}
		if err != nil {
			return false, err
		}
		switch message := message.(type) {
		case *qoder.SDKModelQueueStatusMessage:
			if message.Status == "ready" && queueStates[message.RequestSetID] != "queued" {
				return false, fmt.Errorf("排队请求 %s 在 queued 之前报告 ready", message.RequestSetID)
			}
			queueStates[message.RequestSetID] = message.Status
			elapsed := 0.0
			if message.QueueWaitElapsedMS != nil {
				elapsed = *message.QueueWaitElapsedMS
			}
			fmt.Printf("[attempt %d] queue=%s model=%s elapsed_ms=%g\n", attempt, message.Status, message.ModelKey, elapsed)
		case *qoder.SDKAssistantMessage:
			assistantSeen = true
			for _, block := range message.Message.Content {
				if block.Type == "text" && block.Text != nil {
					fmt.Println(*block.Text)
				}
			}
		case *qoder.SDKResultSuccess:
			if message.IsError || !assistantSeen {
				return false, errors.New("SAT 推理未成功完成助手回复")
			}
			for requestID, status := range queueStates {
				if status != "ready" {
					return false, fmt.Errorf("排队请求 %s 未报告 ready", requestID)
				}
			}
			return len(queueStates) > 0, nil
		case *qoder.SDKResultError:
			return false, fmt.Errorf("SAT 推理失败 (%s): %v", message.Subtype, message.Errors)
		}
	}
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	conf, err := readConfig()
	if err != nil {
		log.Fatal(err)
	}
	if err := run(ctx, conf); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, conf demoConfig) (err error) {
	client := &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	var callbackCalls atomic.Int32
	auth, err := qoder.ServiceAccount(qoder.ServiceAccountTokenCredentials{
		FetchServiceAccountToken: func() (*qoder.ServiceAccountTokenResult, error) {
			callbackCalls.Add(1)
			return fetchServiceAccountToken(ctx, client, conf.exchangeURL, conf.serviceKey)
		},
	})
	if err != nil {
		return err
	}
	d, err := qoder.StartDaemon(ctx, qoder.StartDaemonOptions{
		Auth:                     auth,
		PathToQoderCLIExecutable: conf.cliPath,
		Env:                      createCLIEnvironment(conf),
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.Stop()) }()
	maxTurns := 1
	options := qoder.Options{
		Daemon:   d,
		Model:    &conf.model,
		MaxTurns: &maxTurns,
	}
	var observed bool
	for attempt := 1; attempt <= conf.attempts; attempt++ {
		fmt.Printf("[attempt %d/%d] brand=%s environment=%s model=%s\n", attempt, conf.attempts, conf.brand, conf.environment, conf.model)
		observed, err = runAttempt(ctx, attempt, options)
		if err != nil {
			return err
		}
		if observed {
			break
		}
	}
	if callbackCalls.Load() == 0 {
		return errors.New("CLI 未调用宿主 SAT 回调")
	}
	if conf.requireQueue && !observed {
		return fmt.Errorf("%d 次尝试中均未进入模型排队", conf.attempts)
	}
	fmt.Println("SAT 回调、模型目录和推理均已验证")
	if observed {
		fmt.Println("模型排队恢复已验证")
	}
	return nil
}
