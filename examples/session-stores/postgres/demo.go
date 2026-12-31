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
	"github.com/jackc/pgx/v5/pgxpool"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/examples/session-stores/postgres/src"
)

// -------------------------------------------------------------------------
// TS 适配层: postgres/demo.ts  runTurn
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
	url := os.Getenv("QODER_SESSION_STORE_POSTGRES_URL")
	if url == "" {
		url = "postgresql://qoder:qoder@127.0.0.1:5432/qoder_session_store"
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	defer qoder.ShutdownDaemon()
	tableName := os.Getenv("QODER_SESSION_STORE_POSTGRES_TABLE")
	if tableName == "" {
		tableName = "qoder_session_entries_example"
	}
	sessionStore, err := postgres.NewPostgresSessionStore(postgres.PostgresSessionStoreOptions{Pool: pool, TableName: tableName})
	if err != nil {
		return err
	}
	if err := sessionStore.EnsureSchema(ctx); err != nil {
		return fmt.Errorf("initialize PostgreSQL schema: %w", err)
	}
	marker := "QODER-SESSION-STORE-" + uuid.NewString()
	first, err := runTurn(ctx, "Remember this exact marker: "+marker+". Reply only with the marker.", sessionStore, nil)
	if err != nil {
		return fmt.Errorf("initial query: %w", err)
	}
	messages, err := qoder.GetSessionMessages(ctx, first.SessionID, &qoder.GetSessionMessagesOptions{SessionStore: sessionStore})
	if err != nil {
		return fmt.Errorf("load PostgreSQL transcript: %w", err)
	}
	if len(messages) == 0 {
		return errors.New("the first query did not persist a PostgreSQL transcript")
	}
	resumed, err := runTurn(ctx, "What exact marker did I ask you to remember? Reply only with the marker.", sessionStore, &first.SessionID)
	if err != nil {
		return fmt.Errorf("resumed query: %w", err)
	}
	if resumed.SessionID != first.SessionID || !strings.Contains(resumed.Result, marker) {
		return errors.New("the PostgreSQL-backed resume round-trip failed")
	}
	fmt.Printf("Verified PostgreSQL resume for %s.\n", first.SessionID)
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
