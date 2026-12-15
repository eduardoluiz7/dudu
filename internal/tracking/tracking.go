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

// Attribution é a linha exigida pelo plano gratuito do PacoteVício.
const Attribution = "Rastreio via PacoteVício: https://pacotevicio.dev"

// DefaultBaseURL é a URL da API.
const DefaultBaseURL = "https://api.pacotevicio.dev"

var (
	// ErrNotFound: a transportadora ainda não tem informação desse código.
	ErrNotFound = errors.New("código sem informações ainda")
	// ErrUnauthorized: chave da API ausente ou inválida.
	ErrUnauthorized = errors.New("chave da API de rastreio recusada")
	// ErrQuota: acabou a cota do mês (ou o limite por minuto).
	ErrQuota = errors.New("cota da API de rastreio esgotada")
)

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
	resp, err := c.client.Do(req)
	if err != nil {
		return Shipment{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return Shipment{}, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return Shipment{}, ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusPaymentRequired:
		return Shipment{}, ErrQuota
	case resp.StatusCode >= 300:
		return Shipment{}, fmt.Errorf("API de rastreio respondeu %d", resp.StatusCode)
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
