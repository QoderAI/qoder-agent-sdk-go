package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

type fixtureChat struct {
	input   qoder.UserMessages
	session string
	turns   []string
	pending []qoder.SDKMessage
	closed  bool
}

func (q *fixtureChat) Next(ctx context.Context) (qoder.SDKMessage, error) {
	if len(q.pending) == 0 {
		input, err := q.input.Next(ctx)
		if err != nil {
			return nil, err
		}
		blocks, ok := input.Message.Content.(protocol.BlocksContent)
		if !ok || len(blocks) != 1 || blocks[0].Text == nil {
			return nil, errors.New("expected one text block")
		}
		text := *blocks[0].Text
		q.turns = append(q.turns, text)
		tool, child := "Read", "agent-12345678"
		delta, err := json.Marshal(map[string]string{"type": "text_delta", "text": "answer to " + text})
		if err != nil {
			return nil, err
		}
		q.pending = []qoder.SDKMessage{
			&qoder.SDKTaskStartedMessage{
				ToolUseID:   &child,
				TaskID:      "task-1",
				Description: "reviewing",
			},
			&qoder.SDKPartialAssistantMessage{
				ParentToolUseID: &child,
				Event: protocol.BetaRawMessageStreamEvent{
					Type:  "content_block_delta",
					Delta: json.RawMessage(`{"type":"thinking_delta","thinking":"child thinking"}`),
				},
			},
			&qoder.SDKPartialAssistantMessage{Event: protocol.BetaRawMessageStreamEvent{Type: "content_block_start", ContentBlock: &protocol.ContentBlock{Type: "tool_use", Name: &tool}}},
			&qoder.SDKPartialAssistantMessage{Event: protocol.BetaRawMessageStreamEvent{Type: "content_block_delta", Delta: json.RawMessage(`{"type":"input_json_delta","partial_json":"{}"}`)}},
			&qoder.SDKPartialAssistantMessage{Event: protocol.BetaRawMessageStreamEvent{Type: "content_block_stop"}},
			&qoder.SDKUserMessage{Message: protocol.MessageParam{
				Role:    "user",
				Content: protocol.BlocksContent{{Type: "tool_result", Content: json.RawMessage(`"tool result"`)}},
			}},
			&qoder.SDKPartialAssistantMessage{Event: protocol.BetaRawMessageStreamEvent{Type: "content_block_delta", Delta: delta}},
			&qoder.SDKResultSuccess{SessionID: q.session, NumTurns: 1},
		}
	}
	message := q.pending[0]
	q.pending = q.pending[1:]
	return message, nil
}

func (q *fixtureChat) Close() error {
	if q.closed {
		return errors.New("query already closed")
	}
	q.closed = true
	return nil
}

func TestChatStreamsAndRestartsSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var output, debug bytes.Buffer
	term := newTerminal(ctx, strings.NewReader("first\nsecond\n/session\n/clear\nthird\n/session\n/quit\n"), &output)
	var connections []*fixtureChat
	open := func(_ context.Context, params qoder.QueryParams) (chatQuery, error) {
		id := fmt.Sprintf("fixture-%d", len(connections)+1)
		if len(connections) > 0 && !connections[len(connections)-1].closed {
			return nil, errors.New("prior query was not closed before /clear")
		}
		if params.Options.IncludePartialMessages == nil || !*params.Options.IncludePartialMessages || params.Options.CanUseTool == nil || params.Options.Auth == nil {
			return nil, errors.New("query options do not enable streaming, authorization and local CLI auth")
		}
		prompt, ok := params.Prompt.(qoder.StreamPrompt)
		if !ok {
			return nil, errors.New("expected a stream prompt")
		}
		query := &fixtureChat{
			input:   prompt.Messages,
			session: id,
			pending: []qoder.SDKMessage{&qoder.SDKSystemInitMessage{SessionID: id, Model: "lite"}},
		}
		connections = append(connections, query)
		return query, nil
	}
	if err := runChat(ctx, t.TempDir(), toolApproval{terminal: term}, "", "debug.ndjson", &debug, open); err != nil {
		t.Fatal(err)
	}
	if len(connections) != 2 || strings.Join(connections[0].turns, ",") != "first,second" || strings.Join(connections[1].turns, ",") != "third" || !connections[1].closed {
		t.Fatalf("unexpected connections: %+v", connections)
	}
	for _, expected := range []string{"session: fixture-1\n", "session: fixture-2\n", "session cleared", "child_thinking", "tool result", "answer to first", "answer to second", "answer to third", "bye"} {
		if !strings.Contains(output.String(), expected) {
			t.Errorf("output does not contain %q\n%s", expected, &output)
		}
	}
	for _, expected := range []string{`"type":"stream_event"`, `"type":"result"`, `"session_id":"fixture-2"`} {
		if !strings.Contains(debug.String(), expected) {
			t.Errorf("debug log does not contain %s", expected)
		}
	}
}

func TestChatApprovalModesAndAskUser(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	input := map[string]any{"path": "before.txt"}
	var display bytes.Buffer
	interactive := toolApproval{terminal: newTerminal(ctx, strings.NewReader("e\n{\"path\":\"after.txt\"}\nn\nbecause\n"), &display)}
	decision, err := interactive.canUseTool(ctx, "Write", input, qoder.CanUseToolOptions{})
	if allow, ok := decision.(qoder.AllowPermissionResult); err != nil || !ok || (*allow.UpdatedInput)["path"] != "after.txt" {
		t.Fatalf("edit decision = %#v, %v", decision, err)
	}
	decision, err = interactive.canUseTool(ctx, "Write", input, qoder.CanUseToolOptions{})
	if deny, ok := decision.(qoder.DenyPermissionResult); err != nil || !ok || deny.Message != "because" {
		t.Fatalf("denial = %#v, %v", decision, err)
	}
	allowlist := toolApproval{terminal: interactive.terminal, allowedSet: map[string]bool{"Read": true}}
	if decision, err := allowlist.canUseTool(ctx, "Read", input, qoder.CanUseToolOptions{}); err != nil {
		t.Fatal(err)
	} else if _, ok := decision.(qoder.AllowPermissionResult); !ok {
		t.Fatalf("Read decision = %#v", decision)
	}
	if decision, err := allowlist.canUseTool(ctx, "Glob", input, qoder.CanUseToolOptions{}); err != nil {
		t.Fatal(err)
	} else if _, ok := decision.(qoder.DenyPermissionResult); !ok {
		t.Fatalf("Glob decision = %#v", decision)
	}
	questions := json.RawMessage(`[{"header":"Colors","question":"Choose colors","multiSelect":true,"options":[{"label":"Red"},{"label":"Green"},{"label":"Blue"}]}]`)
	auto := toolApproval{terminal: newTerminal(ctx, strings.NewReader("1,3\n"), io.Discard), autoApprove: true}
	decision, err = auto.canUseTool(ctx, "ask_user", map[string]any{"questions": questions}, qoder.CanUseToolOptions{})
	allow, ok := decision.(qoder.AllowPermissionResult)
	if err != nil || !ok {
		t.Fatalf("ask_user decision = %#v, %v", decision, err)
	}
	if answers := (*allow.UpdatedInput)["answers"].(map[string]string); answers["Choose colors"] != "Red, Blue" {
		t.Fatalf("answers = %v", answers)
	}
}
