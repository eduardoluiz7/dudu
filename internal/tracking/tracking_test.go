package tracking

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNormalizeCode(t *testing.T) {
	if c, ok := NormalizeCode(" qb 123456789 br "); !ok || c != "QB123456789BR" {
		t.Errorf("= %q %v", c, ok)
	}
	for _, bad := range []string{"", "abc", "ABCDEFGHIJ", "123", "LP00!23456"} {
		if _, ok := NormalizeCode(bad); ok {
			t.Errorf("%q deveria ser inválido", bad)
		}
	}
}

func TestTrack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("X-API-Key") {
		case "k":
		case "semtelefone":
			w.WriteHeader(403)
			w.Write([]byte(`{"error":{"code":"phone_verification_required","message":"Plano Básico sem telefone verificado"}}`))
			return
		default:
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"invalid_api_key","message":"A chave é desconhecida ou foi revogada"}}`))
			return
		}
		switch r.URL.Path {
		case "/v1/track/QB123456789BR":
			w.Write([]byte(`{"tracking_code":"QB123456789BR","courier":"correios","status":"delivered","delivered_at":"2026-01-14T15:30:00Z",
				"events":[{"timestamp":"2026-01-12T12:00:00Z","status":"collected","description":"Objeto postado","location":{"country":"BR","state":"SP","city":"São Paulo","facility":"Agência dos Correios"}},
				{"timestamp":"2026-01-14T15:30:00Z","status":"delivered","description":"Objeto entregue ao destinatário","location":{"country":"BR","state":"RJ","city":"Niterói"}}]}`))
		case "/v1/track/VAZIO1234":
			w.Write([]byte(`{"tracking_code":"VAZIO1234","status":"pending","events":[]}`))
		case "/v1/track/COTA12345":
			w.WriteHeader(429)
			w.Write([]byte(`{"error":{"code":"quota_exceeded"}}`))
		case "/v1/track/RAPIDO1234":
			w.WriteHeader(429)
			w.Write([]byte(`{"error":{"code":"rate_limit_exceeded"}}`))
		case "/v1/track/XX123456789":
			w.WriteHeader(422)
			w.Write([]byte(`{"error":{"code":"courier_not_detected"}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := NewClient(srv.URL, "k", time.Second)

	s, err := c.Track(ctx, "QB123456789BR")
	if err != nil || !s.Delivered || s.Carrier != "correios" || len(s.Events) != 2 {
		t.Fatalf("= %+v, %v", s, err)
	}
	if s.Events[0].Location != "Agência dos Correios, São Paulo/SP" {
		t.Errorf("local = %q", s.Events[0].Location)
	}
	if e, _ := s.Latest(); e.Description != "Objeto entregue ao destinatário" {
		t.Errorf("latest = %+v", e)
	}
	if _, err := c.Track(ctx, "VAZIO1234"); !errors.Is(err, ErrNotFound) {
		t.Errorf("vazio: %v", err)
	}
	if _, err := c.Track(ctx, "NAOEXISTE1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("404: %v", err)
	}
	if _, err := c.Track(ctx, "COTA12345"); !errors.Is(err, ErrQuota) {
		t.Errorf("429: %v", err)
	}
	if _, err := c.Track(ctx, "RAPIDO1234"); err == nil || errors.Is(err, ErrQuota) || ErrorCode(err) != "rate_limit_exceeded" {
		t.Errorf("rate limit: %v", err)
	}
	if _, err := c.Track(ctx, "XX123456789"); !errors.Is(err, ErrInvalidCode) || ErrorCode(err) != "courier_not_detected" {
		t.Errorf("422: %v", err)
	}
	if _, err := NewClient(srv.URL, "errada", time.Second).Track(ctx, "QB123456789BR"); !errors.Is(err, ErrUnauthorized) || ErrorCode(err) != "invalid_api_key" {
		t.Errorf("401: %v", err)
	}
	if _, err := NewClient(srv.URL, "semtelefone", time.Second).Track(ctx, "QB123456789BR"); !errors.Is(err, ErrAccess) || ErrorCode(err) != "phone_verification_required" {
		t.Errorf("403: %v", err)
	}
	if _, err := NewClient(srv.URL, "", time.Second).Track(ctx, "QB123456789BR"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("sem chave: %v", err)
	}
	if CarrierName("correios") != "Correios" || CarrierName("j&t") != "J&T Express" || CarrierName("nova") != "nova" {
		t.Error("CarrierName")
	}
}
