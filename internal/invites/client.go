// Package invites fala com o endpoint interno de convites do app de casamentos.
package invites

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

// Limites aceitos pelo endpoint, em horas.
const (
	MinHours     = 1
	MaxHours     = 720
	DefaultHours = 168
)

// Invite é a resposta do endpoint ao criar um convite.
type Invite struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Erros que o bot sabe explicar ao usuário.
var (
	ErrUnauthorized = errors.New("token do endpoint de convites recusado (401)")
	ErrBadRequest   = errors.New("pedido de convite recusado (400)")
	ErrServer       = errors.New("erro no endpoint de convites")
)

// APIError carrega o status e a mensagem devolvidos pelo endpoint.
type APIError struct {
	Status  int
	Message string
	kind    error
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%v: status %d", e.kind, e.Status)
	}
	return fmt.Sprintf("%v: status %d: %s", e.kind, e.Status, e.Message)
}

func (e *APIError) Unwrap() error { return e.kind }

// Client chama POST {baseURL}/internal/invites.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewClient cria um cliente. Se httpClient for nil, usa um com o timeout dado.
func NewClient(baseURL, token string, timeout time.Duration, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    httpClient,
	}
}

type createRequest struct {
	Note           string `json:"note,omitempty"`
	ExpiresInHours int    `json:"expires_in_hours,omitempty"`
}

// Create gera um convite. hours = 0 deixa o endpoint usar o padrão (168 h).
func (c *Client) Create(ctx context.Context, note string, hours int) (Invite, error) {
	if hours != 0 && (hours < MinHours || hours > MaxHours) {
		return Invite{}, fmt.Errorf("validade deve ficar entre %d e %d horas", MinHours, MaxHours)
	}

	body, err := json.Marshal(createRequest{Note: note, ExpiresInHours: hours})
	if err != nil {
		return Invite{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/internal/invites", bytes.NewReader(body))
	if err != nil {
		return Invite{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return Invite{}, fmt.Errorf("chamando endpoint de convites: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return Invite{}, fmt.Errorf("lendo resposta de convites: %w", err)
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return Invite{}, apiError(resp.StatusCode, raw)
	}

	var inv Invite
	if err := json.Unmarshal(raw, &inv); err != nil {
		return Invite{}, fmt.Errorf("resposta de convites inválida: %w", err)
	}
	if inv.URL == "" {
		return Invite{}, errors.New("resposta de convites sem url")
	}
	return inv, nil
}

func apiError(status int, raw []byte) error {
	kind := ErrServer
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		kind = ErrUnauthorized
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		kind = ErrBadRequest
	}
	return &APIError{Status: status, Message: errorMessage(raw), kind: kind}
}

// errorMessage tenta extrair {"error": "..."} ou {"message": "..."}; senão devolve o texto cru, curto.
func errorMessage(raw []byte) string {
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &body) == nil {
		if body.Error != "" {
			return body.Error
		}
		if body.Message != "" {
			return body.Message
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
