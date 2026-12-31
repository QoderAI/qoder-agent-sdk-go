package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

func TestValidateNativeMemoryPreservesOrderAndDefaults(t *testing.T) {
	var memory qoder.EffectiveMemoryConfig
	data := `{"enabled":true,"requester":"sdk","mode":"native","generationEnabled":true,"turnCompleteEnabled":true,"consumptionEnabled":true,"roots":[{"id":"user","access":"read-write"},{"id":"project","access":"read-write"}]}`
	if err := json.Unmarshal([]byte(data), &memory); err != nil {
		t.Fatal(err)
	}
	if err := validateNativeMemory(&memory, []string{"user", "project"}); err != nil {
		t.Fatal(err)
	}
	if err := validateNativeMemory(&memory, []string{"project", "user"}); err == nil {
		t.Fatal("accepted roots in the wrong order")
	}
	memory.TurnCompleteEnabled = false
	if err := validateNativeMemory(&memory, []string{"user", "project"}); err == nil {
		t.Fatal("accepted disabled TurnComplete generation")
	}
}

func TestValidateConsumptionAllowsMissingMemoryFile(t *testing.T) {
	var result qoder.MemoryConsumptionResult
	data := `{"status":"partial","files":[{"id":"user","status":"loaded"},{"id":"project","status":"missing"}]}`
	if err := json.Unmarshal([]byte(data), &result); err != nil {
		t.Fatal(err)
	}
	if err := validateConsumption(result, []string{"user", "project"}); err != nil {
		t.Fatal(err)
	}
	result.Files[1].Status = "failed"
	if err := validateConsumption(result, []string{"user", "project"}); err == nil {
		t.Fatal("accepted an unexpected file status")
	}
}

func TestBothScopesDisabledFailsBeforeSpawningCLI(t *testing.T) {
	missingCLI := "does-not-exist.exe"
	if err := checkBothScopesDisabled(context.Background(), qoder.Options{
		Auth:                     qoder.QodercliAuth(),
		PathToQoderCLIExecutable: &missingCLI,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckNativeMemoryWithInitializationAndConsumption(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	transport := &nativeMemoryTransport{
		output: make(chan protocol.StdoutMessage, 2),
		closed: make(chan struct{}),
	}
	noUserScope := false
	options := qoder.Options{
		Auth:      qoder.QodercliAuth(),
		Transport: transport,
		Memory:    qoder.NativeMemoryOptions{UserScope: &noUserScope},
	}
	if err := checkMemory(ctx, options, "native project-only", []string{"project"}); err != nil {
		t.Fatal(err)
	}
}

type nativeMemoryTransport struct {
	output chan protocol.StdoutMessage
	closed chan struct{}
}

func (t *nativeMemoryTransport) Create(qoder.QueryTransportCreateOptions) (qoder.Transport, error) {
	return t, nil
}

func (t *nativeMemoryTransport) Initialize(context.Context) error { return nil }
func (t *nativeMemoryTransport) IsReady() bool                    { return true }
func (t *nativeMemoryTransport) ReadMessages() qoder.StdoutMessages {
	return t
}
func (t *nativeMemoryTransport) EndInput() {}
func (t *nativeMemoryTransport) Close() error {
	close(t.closed)
	return nil
}

func (t *nativeMemoryTransport) Next(ctx context.Context) (protocol.StdoutMessage, error) {
	select {
	case message := <-t.output:
		return message, nil
	case <-t.closed:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t *nativeMemoryTransport) Write(data string) error {
	var wire struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Type   string `json:"type"`
			Memory struct {
				Requester string `json:"requester"`
				Mode      string `json:"mode"`
				UserScope *bool  `json:"userScope"`
			} `json:"memory"`
		} `json:"request"`
	}
	if err := json.Unmarshal([]byte(data), &wire); err != nil {
		return err
	}
	if wire.Type != "control_request" {
		return fmt.Errorf("unexpected frame sent by no-input demo: %s", data)
	}
	result := `{}`
	switch wire.Request.Type {
	case "initialize":
		memory := wire.Request.Memory
		if memory.Requester != "sdk" || memory.Mode != "native" || memory.UserScope == nil || *memory.UserScope {
			return fmt.Errorf("unexpected initialize memory config: %s", data)
		}
		result = `{"memory":{"enabled":true,"requester":"sdk","mode":"native","generationEnabled":true,"turnCompleteEnabled":true,"consumptionEnabled":true,"roots":[{"id":"project","access":"read-write"}]}}`
	case "flush_memory":
	default:
		return fmt.Errorf("unexpected control request: %s", data)
	}
	response := fmt.Sprintf(`{"type":"control_response","response":{"subtype":"success","request_id":%q,"response":%s}}`, wire.RequestID, result)
	frame, err := protocol.DecodeStdoutMessage([]byte(response))
	if err != nil {
		return err
	}
	t.output <- frame
	if wire.Request.Type == "initialize" {
		const consumption = `{"type":"system","subtype":"memory_consumption","result":{"status":"partial","files":[{"id":"project","path":"MEMORY.md","status":"missing"}]}}`
		frame, err := protocol.DecodeStdoutMessage([]byte(consumption))
		if err != nil {
			return err
		}
		t.output <- frame
	}
	return nil
}
