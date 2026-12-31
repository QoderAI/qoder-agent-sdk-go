package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

type fixtureSession struct {
	input  sessionInput
	file   string
	active *[]qoder.SessionMessage
	closed bool
	steps  *[]string
}

func (q *fixtureSession) Next(ctx context.Context) (qoder.SDKMessage, error) {
	message, err := q.input.Next(ctx)
	if err != nil {
		return nil, err
	}
	if message.UUID == nil || message.Message.Role != "user" {
		return nil, errors.New("invalid user message")
	}
	for _, prior := range *q.active {
		if prior.UUID == *message.UUID {
			return nil, errors.New("input UUID reused")
		}
	}
	*q.active = append(*q.active, qoder.SessionMessage{UUID: *message.UUID, Type: "user"})
	blocks, ok := message.Message.Content.(protocol.BlocksContent)
	if !ok || len(blocks) != 1 || blocks[0].Text == nil {
		return nil, errors.New("expected a single text block")
	}
	text := *blocks[0].Text
	for _, value := range []string{"KEEP", "OLD", "EDITED"} {
		if strings.Contains(text, "with exactly "+value+" and no trailing newline") {
			*q.steps = append(*q.steps, value)
			if err := os.WriteFile(q.file, []byte(value), 0600); err != nil {
				return nil, err
			}
			return &qoder.SDKResultSuccess{SessionID: "session-test"}, nil
		}
	}
	if !strings.Contains(text, "corrected conversation branch") {
		return nil, errors.New("unexpected prompt")
	}
	*q.steps = append(*q.steps, "resume")
	return &qoder.SDKResultSuccess{SessionID: "session-test"}, nil
}

func (q *fixtureSession) Rewind(_ context.Context, id string, options *qoder.RewindOptions) (qoder.RewindResult, error) {
	messages := *q.active
	if q.closed || len(messages) != 2 || id != messages[1].UUID || options.Scope == nil || *options.Scope != "both" {
		return qoder.RewindResult{}, errors.New("unexpected rewind call")
	}
	removed := []string{id}
	result := qoder.RewindResult{
		Scope:               "both",
		TargetUserMessageID: id,
		RemovedMessageIDs:   &removed,
	}
	if options.DryRun != nil && *options.DryRun {
		*q.steps = append(*q.steps, "preview")
		result.Status = "ready"
		return result, nil
	}
	*q.steps = append(*q.steps, "rewind")
	*q.active = messages[:1]
	result.Status = "success"
	return result, os.WriteFile(q.file, []byte("KEEP"), 0600)
}

func (q *fixtureSession) Close() error {
	if q.closed {
		return errors.New("query closed twice")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := q.input.Next(ctx)
	if !errors.Is(err, io.EOF) {
		return errors.New("input must end before query closes")
	}
	q.closed = true
	*q.steps = append(*q.steps, "close")
	return nil
}

func TestRewindEditAndResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cwd := t.TempDir()
	var steps []string
	var active []qoder.SessionMessage
	var previous *fixtureSession
	open := func(_ context.Context, input sessionInput, dir string, resume *string, checkpoint bool, tools []string) (rewindQuery, error) {
		if dir != cwd {
			t.Fatalf("workspace = %s", dir)
		}
		if previous == nil {
			if resume != nil || !checkpoint || !slices.Equal(tools, []string{"Write"}) {
				t.Fatal("wrong initial options")
			}
		} else if !previous.closed || resume == nil || *resume != "session-test" || checkpoint || len(tools) != 0 {
			t.Fatal("wrong resume options or prior session still open")
		}
		previous = &fixtureSession{
			input:  input,
			file:   filepath.Join(cwd, "branch.txt"),
			active: &active,
			steps:  &steps,
		}
		return previous, nil
	}
	get := func(_ context.Context, id string, opts *qoder.GetSessionMessagesOptions) ([]qoder.SessionMessage, error) {
		if !previous.closed || id != "session-test" || opts.Dir == nil || *opts.Dir != cwd || opts.View != nil {
			t.Fatal("expected to read active history after closing the resumed session")
		}
		return active, nil
	}
	var output bytes.Buffer
	if err := runSession(ctx, cwd, &output, open, get); err != nil {
		t.Fatal(err)
	}
	if want := []string{"KEEP", "OLD", "preview", "rewind", "EDITED", "close", "resume", "close"}; !slices.Equal(steps, want) {
		t.Fatalf("steps = %v, want %v", steps, want)
	}
	var result struct {
		OK                   bool     `json:"ok"`
		ActiveUserMessageIDs []string `json:"activeUserMessageIds"`
		FinalFileContent     string   `json:"finalFileContent"`
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.OK || result.FinalFileContent != "EDITED" || len(result.ActiveUserMessageIDs) != 3 {
		t.Fatalf("unexpected output: %s", &output)
	}
}
