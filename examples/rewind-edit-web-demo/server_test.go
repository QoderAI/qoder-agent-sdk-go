package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

func demoFixture(ctx context.Context) *webDemo {
	return &webDemo{
		state: demoState{
			Workspace: "test-workspace",
			Connected: true,
			Phase:     "idle",
			Timeline:  []timelineItem{},
		},
		input:       make(pushableInput, 1),
		sseClients:  make(map[chan []byte]struct{}),
		rewindScope: "both",
		sessionCtx:  ctx,
	}
}

func request(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, path, strings.NewReader(body)))
	return response
}

func TestStreamPreviewAndApply(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	d := demoFixture(ctx)
	var rewinds int
	d.rewind = func(_ context.Context, target string, opts *qoder.RewindOptions) (qoder.RewindResult, error) {
		rewinds++
		if opts.Scope == nil || *opts.Scope != "both" {
			t.Fatalf("wrong rewind scope: %v", opts.Scope)
		}
		removed, files := []string{target}, []string{"demo.txt"}
		result := qoder.RewindResult{
			Scope:               "both",
			TargetUserMessageID: target,
			RemovedMessageIDs:   &removed,
			FilesChanged:        &files,
		}
		if opts.DryRun != nil && *opts.DryRun {
			result.Status = "ready"
		} else {
			result.Status = "success"
		}
		return result, nil
	}
	handler := d.routes()
	server := httptest.NewServer(handler)
	defer server.Close()
	for path, content := range map[string]string{
		"/":           "edit-dialog",
		"/app.js":     "new EventSource('/api/events')",
		"/styles.css": ".is-rewound",
	} {
		response := request(handler, "GET", path, "")
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), content) {
			t.Fatalf("static file %s returned %d", path, response.Code)
		}
	}
	sseRequest, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := server.Client().Do(sseRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if got := stream.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("content type = %q", got)
	}
	reader := bufio.NewReader(stream.Body)
	nextState := func() demoState {
		t.Helper()
		event, err := reader.ReadString('\n')
		if err != nil || event != "event: state\n" {
			t.Fatalf("event = %q, err = %v", event, err)
		}
		data, err := reader.ReadString('\n')
		if err != nil || !strings.HasPrefix(data, "data: ") {
			t.Fatalf("data = %q, err = %v", data, err)
		}
		line, err := reader.ReadString('\n')
		if err != nil || line != "\n" {
			t.Fatalf("separator = %q, err = %v", line, err)
		}
		var state demoState
		if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	if state := nextState(); !state.Connected || state.Busy || len(state.Timeline) != 0 {
		t.Fatalf("unexpected initial state: %+v", state)
	}
	messageResponse := request(handler, "POST", "/api/messages", `{"text":"  Original  "}`)
	if messageResponse.Code != http.StatusAccepted {
		t.Fatalf("message returned %d: %s", messageResponse.Code, messageResponse.Body)
	}
	var accepted struct {
		MessageID string `json:"messageId"`
	}
	if err := json.Unmarshal(messageResponse.Body.Bytes(), &accepted); err != nil || accepted.MessageID == "" {
		t.Fatalf("missing original message ID: %s", messageResponse.Body)
	}
	message, err := d.input.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := message.Message.Content.(protocol.BlocksContent); *message.UUID != accepted.MessageID || *got[0].Text != "Original" {
		t.Fatalf("unexpected query input: %+v", message)
	}
	if state := nextState(); !state.Busy || state.Phase != "responding" || !state.Timeline[0].Editable {
		t.Fatalf("unexpected responding state: %+v", state)
	}
	path := "/api/messages/" + accepted.MessageID
	if response := request(handler, "POST", path+"/rewind-preview", "{}"); response.Code != http.StatusConflict {
		t.Fatalf("busy preview returned %d", response.Code)
	}
	d.consumeMessage(timelineMessage{Type: "result", Subtype: "success"})
	if state := nextState(); state.Busy || state.Phase != "idle" || state.Timeline[1].Type != "result" {
		t.Fatalf("unexpected idle state: %+v", state)
	}
	preview := request(handler, "POST", path+"/rewind-preview", "{}").Result()
	var result qoder.RewindResult
	if err := json.NewDecoder(preview.Body).Decode(&result); preview.StatusCode != http.StatusOK || err != nil || result.Status != "ready" {
		t.Fatalf("preview: HTTP %d, result %+v, err %v", preview.StatusCode, result, err)
	}
	preview.Body.Close()
	if state := nextState(); !state.Busy || state.Phase != "previewing" {
		t.Fatalf("unexpected preview state: %+v", state)
	}
	if state := nextState(); state.Busy || !state.Timeline[0].Active || state.LastRewind != nil {
		t.Fatalf("preview changed active branch: %+v", state)
	}
	apply := request(handler, "POST", path+"/edit", `{"text":"Replacement"}`)
	if apply.Code != http.StatusAccepted {
		t.Fatalf("edit returned %d: %s", apply.Code, apply.Body)
	}
	var edited struct {
		NewMessageID string `json:"newMessageId"`
		Submitted    bool   `json:"submitted"`
	}
	if err := json.Unmarshal(apply.Body.Bytes(), &edited); err != nil || !edited.Submitted || edited.NewMessageID == accepted.MessageID {
		t.Fatalf("edit response: %s", apply.Body)
	}
	message, err = d.input.Next(ctx)
	if err != nil || message.UUID == nil || *message.UUID != edited.NewMessageID {
		t.Fatalf("replacement was not submitted: %+v, %v", message, err)
	}
	if state := nextState(); !state.Busy || state.Phase != "rewinding" {
		t.Fatalf("unexpected rewind state: %+v", state)
	}
	if state := nextState(); len(state.Timeline) != 3 || state.Timeline[0].Active || state.Timeline[1].Active || state.Timeline[2].Type != "rewind" {
		t.Fatalf("original branch remains active: %+v", state)
	}
	if state := nextState(); state.Phase != "responding" || len(state.Timeline) != 4 || state.Timeline[3].EditedFrom != accepted.MessageID {
		t.Fatalf("replacement state: %+v", state)
	}
	d.consumeMessage(timelineMessage{Type: "result", Subtype: "success"})
	if state := nextState(); state.Busy || state.LastRewind == nil || state.LastRewind.Status != "success" {
		t.Fatalf("unexpected completed state: %+v", state)
	}
	if response := request(handler, "POST", path+"/rewind-preview", "{}"); response.Code != http.StatusNotFound || rewinds != 2 {
		t.Fatalf("inactive target returned %d with %d rewind calls", response.Code, rewinds)
	}
}

func TestPartialRewindDoesNotSubmit(t *testing.T) {
	d := demoFixture(context.Background())
	d.state.Timeline = append(d.state.Timeline, d.hostUserItem("original", "before", ""))
	d.rewind = func(_ context.Context, id string, _ *qoder.RewindOptions) (qoder.RewindResult, error) {
		problem := "Unable to restore one file"
		return qoder.RewindResult{
			Status:              "partial",
			TargetUserMessageID: id,
			Error:               &problem,
		}, nil
	}
	handler := d.routes()
	response := request(handler, "POST", "/api/messages/before/edit", `{"text":"replacement"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"submitted":false`) {
		t.Fatalf("partial response = %d %s", response.Code, response.Body)
	}
	stateResponse := request(handler, "GET", "/api/state", "")
	var state demoState
	if err := json.Unmarshal(stateResponse.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Timeline) != 2 || state.Timeline[0].Active || state.Busy || state.Phase != "error" || state.LastError == nil || len(d.input) != 0 {
		t.Fatalf("unexpected state after partial rewind: %+v", state)
	}
	if got := request(handler, "POST", "/api/messages", `{"text":false}`); got.Code != http.StatusBadRequest {
		t.Fatalf("invalid text returned %d", got.Code)
	}
	if got := request(handler, "POST", "/api/messages", strings.Repeat(" ", 1_000_001)); got.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body returned %d", got.Code)
	}
}

func TestTimelineHistoryAndToolContent(t *testing.T) {
	d := demoFixture(context.Background())
	message := timelineMessage{
		Type:    "user",
		UUID:    "history-id",
		Message: json.RawMessage(`{"content":" text from history "}`),
	}
	item := d.timelineItemFromMessage(message, "history")
	if item.ID != "history-id" || item.Source != "history" || !item.Editable || item.Text != "text from history" {
		t.Fatalf("history timeline item: %+v", item)
	}
	message.Message = json.RawMessage(`{"content":[{"type":"text","text":"text"},{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"failed"}]}`)
	item = d.timelineItemFromMessage(message, "cli")
	if item.Editable || item.Text != "" || item.Blocks[1]["toolUseId"] != "t1" || item.Blocks[1]["isError"] != true {
		t.Fatalf("tool timeline item: %+v", item)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.input.Next(ctx); err != context.Canceled {
		t.Fatalf("cancelled stream returned %v", err)
	}
}
