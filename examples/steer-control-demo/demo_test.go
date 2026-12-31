package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

func TestRawUserMessagePreservesControlFields(t *testing.T) {
	message := userMessage("remember this", "message-1")
	priority, shouldQuery := "now", false
	message.Priority, message.ShouldQuery = &priority, &shouldQuery
	var data bytes.Buffer
	if err := json.NewEncoder(&data).Encode(message); err != nil {
		t.Fatal(err)
	}
	const want = `{"type":"user","message":{"role":"user","content":[{"type":"text","text":"remember this"}]},"parent_tool_use_id":null,"priority":"now","shouldQuery":false,"uuid":"message-1"}` + "\n"
	if data.String() != want {
		t.Fatalf("message = %s, want %s", data.String(), want)
	}
}

func TestHeadlessOutputWithUnrelatedPayloads(t *testing.T) {
	frames := strings.NewReader(`
{"type":"system","subtype":"memory_consumption","result":{"status":"success"}}
{"type":"user","message":{"role":"user","content":"example"}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}
{"type":"result","subtype":"success","result":"done"}
`)
	session := &headlessSession{output: make(chan headlessMessage, 4)}
	if err := session.readOutput(context.Background(), frames, "test", false); err != nil {
		t.Fatal(err)
	}
	<-session.output
	<-session.output
	if assistant := <-session.output; !assistant.callsBash() {
		t.Fatal("assistant Bash call was not detected")
	}
	if result := <-session.output; !result.Turn.successful() || result.Turn.Result != "done" {
		t.Fatalf("unexpected terminal result: %+v", result.Turn)
	}
}

func TestPendingInputAcknowledgesOrderedWrites(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	input := &pendingInput{
		written:  make(chan struct{}),
		messages: []qoder.SDKUserMessage{userMessage("first", "1"), userMessage("second", "2")},
	}
	for _, id := range []string{"1", "2"} {
		message, err := input.Next(ctx)
		if err != nil || message.UUID == nil || *message.UUID != id {
			t.Fatalf("Next = %+v, %v, want %q", message, err, id)
		}
		select {
		case <-input.written:
			t.Fatal("input acknowledged before SDK could write the final message")
		default:
		}
	}
	returned := make(chan error, 1)
	go func() {
		_, err := input.Next(ctx)
		returned <- err
	}()
	<-input.written
	cancel()
	if err := <-returned; !errors.Is(err, context.Canceled) {
		t.Fatalf("pending Next error = %v, want context.Canceled", err)
	}
}
