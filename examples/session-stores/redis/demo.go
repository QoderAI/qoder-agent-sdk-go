package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/google/uuid"
	redis "github.com/redis/go-redis/v9"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
	store "github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/redis/src"
)

// -------------------------------------------------------------------------
// TS 适配层: redis/demo.ts  runTurn
// -------------------------------------------------------------------------
// ctx 控制查询生命周期，以 Next 和 Close 承接 TS 的异步迭代与清理。
func runTurn(ctx context.Context, prompt string, sessionStore qoder.SessionStore, resume *string) (result *qoder.SDKResultSuccess, err error) {
	maxTurns := 1
	options := qoder.Options{
		Auth:         qoder.QodercliAuth(),
		SessionStore: sessionStore,
		Resume:       resume,
		MaxTurns:     &maxTurns,
	}
	if path := os.Getenv("QODERCLI_PATH"); path != "" {
		options.PathToQoderCLIExecutable = &path
	}
	running, err := qoder.Query(ctx, qoder.QueryParams{Prompt: qoder.TextPrompt(prompt), Options: options})
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, running.Close()) }()
	var terminal qoder.SDKResultMessage
	for {
		message, err := running.Next(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if result, ok := message.(qoder.SDKResultMessage); ok {
			terminal = result
		}
	}
	if failure, ok := terminal.(*qoder.SDKResultError); ok {
		return nil, fmt.Errorf("query result %s: %s", failure.Subtype, strings.Join(failure.Errors, ", "))
	}
	result, ok := terminal.(*qoder.SDKResultSuccess)
	if !ok || result.IsError || result.SessionID == "" {
		return nil, errors.New("the query did not finish successfully")
	}
	return result, nil
}

func run(ctx context.Context) error {
	url := os.Getenv("QODER_SESSION_STORE_REDIS_URL")
	if url == "" {
		url = "redis://127.0.0.1:6379"
	}
	options, err := redis.ParseURL(url)
	if err != nil {
		return err
	}
	options.ContextTimeoutEnabled = true
	options.MaxRetries = -1
	client := redis.NewClient(options)
	defer client.Close()
	if err := client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("connect to Redis: %w", err)
	}
	defer qoder.ShutdownDaemon()
	prefix, exists := os.LookupEnv("QODER_SESSION_STORE_REDIS_PREFIX")
	if !exists {
		prefix = "qoder:session-store:example"
	}
	sessionStore := store.NewRedisSessionStore(store.RedisSessionStoreOptions{Client: client, Prefix: prefix})
	marker := "QODER-SESSION-STORE-" + uuid.NewString()
	first, err := runTurn(ctx, "Remember this exact marker: "+marker+". Reply only with the marker.", sessionStore, nil)
	if err != nil {
		return fmt.Errorf("initial query: %w", err)
	}
	messages, err := qoder.GetSessionMessages(ctx, first.SessionID, &qoder.GetSessionMessagesOptions{SessionStore: sessionStore})
	if err != nil {
		return fmt.Errorf("load Redis transcript: %w", err)
	}
	if len(messages) == 0 {
		return errors.New("the first query did not persist a Redis transcript")
	}
	resumed, err := runTurn(ctx, "What exact marker did I ask you to remember? Reply only with the marker.", sessionStore, &first.SessionID)
	if err != nil {
		return fmt.Errorf("resumed query: %w", err)
	}
	if resumed.SessionID != first.SessionID || !strings.Contains(resumed.Result, marker) {
		return errors.New("the Redis-backed resume round-trip failed")
	}
	fmt.Printf("Verified Redis resume for %s.\n", first.SessionID)
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
