package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChatFallsBackToNextProvider(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"message":"rate limit"}}`))
	}))
	defer down.Close()

	var got chatRequest
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer k2" {
			t.Errorf("path = %s, auth = %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"salvar_nota","arguments":"{\"texto\":\"oi\"}"}}]}}]}`))
	}))
	defer up.Close()

	c := NewClient(time.Second,
		Provider{Name: "a", BaseURL: down.URL + "/v1", APIKey: "k1", Model: "m1"},
		Provider{Name: "b", BaseURL: up.URL + "/v1/", APIKey: "k2", Model: "m2"},
	)
	tools := []Tool{{Type: "function", Function: Function{Name: "salvar_nota", Parameters: map[string]any{"type": "object"}}}}
	m, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "oi"}}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.ToolCalls) != 1 || m.ToolCalls[0].Function.Name != "salvar_nota" {
		t.Fatalf("resposta = %+v", m)
	}
	if got.Model != "m2" || got.ToolChoice != "auto" || len(got.Tools) != 1 {
		t.Errorf("pedido = %+v", got)
	}
}

func TestChatAllFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`[{"error":{"message":"API key not valid"}}]`))
	}))
	defer srv.Close()
	c := NewClient(time.Second, Provider{Name: "gemini", BaseURL: srv.URL, Model: "x"})
	_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "oi"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "API key not valid") {
		t.Fatalf("err = %v", err)
	}
}

func TestChatRetriesWithoutToolsOnToolUseFailed(t *testing.T) {
	var calls []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		json.NewDecoder(r.Body).Decode(&req)
		calls = append(calls, len(req.Tools))
		if len(req.Tools) > 0 {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"message":"Failed to call a function. Please adjust your prompt.","type":"invalid_request_error","code":"tool_use_failed"}}`))
			return
		}
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Tudo ótimo!"}}]}`))
	}))
	defer srv.Close()

	c := NewClient(time.Second, Provider{Name: "groq", BaseURL: srv.URL, Model: "m"})
	tools := []Tool{{Type: "function", Function: Function{Name: "x", Parameters: map[string]any{"type": "object"}}}}
	m, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "beleza?"}}, tools)
	if err != nil || m.Content != "Tudo ótimo!" {
		t.Fatalf("m = %+v, err = %v", m, err)
	}
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 0 {
		t.Errorf("chamadas = %v", calls)
	}
}
