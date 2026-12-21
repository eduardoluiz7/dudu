// Package ai conversa com modelos de linguagem pela API compatível com a da OpenAI
// (/chat/completions), que Groq e Gemini oferecem no plano grátis.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// URLs base das APIs compatíveis com a OpenAI.
const (
	GroqURL   = "https://api.groq.com/openai/v1"
	GeminiURL = "https://generativelanguage.googleapis.com/v1beta/openai"
)

// Message é uma mensagem da conversa.
type Message struct {
	Role       string     `json:"role"` // system | user | assistant | tool
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// ToolCall é um pedido do modelo para rodar uma ferramenta.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

// FunctionCall traz o nome da ferramenta e os argumentos em JSON.
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Tool descreve uma ferramenta que o modelo pode chamar.
type Tool struct {
	Type     string   `json:"type"` // sempre "function"
	Function Function `json:"function"`
}

// Function é o nome, a descrição e o JSON Schema dos parâmetros de uma ferramenta.
type Function struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Parameters  any    `json:"parameters"`
}

// Provider é um serviço de IA.
type Provider struct {
	Name    string // só para logs, ex.: "groq"
	BaseURL string
	APIKey  string
	Model   string
}

// Client tenta os provedores em ordem: se um falhar (cota, rede, erro), passa para o próximo.
type Client struct {
	providers []Provider
	http      *http.Client
}

// NewClient cria o cliente. timeout vale para cada chamada.
func NewClient(timeout time.Duration, providers ...Provider) *Client {
	return &Client{providers: providers, http: &http.Client{Timeout: timeout}}
}

// Names lista os provedores configurados, na ordem em que são tentados.
func (c *Client) Names() []string {
	out := make([]string, len(c.providers))
	for i, p := range c.providers {
		out[i] = p.Name + " (" + p.Model + ")"
	}
	return out
}

// Chat manda a conversa e devolve a resposta do modelo, que pode ter texto ou ToolCalls.
func (c *Client) Chat(ctx context.Context, msgs []Message, tools []Tool) (Message, error) {
	if len(c.providers) == 0 {
		return Message{}, errors.New("nenhum provedor de IA configurado")
	}
	var errs []error
	for _, p := range c.providers {
		m, err := c.chat(ctx, p, msgs, tools)
		if err != nil && len(tools) > 0 && toolUseFailed(err) {
			m, err = c.chat(ctx, p, msgs, nil)
		}
		if err == nil {
			return m, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", p.Name, err))
		if ctx.Err() != nil {
			break
		}
	}
	return Message{}, errors.Join(errs...)
}

// APIError é uma resposta de erro do provedor.
type APIError struct {
	Status  int
	Code    string // ex.: "tool_use_failed", "invalid_api_key"
	Message string
}

// toolUseFailed diz se o modelo gerou uma chamada de ferramenta malformada (acontece com alguns
// modelos na Groq em conversa sem ação). Aí vale tentar de novo sem ferramentas.
func toolUseFailed(err error) bool {
	var e *APIError
	if !errors.As(err, &e) || e.Status != http.StatusBadRequest {
		return false
	}
	return e.Code == "tool_use_failed" || strings.Contains(strings.ToLower(e.Message), "failed to call a function")
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

type chatRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Tools       []Tool    `json:"tools,omitempty"`
	ToolChoice  string    `json:"tool_choice,omitempty"`
	Temperature float64   `json:"temperature"`
	MaxTokens   int       `json:"max_tokens"`
}

type chatResponse struct {
	Choices []struct {
		Message Message `json:"message"`
	} `json:"choices"`
}

func (c *Client) chat(ctx context.Context, p Provider, msgs []Message, tools []Tool) (Message, error) {
	req := chatRequest{Model: p.Model, Messages: msgs, Tools: tools, Temperature: 0.3, MaxTokens: 2048}
	if len(tools) > 0 {
		req.ToolChoice = "auto"
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Message{}, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Message{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Authorization", "Bearer "+p.APIKey)

	resp, err := c.http.Do(hreq)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Message{}, err
	}
	if resp.StatusCode != http.StatusOK {
		code, msg := errorMessage(raw)
		return Message{}, &APIError{Status: resp.StatusCode, Code: code, Message: msg}
	}
	var out chatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Message{}, fmt.Errorf("resposta inválida: %w", err)
	}
	if len(out.Choices) == 0 {
		return Message{}, errors.New("resposta sem choices")
	}
	return out.Choices[0].Message, nil
}

type apiErrorBody struct {
	Error struct {
		Message string `json:"message"`
		Code    any    `json:"code"` // texto na OpenAI/Groq, número no Gemini
	} `json:"error"`
}

// errorMessage tira o código e a mensagem de erro do corpo (formato da OpenAI ou lista do Gemini).
func errorMessage(raw []byte) (code, msg string) {
	var one apiErrorBody
	if json.Unmarshal(raw, &one) == nil && one.Error.Message != "" {
		return codeString(one.Error.Code), one.Error.Message
	}
	var list []apiErrorBody
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 && list[0].Error.Message != "" {
		return codeString(list[0].Error.Code), list[0].Error.Message
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200]
	}
	return "", s
}

func codeString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
