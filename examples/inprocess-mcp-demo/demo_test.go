package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestExampleTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	config, err := createServer()
	if err != nil {
		t.Fatal(err)
	}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server, err := config.Instance.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "examples-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	weather, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_weather",
		Arguments: map[string]any{"city": "San Francisco"},
	})
	if err != nil || weather.IsError {
		t.Fatalf("weather: %+v, %v", weather, err)
	}
	var report weatherReport
	if err := json.Unmarshal([]byte(weather.Content[0].(*mcp.TextContent).Text), &report); err != nil || report.TemperatureC != 15 {
		t.Fatalf("weather result: %+v, %v", report, err)
	}
	converted, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "convert_temperature",
		Arguments: map[string]any{
			"from":  "C",
			"to":    "F",
			"value": report.TemperatureC,
		},
	})
	if err != nil || converted.IsError {
		if converted == nil {
			t.Fatalf("temperature: %v", err)
		}
		t.Fatalf("temperature: %s, %v", converted.Content[0].(*mcp.TextContent).Text, err)
	}
	var result struct {
		Converted float64 `json:"converted"`
	}
	if err := json.Unmarshal([]byte(converted.Content[0].(*mcp.TextContent).Text), &result); err != nil || result.Converted != 59 {
		t.Fatalf("temperature result: %+v, %v", result, err)
	}
}
