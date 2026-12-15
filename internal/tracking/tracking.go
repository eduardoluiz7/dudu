// Package tracking consulta o rastreio de encomendas na API do PacoteVício (pacotevicio.dev).
//
// O plano gratuito dá 1.000 consultas por mês, detecta a transportadora pelo código e cobre
// Correios, AliExpress/Cainiao, Shopee, Jadlog, J&T, Total Express e Anjun. A condição do
// plano gratuito é mostrar um link para o PacoteVício junto do rastreio (veja Attribution).
package tracking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Attribution é o link exigido pelo plano gratuito do PacoteVício ("um link para o PacoteVício
// abaixo do rastreamento"). Fica curto, e as mensagens de rastreio vão sem prévia de link.
const Attribution = "via pacotevicio.dev"

// DefaultBaseURL é a URL da API.
const DefaultBaseURL = "https://api.pacotevicio.dev"

var (
	// ErrNotFound: a transportadora ainda não tem informação desse código.
	ErrNotFound = errors.New("código sem informações ainda")
	// ErrUnauthorized: chave da API ausente ou inválida.
	ErrUnauthorized = errors.New("chave da API de rastreio recusada")
	// ErrQuota: acabou a cota do período.
	ErrQuota = errors.New("cota da API de rastreio esgotada")
	// ErrAccess: chave válida, mas a conta não pode usar a API (assinatura inativa,
	// telefone não verificado no plano Básico, conta suspensa).
	ErrAccess = errors.New("conta da API de rastreio sem acesso")
	// ErrInvalidCode: o código não é aceito (formato inválido, transportadora não detectada
	// ou J&T sem documento).
	ErrInvalidCode = errors.New("código de rastreio não aceito")
)

// APIError é um erro devolvido pela API, com o error.code dela.
type APIError struct {
	Status  int
	Code    string
	Message string
	kind    error
}

func (e *APIError) Error() string {
	return fmt.Sprintf("PacoteVício %d %s: %s", e.Status, e.Code, e.Message)
}

// Unwrap permite errors.Is(err, ErrUnauthorized) e afins.
func (e *APIError) Unwrap() error { return e.kind }

// ErrorCode devolve o error.code da API, ou "" se err não veio dela.
func ErrorCode(err error) string {
	var e *APIError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

type apiErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func apiError(status int, body []byte) error {
	var b apiErrorBody
	_ = json.Unmarshal(body, &b)
	e := &APIError{Status: status, Code: b.Error.Code, Message: b.Error.Message}
	switch {
	case status == http.StatusUnauthorized:
		e.kind = ErrUnauthorized
	case status == http.StatusForbidden:
		e.kind = ErrAccess
	case status == http.StatusNotFound && e.Code != "not_found":
		e.kind = ErrNotFound
	case status == http.StatusTooManyRequests && e.Code != "rate_limit_exceeded":
		e.kind = ErrQuota
	case status == http.StatusBadRequest && e.Code == "invalid_tracking_code",
		status == http.StatusUnprocessableEntity && (e.Code == "courier_not_detected" || e.Code == "document_required" || e.Code == "invalid_document"):
		e.kind = ErrInvalidCode
	default:
		e.kind = errors.New("falha na API de rastreio")
	}
	return e
}

// Event é uma movimentação.
type Event struct {
	Time        time.Time
	Status      string
	Description string
	Location    string
}

// Key identifica o evento para saber se ele já foi avisado.
func (e Event) Key() string {
	return e.Time.UTC().Format(time.RFC3339) + "|" + e.Description
}

// Shipment é o estado atual de uma encomenda.
type Shipment struct {
	Code      string
	Carrier   string
	Status    string
	Delivered bool
	// Events vem do mais antigo para o mais novo.
	Events []Event
}

// Latest devolve a movimentação mais recente.
func (s Shipment) Latest() (Event, bool) {
	if len(s.Events) == 0 {
		return Event{}, false
	}
	return s.Events[len(s.Events)-1], true
}

// Client fala com a API.
type Client struct {
	base   string
	key    string
	client *http.Client
}

// NewClient cria o cliente. base vazio usa DefaultBaseURL.
func NewClient(base, key string, timeout time.Duration) *Client {
	if base == "" {
		base = DefaultBaseURL
	}
	return &Client{base: strings.TrimRight(base, "/"), key: key, client: &http.Client{Timeout: timeout}}
}

var codeRe = regexp.MustCompile(`^[A-Z0-9-]{8,40}$`)

// NormalizeCode tira espaços e põe em maiúsculas; ok = false se não parece um código.
func NormalizeCode(s string) (string, bool) {
	c := strings.ToUpper(strings.Join(strings.Fields(s), ""))
	if !codeRe.MatchString(c) || !strings.ContainsAny(c, "0123456789") {
		return "", false
	}
	return c, true
}

type apiResponse struct {
	TrackingCode string `json:"tracking_code"`
	Courier      string `json:"courier"`
	Status       string `json:"status"`
	DeliveredAt  string `json:"delivered_at"`
	Events       []struct {
		Timestamp   string `json:"timestamp"`
		Status      string `json:"status"`
		Description string `json:"description"`
		Location    struct {
			Country  string `json:"country"`
			State    string `json:"state"`
			City     string `json:"city"`
			Facility string `json:"facility"`
		} `json:"location"`
	} `json:"events"`
}

// Track consulta um código.
func (c *Client) Track(ctx context.Context, code string) (Shipment, error) {
	if c.key == "" {
		return Shipment{}, ErrUnauthorized
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/track/"+url.PathEscape(code), nil)
	if err != nil {
		return Shipment{}, err
	}
	req.Header.Set("X-API-Key", c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "DuduBot/1.0")
	resp, err := c.client.Do(req)
	if err != nil {
		return Shipment{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return Shipment{}, apiError(resp.StatusCode, body)
	}
	var r apiResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return Shipment{}, fmt.Errorf("resposta inválida da API de rastreio: %w", err)
	}
	s := Shipment{
		Code:    code,
		Carrier: r.Courier,
		Status:  r.Status,
	}
	for _, e := range r.Events {
		t, _ := time.Parse(time.RFC3339, e.Timestamp)
		var loc []string
		if e.Location.Facility != "" {
			loc = append(loc, e.Location.Facility)
		}
		switch {
		case e.Location.City != "" && e.Location.State != "":
			loc = append(loc, e.Location.City+"/"+e.Location.State)
		case e.Location.City != "":
			loc = append(loc, e.Location.City)
		case e.Location.Country != "" && e.Location.Country != "BR":
			loc = append(loc, e.Location.Country)
		}
		s.Events = append(s.Events, Event{
			Time: t, Status: e.Status, Description: strings.TrimSpace(e.Description), Location: strings.Join(loc, ", "),
		})
	}
	// Garante a ordem do mais antigo para o mais novo, mesmo se a API inverter.
	if n := len(s.Events); n > 1 && s.Events[0].Time.After(s.Events[n-1].Time) {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			s.Events[i], s.Events[j] = s.Events[j], s.Events[i]
		}
	}
	s.Delivered = r.DeliveredAt != "" || strings.EqualFold(r.Status, "delivered")
	if len(s.Events) == 0 && !s.Delivered {
		return s, ErrNotFound
	}
	return s, nil
}

// CarrierName mostra o nome da transportadora.
func CarrierName(id string) string {
	names := map[string]string{
		"correios": "Correios", "aliexpress": "AliExpress", "cainiao": "Cainiao", "shopee": "Shopee",
		"jadlog": "Jadlog", "jt": "J&T Express", "jtexpress": "J&T Express", "j&t": "J&T Express",
		"total": "Total Express", "totalexpress": "Total Express", "anjun": "Anjun",
	}
	k := strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(id))
	if n, ok := names[k]; ok {
		return n
	}
	return id
}
