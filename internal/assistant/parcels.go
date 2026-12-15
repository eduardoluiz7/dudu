package assistant

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/eduardoluiz7/dudu/internal/store"
	"github.com/eduardoluiz7/dudu/internal/tracking"
)

// Tracker consulta o rastreio; *tracking.Client implementa.
type Tracker interface {
	Track(ctx context.Context, code string) (tracking.Shipment, error)
}

// parcelMaxAge é quando o Dudu desiste de uma encomenda que nunca é entregue.
const parcelMaxAge = 90 * 24 * time.Hour

// maxNewEvents limita quantas movimentações novas vão numa mensagem.
const maxNewEvents = 3

func (a *Assistant) addParcel(ctx context.Context, args string) Reply {
	if a.tracker == nil {
		return Reply{Text: "O rastreio está desligado: falta a PACOTEVICIO_API_KEY no .env do Dudu. Crie a chave grátis em https://pacotevicio.dev."}
	}
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return Reply{Text: "Mande o código e, se quiser, um apelido: /rastrear QB123456789BR fone novo"}
	}
	code, ok := tracking.NormalizeCode(fields[0])
	if !ok {
		return Reply{Text: fmt.Sprintf("%q não parece um código de rastreio. Exemplo: /rastrear QB123456789BR fone novo", fields[0])}
	}
	label := strings.Join(fields[1:], " ")
	if len([]rune(label)) > 60 {
		label = string([]rune(label)[:60])
	}

	if p, err := a.store.ActiveParcelByCode(ctx, code); err == nil {
		return Reply{Text: fmt.Sprintf("Já estou rastreando esse código (#%d).\n%s", p.ID, a.parcelStatusLine(p)), Buttons: parcelButtons(p.ID)}
	} else if !errors.Is(err, store.ErrNotFound) {
		a.log.Error("lendo encomenda", "err", err)
		return Reply{Text: "Não consegui ler as encomendas."}
	}

	now := a.now()
	p := store.Parcel{Code: code, Label: label, NextCheckAt: now.Add(a.trackEvery)}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	s, err := a.tracker.Track(cctx, code)
	cancel()
	var note string
	switch {
	case errors.Is(err, tracking.ErrUnauthorized), errors.Is(err, tracking.ErrAccess), errors.Is(err, tracking.ErrInvalidCode):
		a.log.Warn("rastreando", "err", err)
		return Reply{Text: trackingErrorText(err)}
	case errors.Is(err, tracking.ErrNotFound):
		note = "Ainda não há informações desse código (às vezes leva um ou dois dias depois da postagem). Aviso na primeira movimentação."
	case errors.Is(err, tracking.ErrQuota):
		note = "A cota grátis de consultas do mês acabou. Guardei o código e volto a olhar mais tarde."
	case err != nil:
		a.log.Warn("rastreando", "err", err)
		note = "Não consegui consultar agora. Guardei o código e tento de novo daqui a pouco."
	default:
		applyShipment(&p, s)
	}

	id, err := a.store.AddParcel(ctx, p)
	if err != nil {
		a.log.Error("salvando encomenda", "err", err)
		return Reply{Text: "Não consegui salvar a encomenda."}
	}
	p.ID = id

	var b strings.Builder
	if p.Status == "delivered" {
		fmt.Fprintf(&b, "✅ %s já foi entregue.\n%s", parcelLabel(p), a.parcelStatusLine(p))
		return Reply{Text: b.String() + "\n\n" + tracking.Attribution, NoPreview: true}
	}
	fmt.Fprintf(&b, "📦 Rastreando #%d: %s", id, parcelLabel(p))
	if p.Carrier != "" {
		fmt.Fprintf(&b, " (%s)", tracking.CarrierName(p.Carrier))
	}
	b.WriteString("\n")
	if note != "" {
		b.WriteString(note)
	} else {
		fmt.Fprintf(&b, "%s\n\nAviso a cada movimentação nova. Confiro a cada %s, menos de madrugada.", a.parcelStatusLine(p), formatEvery(a.trackEvery))
	}
	b.WriteString("\n\n" + tracking.Attribution)
	return Reply{Text: b.String(), Buttons: parcelButtons(id), NoPreview: true}
}

// applyShipment copia o estado da consulta para a encomenda.
func applyShipment(p *store.Parcel, s tracking.Shipment) {
	if s.Carrier != "" {
		p.Carrier = s.Carrier
	}
	if e, ok := s.Latest(); ok {
		p.LastEventKey = e.Key()
		p.LastEvent = eventText(e)
		p.LastEventAt = e.Time
	}
	if s.Delivered {
		p.Status = "delivered"
	}
}

func eventText(e tracking.Event) string {
	t := e.Description
	if t == "" {
		t = e.Status
	}
	if e.Location != "" {
		t += " (" + e.Location + ")"
	}
	return t
}

func (a *Assistant) parcelStatusLine(p store.Parcel) string {
	if p.LastEvent == "" {
		return "Sem movimentações ainda."
	}
	if p.LastEventAt.IsZero() {
		return "Última: " + p.LastEvent
	}
	return fmt.Sprintf("Última: %s, %s", a.formatTime(p.LastEventAt), p.LastEvent)
}

func parcelLabel(p store.Parcel) string {
	if p.Label != "" {
		return p.Label + " (" + p.Code + ")"
	}
	return p.Code
}

func parcelButtons(id int64) [][]Button {
	return [][]Button{{{Text: "🛑 Parar de rastrear", Data: "pc:stop:" + strconv.FormatInt(id, 10)}}}
}

func (a *Assistant) listParcels(ctx context.Context) Reply {
	list, err := a.store.RecentParcels(ctx, a.now().Add(-7*24*time.Hour))
	if err != nil {
		a.log.Error("listando encomendas", "err", err)
		return Reply{Text: "Não consegui ler as encomendas."}
	}
	if len(list) == 0 {
		return Reply{Text: "Nenhuma encomenda sendo rastreada. Use /rastrear CÓDIGO apelido."}
	}
	var b strings.Builder
	b.WriteString("Encomendas:\n")
	for _, p := range list {
		icon := "📦"
		if p.Status == "delivered" {
			icon = "✅"
		}
		fmt.Fprintf(&b, "\n%s #%d %s", icon, p.ID, parcelLabel(p))
		if p.Carrier != "" {
			fmt.Fprintf(&b, " · %s", tracking.CarrierName(p.Carrier))
		}
		fmt.Fprintf(&b, "\n%s\n", a.parcelStatusLine(p))
	}
	b.WriteString("\n/desrastrear N para parar\n\n" + tracking.Attribution)
	return Reply{Text: b.String(), NoPreview: true}
}

func (a *Assistant) stopParcel(ctx context.Context, args string) Reply {
	id, ok := parseID(args)
	if !ok {
		return Reply{Text: "Diga o número da encomenda, por exemplo: /desrastrear 2. Veja em /encomendas."}
	}
	p, err := a.store.GetParcel(ctx, id)
	if err == nil {
		err = a.store.StopParcel(ctx, id)
	}
	if errors.Is(err, store.ErrNotFound) {
		return Reply{Text: fmt.Sprintf("Não achei uma encomenda em rastreio com o número %d.", id)}
	}
	if err != nil {
		a.log.Error("parando rastreio", "err", err)
		return Reply{Text: "Não consegui parar o rastreio."}
	}
	return Reply{Text: "Parei de rastrear " + parcelLabel(p) + "."}
}

func (a *Assistant) parcelCallback(ctx context.Context, data string) Reply {
	if id, ok := strings.CutPrefix(data, "stop:"); ok {
		r := a.stopParcel(ctx, id)
		r.Toast = "Parado."
		return r
	}
	return Reply{Toast: "Botão desconhecido."}
}

// checkParcels confere as encomendas vencidas.
func (a *Assistant) checkParcels(ctx context.Context) []Notification {
	if a.tracker == nil {
		return nil
	}
	now := a.now()
	due, err := a.store.DueParcels(ctx, now, 2)
	if err != nil {
		a.log.Error("lendo encomendas", "err", err)
		return nil
	}
	var out []Notification
	for _, p := range due {
		if n, ok := a.checkParcel(ctx, p, now); ok {
			out = append(out, n)
		}
	}
	return out
}

func (a *Assistant) checkParcel(ctx context.Context, p store.Parcel, now time.Time) (Notification, bool) {
	p.NextCheckAt = now.Add(a.trackEvery)
	save := func() {
		if err := a.store.UpdateParcel(ctx, p); err != nil {
			a.log.Error("gravando encomenda", "err", err)
		}
	}

	if now.Sub(p.CreatedAt) > parcelMaxAge {
		p.Status = "stopped"
		save()
		return Notification{Text: fmt.Sprintf("Parei de rastrear %s: já são %d dias sem entrega.\n%s",
			parcelLabel(p), int(parcelMaxAge.Hours()/24), a.parcelStatusLine(p))}, true
	}

	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	s, err := a.tracker.Track(cctx, p.Code)
	cancel()
	switch {
	case errors.Is(err, tracking.ErrNotFound):
		save()
		return Notification{}, false
	case errors.Is(err, tracking.ErrQuota):
		p.NextCheckAt = now.Add(12 * time.Hour)
		save()
		return a.onceADay(ctx, "tracking_quota", "⚠️ A cota grátis da API de rastreio acabou. Vou tentando de 12 em 12 horas até ela renovar.")
	case errors.Is(err, tracking.ErrUnauthorized), errors.Is(err, tracking.ErrAccess):
		a.log.Warn("rastreando", "id", p.ID, "err", err)
		p.NextCheckAt = now.Add(12 * time.Hour)
		save()
		return a.onceADay(ctx, "tracking_auth", "⚠️ "+trackingErrorText(err))
	case errors.Is(err, tracking.ErrInvalidCode):
		p.Status = "stopped"
		save()
		return Notification{Text: "Parei de rastrear " + parcelLabel(p) + ". " + trackingErrorText(err)}, true
	case err != nil:
		p.FailCount++
		a.log.Warn("rastreando", "id", p.ID, "falhas", p.FailCount, "err", err)
		save()
		return Notification{}, false
	}

	p.FailCount = 0
	news := newEvents(s.Events, p.LastEventKey)
	applyShipment(&p, s)
	save()
	if len(news) == 0 && p.Status != "delivered" {
		return Notification{}, false
	}

	var b strings.Builder
	if p.Status == "delivered" {
		fmt.Fprintf(&b, "✅ Entregue: %s", parcelLabel(p))
	} else {
		fmt.Fprintf(&b, "📦 Novidade em %s", parcelLabel(p))
	}
	if len(news) > maxNewEvents {
		fmt.Fprintf(&b, "\n(+%d movimentações anteriores)", len(news)-maxNewEvents)
		news = news[len(news)-maxNewEvents:]
	}
	for _, e := range news {
		b.WriteString("\n• ")
		if !e.Time.IsZero() {
			b.WriteString(a.formatTime(e.Time) + " ")
		}
		b.WriteString(eventText(e))
	}
	b.WriteString("\n\n" + tracking.Attribution)
	n := Notification{Text: b.String(), NoPreview: true}
	if p.Status != "delivered" {
		n.Buttons = parcelButtons(p.ID)
	}
	return n, true
}

// newEvents devolve as movimentações depois da última avisada (lastKey). Sem lastKey, todas.
func newEvents(events []tracking.Event, lastKey string) []tracking.Event {
	if lastKey == "" {
		return events
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Key() == lastKey {
			return events[i+1:]
		}
	}
	// A última avisada sumiu da lista (a API reescreveu o histórico): avisa só a mais recente.
	if len(events) > 0 {
		return events[len(events)-1:]
	}
	return nil
}

// onceADay manda o aviso só uma vez por dia por chave.
func (a *Assistant) onceADay(ctx context.Context, key, text string) (Notification, bool) {
	today := a.now().In(a.loc).Format("2006-01-02")
	k := "warn_" + key
	if last, err := a.store.GetKV(ctx, k); err != nil || last == today {
		return Notification{}, false
	}
	if err := a.store.SetKV(ctx, k, today); err != nil {
		return Notification{}, false
	}
	return Notification{Text: text}, true
}

// trackingErrorText explica em português um erro da API de rastreio que depende de você.
func trackingErrorText(err error) string {
	code := tracking.ErrorCode(err)
	switch code {
	case "missing_api_key":
		return "A PACOTEVICIO_API_KEY não chegou à API. Confira o .env do Dudu e recrie o container."
	case "invalid_api_key":
		return "O PacoteVício diz que a chave é desconhecida ou foi revogada (invalid_api_key). Copie de novo a chave pv1_… em Chaves de API no painel; gerar uma nova revoga a anterior."
	case "phone_verification_required":
		return "O plano Básico do PacoteVício exige telefone verificado (phone_verification_required). Verifique o telefone no painel e tente de novo."
	case "subscription_inactive":
		return "A conta do PacoteVício está sem assinatura ativa (subscription_inactive). No painel, ative o plano Básico (grátis) e tente de novo."
	case "account_suspended":
		return "A conta do PacoteVício está suspensa (account_suspended). Só o suporte deles resolve."
	case "invalid_tracking_code":
		return "O PacoteVício não aceitou esse código (formato inválido)."
	case "courier_not_detected":
		return "O PacoteVício não reconheceu a transportadora desse código."
	case "document_required", "invalid_document":
		return "A J&T exige o CPF do destinatário para rastrear, e o Dudu ainda não manda esse dado."
	}
	if errors.Is(err, tracking.ErrUnauthorized) {
		return "A API de rastreio recusou a chave. Confira a PACOTEVICIO_API_KEY no .env do Dudu."
	}
	if code != "" {
		return "A API de rastreio respondeu " + code + "."
	}
	return "A API de rastreio recusou o pedido."
}
