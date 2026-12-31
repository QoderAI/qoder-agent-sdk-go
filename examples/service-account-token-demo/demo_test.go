package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
)

func TestTokenExchange(t *testing.T) {
	callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("token request did not carry host credentials")
		}
		var grant struct {
			Audience string `json:"audience"`
			Scope    string `json:"scope"`
		}
		if err := json.NewDecoder(r.Body).Decode(&grant); err != nil || grant.Audience != "qoder" || grant.Scope != "models.read chat.completions" {
			t.Errorf("token grant = %+v, %v", grant, err)
		}
		_, _ = io.WriteString(w, `{"access_token":"fixture-sat","expires_in":3600}`)
	}))
	defer callback.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now()
	result, err := fetchServiceAccountToken(ctx, callback.Client(), callback.URL, "fixture-key")
	if err != nil || result.Token != "fixture-sat" || result.ExpiresAt == nil ||
		*result.ExpiresAt < float64(now.Add(59*time.Minute).UnixMilli()) {
		t.Fatalf("exchange response missing expected token or expiry: %v", err)
	}
}

type scriptedQuery struct {
	qoder.QueryHandle
	messages []qoder.SDKMessage
}

func (q *scriptedQuery) Next(context.Context) (qoder.SDKMessage, error) {
	if len(q.messages) == 0 {
		return nil, io.EOF
	}
	result := q.messages[0]
	q.messages = q.messages[1:]
	return result, nil
}

func TestObserveQueueRecovery(t *testing.T) {
	for _, test := range []struct {
		name     string
		statuses []string
		observed bool
		wantErr  bool
	}{
		{name: "no queue"},
		{name: "closed queue", statuses: []string{"queued", "queued", "ready"}, observed: true},
		{name: "ready out of order", statuses: []string{"ready"}, wantErr: true},
		{name: "missing ready", statuses: []string{"queued"}, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			q := &scriptedQuery{}
			for _, status := range test.statuses {
				q.messages = append(q.messages, &qoder.SDKModelQueueStatusMessage{
					Status:       status,
					RequestSetID: "test-queue",
					ModelKey:     "model",
				})
			}
			q.messages = append(q.messages, &qoder.SDKAssistantMessage{}, &qoder.SDKResultSuccess{})
			got, err := observeInference(context.Background(), q, 1)
			if got != test.observed || (err != nil) != test.wantErr {
				t.Fatalf("observeInference = %v, %v", got, err)
			}
		})
	}
}
