package assistant

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eduardoluiz7/dudu/internal/price"
	"github.com/eduardoluiz7/dudu/internal/tracking"
)

type fakePrices struct {
	cents map[string]int64
	err   map[string]error
	calls int
}

func (f *fakePrices) Fetch(_ context.Context, url string) (price.Product, error) {
	f.calls++
	if err := f.err[url]; err != nil {
		return price.Product{}, err
	}
	return price.Product{Title: "Fone X", Cents: f.cents[url], Currency: "BRL"}, nil
}

type fakeTracker struct {
	ships map[string]tracking.Shipment
	err   map[string]error
	calls int
}

func (f *fakeTracker) Track(_ context.Context, code string) (tracking.Shipment, error) {
	f.calls++
	if err := f.err[code]; err != nil {
		return tracking.Shipment{}, err
	}
	s, ok := f.ships[code]
	if !ok {
		return tracking.Shipment{}, tracking.ErrNotFound
	}
	return s, nil
}

func ev(day int, desc string) tracking.Event {
	return tracking.Event{Time: time.Date(2026, 12, day, 10, 0, 0, 0, time.UTC), Description: desc, Location: "Curitiba/PR"}
}

func TestPriceWatch(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	const link = "https://produto.mercadolivre.com.br/MLB-123-fone"
	fp := &fakePrices{cents: map[string]int64{link: 35000}, err: map[string]error{}}
	e.a.prices = fp

	if r := e.a.HandleCommand(ctx, "monitorar", ""); !strings.Contains(r.Text, "/monitorar https://") {
		t.Errorf("sem link = %q", r.Text)
	}
	if r := e.a.HandleCommand(ctx, "monitorar", link+" baratinho"); !strings.Contains(r.Text, "Não entendi o preço-alvo") {
		t.Errorf("alvo inválido = %q", r.Text)
	}
	r := e.a.HandleCommand(ctx, "monitorar", link+" R$ 300")
	if !strings.Contains(r.Text, "Monitorando #1") || !strings.Contains(r.Text, "R$ 350,00") || !strings.Contains(r.Text, "R$ 300,00 ou menos") {
		t.Fatalf("monitorar = %q", r.Text)
	}
	if len(r.Buttons) != 1 || r.Buttons[0][0].Data != "pw:stop:1" {
		t.Errorf("botões = %+v", r.Buttons)
	}

	// Antes do intervalo, nada é checado.
	calls := fp.calls
	if n := e.a.Tick(ctx); len(n) != 0 || fp.calls != calls {
		t.Errorf("tick cedo: %d notificações, %d chamadas", len(n), fp.calls-calls)
	}

	// 6 h depois, ainda acima do alvo: checa e não avisa.
	*e.now = e.now.Add(6 * time.Hour) // 02:00 UTC: madrugada, não checa
	if n := e.a.Tick(ctx); len(n) != 0 || fp.calls != calls {
		t.Errorf("madrugada: %d notificações, %d chamadas", len(n), fp.calls-calls)
	}
	*e.now = e.now.Add(6 * time.Hour) // 08:00
	fp.cents[link] = 31000
	if n := e.a.Tick(ctx); len(n) != 0 || fp.calls != calls+1 {
		t.Errorf("acima do alvo: %+v", n)
	}

	// Cai abaixo do alvo: avisa uma vez.
	*e.now = e.now.Add(6 * time.Hour)
	fp.cents[link] = 29990
	n := e.a.Tick(ctx)
	if len(n) != 1 || !strings.Contains(n[0].Text, "Baixou!") || !strings.Contains(n[0].Text, "R$ 299,90") || !strings.Contains(n[0].Text, "antes: R$ 310,00") {
		t.Fatalf("abaixo do alvo = %+v", n)
	}
	*e.now = e.now.Add(6 * time.Hour)
	if n := e.a.Tick(ctx); len(n) != 0 {
		t.Errorf("mesmo preço não deveria avisar de novo: %+v", n)
	}
	// Baixa mais: avisa de novo.
	*e.now = e.now.Add(24 * time.Hour)
	fp.cents[link] = 28000
	if n := e.a.Tick(ctx); len(n) != 1 {
		t.Errorf("baixou mais = %+v", n)
	}

	if r := e.a.HandleCommand(ctx, "precos", ""); !strings.Contains(r.Text, "#1 Fone X") || !strings.Contains(r.Text, "alvo R$ 300,00") {
		t.Errorf("precos = %q", r.Text)
	}

	// Falhas seguidas: avisa na 4ª.
	fp.err[link] = errors.New("timeout")
	var warns int
	for i := 0; i < 5; i++ {
		*e.now = e.now.Add(6 * time.Hour)
		if h := e.now.Hour(); h < 7 || h >= 23 {
			*e.now = e.now.Add(8 * time.Hour)
		}
		for _, n := range e.a.Tick(ctx) {
			if strings.Contains(n.Text, "Não consigo ler o preço") {
				warns++
			}
		}
	}
	if warns != 1 {
		t.Errorf("avisos de falha = %d", warns)
	}

	if r := e.a.HandleCallback(ctx, "pw:stop:1"); !strings.Contains(r.Text, "Parei de monitorar: Fone X") {
		t.Errorf("parar = %+v", r)
	}
	if r := e.a.HandleCommand(ctx, "precos", ""); !strings.Contains(r.Text, "Nenhum produto") {
		t.Errorf("precos vazio = %q", r.Text)
	}
	if r := e.a.HandleCommand(ctx, "desmonitorar", "1"); !strings.Contains(r.Text, "Não achei") {
		t.Errorf("parar de novo = %q", r.Text)
	}

	// Site bloqueado não salva.
	fp.err["https://www.amazon.com.br/dp/X"] = price.ErrBlocked
	if r := e.a.HandleCommand(ctx, "monitorar", "https://www.amazon.com.br/dp/X 100"); !strings.Contains(r.Text, "amazon.com.br bloqueou") {
		t.Errorf("bloqueado = %q", r.Text)
	}
}

func TestPriceWatchNoTarget(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	const link = "https://loja.example/p/1"
	fp := &fakePrices{cents: map[string]int64{link: 10000}}
	e.a.prices = fp
	if r := e.a.HandleCommand(ctx, "monitorar", link); !strings.Contains(r.Text, "Sem alvo") {
		t.Fatalf("sem alvo = %q", r.Text)
	}
	step := func(cents int64) []Notification {
		*e.now = e.now.Add(24 * time.Hour)
		fp.cents[link] = cents
		return e.a.Tick(ctx)
	}
	if n := step(10500); len(n) != 0 {
		t.Errorf("subiu = %+v", n)
	}
	if n := step(10200); len(n) != 0 {
		t.Errorf("caiu mas acima do menor = %+v", n)
	}
	if n := step(9900); len(n) != 1 || !strings.Contains(n[0].Text, "Menor preço") {
		t.Errorf("novo menor = %+v", n)
	}
}

func TestParcels(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()

	if r := e.a.HandleCommand(ctx, "rastrear", "QB123456789BR"); !strings.Contains(r.Text, "PACOTEVICIO_API_KEY") {
		t.Errorf("sem tracker = %q", r.Text)
	}
	ft := &fakeTracker{ships: map[string]tracking.Shipment{}, err: map[string]error{}}
	e.a.tracker = ft

	if r := e.a.HandleCommand(ctx, "rastrear", "oi"); !strings.Contains(r.Text, "não parece um código") {
		t.Errorf("código inválido = %q", r.Text)
	}

	ft.ships["QB123456789BR"] = tracking.Shipment{Carrier: "correios", Events: []tracking.Event{ev(10, "Objeto postado")}}
	r := e.a.HandleCommand(ctx, "rastrear", "qb123456789br fone novo")
	if !strings.Contains(r.Text, "Rastreando #1: fone novo (QB123456789BR) (Correios)") || !strings.Contains(r.Text, "Objeto postado") || !strings.Contains(r.Text, "via pacotevicio.dev") || !r.NoPreview {
		t.Fatalf("rastrear = %q", r.Text)
	}
	if r := e.a.HandleCommand(ctx, "rastrear", "QB123456789BR"); !strings.Contains(r.Text, "Já estou rastreando") {
		t.Errorf("repetido = %q", r.Text)
	}

	// Código ainda sem informação: salva e espera.
	r = e.a.HandleCommand(ctx, "rastrear", "LP00123456789012 shopee")
	if !strings.Contains(r.Text, "Rastreando #2") || !strings.Contains(r.Text, "Ainda não há informações") {
		t.Errorf("sem info = %q", r.Text)
	}

	// Sem novidade.
	*e.now = e.now.Add(4 * time.Hour) // 00:00 UTC: madrugada
	calls := ft.calls
	if n := e.a.Tick(ctx); len(n) != 0 || ft.calls != calls {
		t.Errorf("madrugada: %+v", n)
	}
	*e.now = e.now.Add(8 * time.Hour) // 08:00
	if n := e.a.Tick(ctx); len(n) != 0 || ft.calls != calls+2 {
		t.Errorf("sem novidade: %+v, %d chamadas", n, ft.calls-calls)
	}

	// Duas movimentações novas no Correios e a primeira na Shopee.
	ft.ships["QB123456789BR"] = tracking.Shipment{Carrier: "correios", Events: []tracking.Event{
		ev(10, "Objeto postado"), ev(11, "Objeto em transferência"), ev(12, "Saiu para entrega"),
	}}
	ft.ships["LP00123456789012"] = tracking.Shipment{Carrier: "shopee", Events: []tracking.Event{ev(11, "Pedido coletado")}}
	*e.now = e.now.Add(4 * time.Hour)
	n := e.a.Tick(ctx)
	if len(n) != 2 {
		t.Fatalf("novidades = %+v", n)
	}
	if !strings.Contains(n[0].Text, "Novidade em fone novo") || !strings.Contains(n[0].Text, "transferência") ||
		!strings.Contains(n[0].Text, "Saiu para entrega") || strings.Contains(n[0].Text, "postado") {
		t.Errorf("correios = %q", n[0].Text)
	}
	if !strings.Contains(n[1].Text, "Pedido coletado") {
		t.Errorf("shopee = %q", n[1].Text)
	}

	// Entregue: avisa e para de consultar.
	ft.ships["QB123456789BR"] = tracking.Shipment{Carrier: "correios", Delivered: true, Events: []tracking.Event{
		ev(10, "Objeto postado"), ev(11, "Objeto em transferência"), ev(12, "Saiu para entrega"), ev(13, "Objeto entregue"),
	}}
	*e.now = e.now.Add(4 * time.Hour)
	n = e.a.Tick(ctx)
	if len(n) != 1 || !strings.Contains(n[0].Text, "✅ Entregue: fone novo") || len(n[0].Buttons) != 0 {
		t.Fatalf("entregue = %+v", n)
	}
	r = e.a.HandleCommand(ctx, "encomendas", "")
	if !strings.Contains(r.Text, "✅ #1") || !strings.Contains(r.Text, "📦 #2 shopee") {
		t.Errorf("encomendas = %q", r.Text)
	}

	// Cota esgotada: um aviso por dia.
	ft.err["LP00123456789012"] = tracking.ErrQuota
	*e.now = e.now.Add(4 * time.Hour)
	if n := e.a.Tick(ctx); len(n) != 1 || !strings.Contains(n[0].Text, "cota") {
		t.Errorf("cota = %+v", n)
	}

	if r := e.a.HandleCallback(ctx, "pc:stop:2"); !strings.Contains(r.Text, "Parei de rastrear shopee") {
		t.Errorf("parar = %+v", r)
	}
	if r := e.a.HandleCommand(ctx, "desrastrear", "1"); !strings.Contains(r.Text, "Não achei") {
		t.Errorf("parar entregue = %q", r.Text)
	}
}

func TestNewEvents(t *testing.T) {
	evs := []tracking.Event{ev(1, "a"), ev(2, "b"), ev(3, "c")}
	if got := newEvents(evs, ""); len(got) != 3 {
		t.Errorf("sem chave = %d", len(got))
	}
	if got := newEvents(evs, evs[0].Key()); len(got) != 2 || got[0].Description != "b" {
		t.Errorf("depois de a = %+v", got)
	}
	if got := newEvents(evs, evs[2].Key()); len(got) != 0 {
		t.Errorf("nada novo = %+v", got)
	}
	if got := newEvents(evs, "sumiu"); len(got) != 1 || got[0].Description != "c" {
		t.Errorf("chave sumiu = %+v", got)
	}
}
