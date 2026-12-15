package assistant

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/eduardoluiz7/dudu/internal/price"
	"github.com/eduardoluiz7/dudu/internal/store"
)

// PriceFetcher lê o preço de uma página; *price.Fetcher implementa.
type PriceFetcher interface {
	Fetch(ctx context.Context, url string) (price.Product, error)
}

// priceFailWarn é após quantas falhas seguidas o Dudu avisa que não consegue ler o preço.
const priceFailWarn = 4

func (a *Assistant) addWatch(ctx context.Context, args string) Reply {
	if a.prices == nil {
		return Reply{Text: "O alerta de preço está desligado."}
	}
	urls := extractURLs(args, nil)
	if len(urls) == 0 {
		return Reply{Text: strings.Join([]string{
			"Mande o link do produto e, se quiser, o preço-alvo:",
			"/monitorar https://produto.mercadolivre.com.br/... 300",
			"Sem alvo, eu aviso sempre que o preço chegar no menor valor que já vi.",
		}, "\n")}
	}
	link := urls[0]
	rest := strings.TrimSpace(strings.Replace(args, link, " ", 1))
	var target int64
	if rest != "" {
		t, ok := price.ParseAmount(rest)
		if !ok {
			return Reply{Text: fmt.Sprintf("Não entendi o preço-alvo %q. Exemplos: 300, 299,90, R$ 1.299,90.", rest)}
		}
		target = t
	}

	p, err := a.prices.Fetch(ctx, link)
	if err != nil {
		a.log.Warn("lendo preço", "host", hostOf(link), "err", err)
		switch {
		case errors.Is(err, price.ErrBlocked):
			return Reply{Text: fmt.Sprintf("O site %s bloqueou minha leitura (pede captcha ou recusa robôs), então não consigo monitorar esse link. Mercado Livre, Magalu e a maioria das lojas costumam funcionar.", hostOf(link))}
		case errors.Is(err, price.ErrNoPrice):
			return Reply{Text: fmt.Sprintf("Abri a página, mas não achei o preço nela. Confira se o link é de um produto (e não de uma busca ou lista). Site: %s", hostOf(link))}
		default:
			return Reply{Text: "Não consegui abrir a página agora. Tente de novo em instantes."}
		}
	}

	now := a.now()
	w := store.PriceWatch{
		URL: link, Title: p.Title, TargetCents: target, LastCents: p.Cents,
		NextCheckAt: now.Add(a.priceEvery),
	}
	below := target > 0 && p.Cents <= target
	if below {
		w.AlertedCents = p.Cents
	}
	id, existed, err := a.store.AddWatch(ctx, w)
	if err != nil {
		a.log.Error("salvando alerta de preço", "err", err)
		return Reply{Text: "Não consegui salvar o alerta."}
	}
	w.ID = id

	var b strings.Builder
	if existed {
		fmt.Fprintf(&b, "🔔 Já estava monitorando (#%d), atualizei o alvo.\n", id)
	} else {
		fmt.Fprintf(&b, "🔔 Monitorando #%d\n", id)
	}
	fmt.Fprintf(&b, "%s\nPreço agora: %s\n\n", watchLabel(w), price.Format(p.Cents))
	switch {
	case below:
		fmt.Fprintf(&b, "Já está abaixo do seu alvo de %s! Sigo olhando e aviso se baixar mais.", price.Format(target))
	case target > 0:
		fmt.Fprintf(&b, "Aviso quando ficar em %s ou menos.", price.Format(target))
	default:
		b.WriteString("Sem alvo: aviso quando chegar no menor preço que eu já vi.")
	}
	fmt.Fprintf(&b, " Confiro a cada %s.", formatEvery(a.priceEvery))
	return Reply{Text: b.String(), Buttons: watchButtons(id)}
}

func watchButtons(id int64) [][]Button {
	return [][]Button{{{Text: "🛑 Parar de monitorar", Data: "pw:stop:" + strconv.FormatInt(id, 10)}}}
}

func (a *Assistant) listWatches(ctx context.Context) Reply {
	list, err := a.store.ActiveWatches(ctx)
	if err != nil {
		a.log.Error("listando alertas de preço", "err", err)
		return Reply{Text: "Não consegui ler os alertas de preço."}
	}
	if len(list) == 0 {
		return Reply{Text: "Nenhum produto monitorado. Use /monitorar LINK 300."}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Preços monitorados (%d):\n", len(list))
	for _, w := range list {
		fmt.Fprintf(&b, "\n#%d %s\n%s", w.ID, watchLabel(w), price.Format(w.LastCents))
		if w.TargetCents > 0 {
			fmt.Fprintf(&b, " · alvo %s", price.Format(w.TargetCents))
		}
		if w.LowestCents < w.LastCents {
			fmt.Fprintf(&b, " · menor %s", price.Format(w.LowestCents))
		}
		if w.FailCount >= priceFailWarn {
			b.WriteString(" · ⚠️ sem conseguir ler")
		}
		fmt.Fprintf(&b, "\n%s\n", w.URL)
	}
	b.WriteString("\n/desmonitorar N para parar")
	return Reply{Text: b.String()}
}

func (a *Assistant) stopWatch(ctx context.Context, args string) Reply {
	id, ok := parseID(args)
	if !ok {
		return Reply{Text: "Diga o número do produto, por exemplo: /desmonitorar 2. Veja em /precos."}
	}
	w, err := a.store.GetWatch(ctx, id)
	if err == nil {
		err = a.store.StopWatch(ctx, id)
	}
	if errors.Is(err, store.ErrNotFound) {
		return Reply{Text: fmt.Sprintf("Não achei um produto monitorado com o número %d.", id)}
	}
	if err != nil {
		a.log.Error("parando alerta de preço", "err", err)
		return Reply{Text: "Não consegui parar o alerta."}
	}
	return Reply{Text: "Parei de monitorar: " + watchLabel(w)}
}

func (a *Assistant) watchCallback(ctx context.Context, data string) Reply {
	if id, ok := strings.CutPrefix(data, "stop:"); ok {
		r := a.stopWatch(ctx, id)
		r.Toast = "Parado."
		return r
	}
	return Reply{Toast: "Botão desconhecido."}
}

// checkPrices confere os alertas vencidos. Cada chamada olha poucos, para não segurar o tick.
func (a *Assistant) checkPrices(ctx context.Context) []Notification {
	if a.prices == nil {
		return nil
	}
	now := a.now()
	due, err := a.store.DueWatches(ctx, now, 2)
	if err != nil {
		a.log.Error("lendo alertas de preço", "err", err)
		return nil
	}
	var out []Notification
	for _, w := range due {
		if n, ok := a.checkWatch(ctx, w, now); ok {
			out = append(out, n)
		}
	}
	return out
}

func (a *Assistant) checkWatch(ctx context.Context, w store.PriceWatch, now time.Time) (Notification, bool) {
	w.NextCheckAt = now.Add(a.priceEvery)
	w.LastCheckedAt = now
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	p, err := a.prices.Fetch(cctx, w.URL)
	cancel()
	if err != nil {
		w.FailCount++
		a.log.Warn("checando preço", "id", w.ID, "host", hostOf(w.URL), "falhas", w.FailCount, "err", err)
		if err := a.store.UpdateWatchCheck(ctx, w); err != nil {
			a.log.Error("gravando checagem de preço", "err", err)
		}
		if w.FailCount == priceFailWarn {
			return Notification{
				Text: fmt.Sprintf("⚠️ Não consigo ler o preço de %s há %d tentativas seguidas. Continuo tentando; se o anúncio acabou, é melhor parar.\n%s",
					watchLabel(w), w.FailCount, w.URL),
				Buttons: watchButtons(w.ID),
			}, true
		}
		return Notification{}, false
	}

	prevLast, prevLowest := w.LastCents, w.LowestCents
	w.FailCount = 0
	w.LastCents = p.Cents
	if p.Title != "" {
		w.Title = p.Title
	}
	w.LowestCents = min(w.LowestCents, p.Cents)

	var text string
	switch {
	case w.TargetCents > 0 && p.Cents <= w.TargetCents:
		if w.AlertedCents == 0 || p.Cents < w.AlertedCents {
			text = fmt.Sprintf("💰 Baixou! %s\nAgora: %s (seu alvo: %s; antes: %s)\n%s",
				watchLabel(w), price.Format(p.Cents), price.Format(w.TargetCents), price.Format(prevLast), w.URL)
			w.AlertedCents = p.Cents
		}
	case w.TargetCents > 0:
		// Subiu acima do alvo de novo: o próximo mergulho volta a avisar.
		w.AlertedCents = 0
	case p.Cents < prevLowest:
		text = fmt.Sprintf("📉 Menor preço que já vi: %s\nAgora: %s (antes: %s)\n%s",
			watchLabel(w), price.Format(p.Cents), price.Format(prevLast), w.URL)
	}
	if err := a.store.UpdateWatchCheck(ctx, w); err != nil {
		a.log.Error("gravando checagem de preço", "err", err)
	}
	if text == "" {
		return Notification{}, false
	}
	return Notification{Text: text, Buttons: watchButtons(w.ID)}, true
}

func watchLabel(w store.PriceWatch) string {
	if w.Title != "" {
		return w.Title
	}
	return hostOf(w.URL)
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return strings.TrimPrefix(u.Host, "www.")
	}
	return raw
}

// formatEvery mostra "6 h", "30 min" ou "1 dia".
func formatEvery(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		if d == 24*time.Hour {
			return "1 dia"
		}
		return fmt.Sprintf("%d dias", d/(24*time.Hour))
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%d h", d/time.Hour)
	default:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
}
