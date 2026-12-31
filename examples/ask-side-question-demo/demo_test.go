package main

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

type queryReplay struct {
	qoder.QueryHandle
	messages []qoder.SDKMessage
}

func (q *queryReplay) Next(context.Context) (qoder.SDKMessage, error) {
	if len(q.messages) == 0 {
		return nil, io.EOF
	}
	message := q.messages[0]
	q.messages = q.messages[1:]
	return message, nil
}

func TestConsumeMainTurnReportsSideQuestionStart(t *testing.T) {
	q := &queryReplay{messages: []qoder.SDKMessage{
		&qoder.SDKControlRequestProgressMessage{Status: "api_retry"},
		&qoder.SDKControlRequestProgressMessage{Status: "started"},
		&qoder.SDKControlRequestProgressMessage{Status: "started"},
		&qoder.SDKResultSuccess{},
	}}
	progress := make(chan struct{}, 1)
	if err := consumeMainTurn(context.Background(), q, progress); err != nil {
		t.Fatal(err)
	}
	if len(progress) != 1 {
		t.Fatal("expected one started notification")
	}
}

func TestConsumeMainTurnRequiresTerminalResult(t *testing.T) {
	if err := consumeMainTurn(context.Background(), &queryReplay{}, nil); !errors.Is(err, io.EOF) {
		t.Fatalf("consumeMainTurn error = %v, want io.EOF", err)
	}
}

func TestConsumeMainTurnDoesNotTreatRetryAsStart(t *testing.T) {
	q := &queryReplay{messages: []qoder.SDKMessage{
		&qoder.SDKControlRequestProgressMessage{Status: "api_retry"},
		&qoder.SDKResultSuccess{},
	}}
	progress := make(chan struct{}, 1)
	if err := consumeMainTurn(context.Background(), q, progress); err != nil {
		t.Fatal(err)
	}
	if len(progress) != 0 {
		t.Fatal("received a started notification for an api_retry event")
	}
}

func TestCheckAnswer(t *testing.T) {
	if err := checkAnswer(&qoder.SideQuestionResult{Response: "The token was VIOLET ARCHIVE 7319."}); err != nil {
		t.Fatal(err)
	}
	for _, answer := range []*qoder.SideQuestionResult{
		nil,
		{Response: "amber current operation"},
		{Response: historicalToken, Synthetic: true},
	} {
		if err := checkAnswer(answer); err == nil {
			t.Fatalf("accepted invalid answer %+v", answer)
		}
	}
}
