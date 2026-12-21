// Package assistant tem a lógica dos comandos do Dudu, sem depender do Telegram.
// O adaptador em internal/telegram traduz updates em chamadas daqui e Replies em mensagens.
package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eduardoluiz7/dudu/internal/invites"
	"github.com/eduardoluiz7/dudu/internal/store"
)

// PendingTTL é por quanto tempo o botão de confirmação de um convite vale.
const PendingTTL = 15 * time.Minute

// maxNoteLen limita o nome do convidado.
const maxNoteLen = 100

// Prefixos dos callbacks dos botões inline.
const (
	cbInviteConfirm = "inv:ok:"
	cbInviteCancel  = "inv:no:"
)

// Button é um botão inline.
type Button struct {
	Text string
	Data string
}

// Reply é o que o bot deve mostrar.
type Reply struct {
	Text    string
	Buttons [][]Button
	// Toast é o aviso curto mostrado ao tocar num botão (só em callbacks).
	Toast string
	// NoPreview desliga a prévia dos links da mensagem.
	NoPreview bool
}

// InviteCreator cria convites; *invites.Client implementa.
type InviteCreator interface {
	Create(ctx context.Context, note string, hours int) (invites.Invite, error)
}

// TitleFetcher descobre o título de uma página; *linkmeta.Fetcher implementa.
type TitleFetcher interface {
	Title(ctx context.Context, url string) string
}

// Options configura o Assistant.
type Options struct {
	Store   *store.Store
	Invites InviteCreator
	// Titles busca o título dos links salvos. nil = não busca.
	Titles TitleFetcher
	Log    *slog.Logger
	// Location é o fuso para ler e mostrar horários. nil = America/Sao_Paulo.
	Location *time.Location
	// DailyHour é a hora local do resumo diário; negativo desliga.
	DailyHour int
	// Prices lê preços de produtos. nil desliga o alerta de preço.
	Prices PriceFetcher
	// Tracker consulta rastreios. nil desliga o rastreio.
	Tracker Tracker
	// PriceEvery é o intervalo entre checagens de preço. Zero = 6 h.
	PriceEvery time.Duration
	// TrackEvery é o intervalo entre consultas de rastreio. Zero = 4 h.
	TrackEvery time.Duration
	// Brain é a IA que entende mensagens em linguagem natural. nil = texto sem link vira nota.
	Brain Brain
}

// Assistant processa comandos e callbacks.
type Assistant struct {
	store     *store.Store
	invites   InviteCreator
	titles    TitleFetcher
	log       *slog.Logger
	now       func() time.Time
	loc       *time.Location
	dailyHour int

	prices     PriceFetcher
	tracker    Tracker
	priceEvery time.Duration
	trackEvery time.Duration
	brain      Brain
}

// New cria o Assistant.
func New(o Options) *Assistant {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Location == nil {
		if l, err := time.LoadLocation("America/Sao_Paulo"); err == nil {
			o.Location = l
		} else {
			o.Location = time.UTC
		}
	}
	if o.PriceEvery <= 0 {
		o.PriceEvery = 6 * time.Hour
	}
	if o.TrackEvery <= 0 {
		o.TrackEvery = 4 * time.Hour
	}
	return &Assistant{
		store: o.Store, invites: o.Invites, titles: o.Titles, log: o.Log,
		now: time.Now, loc: o.Location, dailyHour: o.DailyHour,
		prices: o.Prices, tracker: o.Tracker, priceEvery: o.PriceEvery, trackEvery: o.TrackEvery,
		brain: o.Brain,
	}
}

// SetClock troca o relógio (usado em testes).
func (a *Assistant) SetClock(now func() time.Time) { a.now = now }

// Commands lista os comandos para o menu do Telegram.
func Commands() [][2]string {
	return [][2]string{
		{"lista", "Fila de ver/ler depois: /lista [video|leitura|assistir|podcast|#tag]"},
		{"sorteia", "Sorteia algo da fila"},
		{"feito", "Marca item como visto: /feito 12"},
		{"lembrar", "Lembrete: /lembrar amanhã 9h pagar o buffet"},
		{"lembretes", "Próximos lembretes"},
		{"nota", "Nota rápida: /nota texto"},
		{"notas", "Últimas notas ou busca: /notas termo"},
		{"monitorar", "Alerta de preço: /monitorar LINK 300"},
		{"precos", "Produtos com alerta de preço"},
		{"rastrear", "Rastrear encomenda: /rastrear CÓDIGO apelido"},
		{"encomendas", "Encomendas em rastreio"},
		{"convite", "Convite do Amavio: /convite Nome [72h|3d]"},
		{"convites", "Últimos convites do Amavio"},
		{"esquecer", "Apaga o histórico da conversa com a IA"},
		{"ajuda", "O que o Dudu sabe fazer"},
	}
}

// HandleCommand trata um comando de texto. cmd vem sem a barra e sem @bot; args é o resto da mensagem.
func (a *Assistant) HandleCommand(ctx context.Context, cmd, args string) Reply {
	switch strings.ToLower(cmd) {
	case "start", "ajuda", "help":
		return a.help()
	case "convite":
		return a.requestInvite(ctx, args)
	case "convites":
		return a.listInvites(ctx)
	case "lista":
		return a.listItems(ctx, args)
	case "sorteia":
		return a.randomItem(ctx, args, 0)
	case "feito":
		return a.itemDone(ctx, args)
	case "apagar":
		return a.deleteItem(ctx, args)
	case "salvar":
		return a.HandleText(ctx, args, nil)
	case "nota":
		return a.addNote(ctx, args)
	case "notas":
		return a.listNotes(ctx, args)
	case "apagarnota":
		return a.deleteNote(ctx, args)
	case "lembrar":
		return a.addReminder(ctx, args)
	case "lembretes":
		return a.listReminders(ctx)
	case "cancelar":
		return a.cancelReminder(ctx, args)
	case "monitorar":
		return a.addWatch(ctx, args)
	case "precos", "preços":
		return a.listWatches(ctx)
	case "desmonitorar":
		return a.stopWatch(ctx, args)
	case "rastrear", "rastreio":
		return a.addParcel(ctx, args)
	case "encomendas":
		return a.listParcels(ctx)
	case "desrastrear":
		return a.stopParcel(ctx, args)
	case "esquecer":
		return a.forget(ctx)
	default:
		return Reply{Text: "Não conheço esse comando. Mande /ajuda para ver o que eu sei fazer."}
	}
}

// HandleText trata uma mensagem que não é comando: com link, salva na fila; sem link, vai para
// a IA (ou vira nota, se não houver IA).
// links são URLs que o Telegram marcou na mensagem (inclusive links escondidos em texto).
func (a *Assistant) HandleText(ctx context.Context, text string, links []string) Reply {
	urls := extractURLs(text, links)
	if len(urls) > 0 {
		return a.saveLinks(ctx, text, urls)
	}
	if a.brain != nil {
		return a.converse(ctx, text)
	}
	return a.addNote(ctx, text)
}

// HandleCallback trata o toque num botão inline.
func (a *Assistant) HandleCallback(ctx context.Context, data string) Reply {
	switch {
	case strings.HasPrefix(data, cbInviteConfirm):
		return a.confirmInvite(ctx, strings.TrimPrefix(data, cbInviteConfirm))
	case strings.HasPrefix(data, cbInviteCancel):
		return a.cancelInvite(ctx, strings.TrimPrefix(data, cbInviteCancel))
	case strings.HasPrefix(data, "item:"):
		return a.itemCallback(ctx, strings.TrimPrefix(data, "item:"))
	case strings.HasPrefix(data, "note:"):
		return a.noteCallback(ctx, strings.TrimPrefix(data, "note:"))
	case strings.HasPrefix(data, "rem:"):
		return a.reminderCallback(ctx, strings.TrimPrefix(data, "rem:"))
	case strings.HasPrefix(data, "pw:"):
		return a.watchCallback(ctx, strings.TrimPrefix(data, "pw:"))
	case strings.HasPrefix(data, "pc:"):
		return a.parcelCallback(ctx, strings.TrimPrefix(data, "pc:"))
	default:
		return Reply{Toast: "Botão desconhecido."}
	}
}

func (a *Assistant) help() Reply {
	lines := []string{
		"Oi, eu sou o Dudu! Sei fazer isto:",
		"",
		"💬 " + a.chatHelp(),
		"",
		"📌 Ver/ler depois",
		"Mande ou encaminhe um link e eu guardo, com título e tipo (vídeo, leitura, assistir, podcast). Use #tags na mensagem para organizar.",
		"/lista: o que falta ver. Filtre com /lista video ou /lista #viagem",
		"/sorteia: escolho algo da fila para você",
		"/feito 12 e /apagar 12: tiram o item 12 da fila",
		"",
		"⏰ Lembretes",
		"/lembrar amanhã 9h pagar o buffet",
		"/lembrar em 30min tirar o bolo · /lembrar sexta 18h ... · /lembrar 20/12 14h ...",
		"/lembretes: próximos lembretes · /cancelar 3: cancela o lembrete 3",
		"",
		"📝 Notas",
		"/nota texto: guarda uma nota",
		"/notas: últimas notas · /notas termo: busca · /apagarnota 5",
		"",
		"💰 Alerta de preço",
		"/monitorar LINK 300: aviso quando o produto ficar em R$ 300 ou menos (sem valor, aviso no menor preço já visto)",
		"/precos: produtos monitorados · /desmonitorar 2: para",
		"",
		"📦 Rastreio",
		"/rastrear QB123456789BR fone novo: aviso a cada movimentação (Correios, AliExpress, Shopee, Jadlog, J&T, Total Express)",
		"/encomendas: o que está a caminho · /desrastrear 2: para",
		"",
		"💌 Amavio",
		"/convite Nome: link de cadastro válido por 7 dias (ou /convite Nome 72h, /convite Nome 3d)",
		"/convites: últimos convites gerados",
	}
	if a.dailyHour >= 0 {
		lines = append(lines, "", fmt.Sprintf("☀️ Todo dia às %dh eu mando um resumo com os lembretes do dia e uma sugestão da fila.", a.dailyHour))
	}
	return Reply{Text: strings.Join(lines, "\n")}
}

var validityRe = regexp.MustCompile(`^(\d{1,4})\s*([hd])$`)

// parseInviteArgs separa o nome e a validade opcional no fim ("Maria Souza 3d").
func parseInviteArgs(args string) (note string, hours int, err error) {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return "", 0, errors.New("Diga para quem é o convite, por exemplo: /convite Maria Souza")
	}
	if m := validityRe.FindStringSubmatch(strings.ToLower(fields[len(fields)-1])); m != nil && len(fields) > 1 {
		n, _ := strconv.Atoi(m[1])
		if m[2] == "d" {
			n *= 24
		}
		if n < invites.MinHours || n > invites.MaxHours {
			return "", 0, fmt.Errorf("A validade precisa ficar entre %d h e %d h (30 dias).", invites.MinHours, invites.MaxHours)
		}
		hours = n
		fields = fields[:len(fields)-1]
	}
	note = strings.Join(fields, " ")
	if utf8.RuneCountInString(note) > maxNoteLen {
		return "", 0, fmt.Errorf("O nome está grande demais (máximo de %d caracteres).", maxNoteLen)
	}
	return note, hours, nil
}

func formatHours(h int) string {
	if h == 0 {
		h = invites.DefaultHours
	}
	if h%24 == 0 {
		d := h / 24
		if d == 1 {
			return "1 dia"
		}
		return fmt.Sprintf("%d dias", d)
	}
	if h == 1 {
		return "1 hora"
	}
	return fmt.Sprintf("%d horas", h)
}

func (a *Assistant) requestInvite(ctx context.Context, args string) Reply {
	note, hours, err := parseInviteArgs(args)
	if err != nil {
		return Reply{Text: err.Error()}
	}
	id, err := a.store.CreatePending(ctx, note, hours)
	if err != nil {
		a.log.Error("salvando pedido de convite", "err", err)
		return Reply{Text: "Não consegui registrar o pedido. Tente de novo em instantes."}
	}
	sid := strconv.FormatInt(id, 10)
	return Reply{
		Text: fmt.Sprintf("Gerar convite para %s, válido por %s?", note, formatHours(hours)),
		Buttons: [][]Button{{
			{Text: "✅ Gerar", Data: cbInviteConfirm + sid},
			{Text: "❌ Cancelar", Data: cbInviteCancel + sid},
		}},
	}
}

func (a *Assistant) confirmInvite(ctx context.Context, rawID string) Reply {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		return Reply{Toast: "Pedido inválido."}
	}

	p, claimed, err := a.store.ClaimPending(ctx, id, "confirmed")
	switch {
	case errors.Is(err, store.ErrNotFound):
		return Reply{Toast: "Não achei esse pedido.", Text: "Esse pedido de convite não existe mais."}
	case err != nil:
		a.log.Error("confirmando pedido de convite", "id", id, "err", err)
		return Reply{Toast: "Erro ao ler o pedido. Tente de novo."}
	case !claimed:
		return Reply{Toast: "Esse pedido já foi usado."}
	}

	if a.now().Sub(p.CreatedAt) > PendingTTL {
		a.setStatus(ctx, id, "expired")
		return Reply{
			Toast: "Pedido expirado.",
			Text:  fmt.Sprintf("O pedido de convite para %s expirou. Mande /convite de novo.", p.Note),
		}
	}

	inv, err := a.invites.Create(ctx, p.Note, p.Hours)
	if err != nil {
		a.log.Error("criando convite", "pending_id", id, "err", err)
		return a.inviteFailure(ctx, id, p, err)
	}

	if err := a.store.SaveInvite(ctx, store.Invite{
		ID: inv.ID, Note: p.Note, URL: inv.URL, ExpiresAt: inv.ExpiresAt,
	}); err != nil {
		// O convite existe; só o histórico local falhou. Mostra o link mesmo assim.
		a.log.Error("salvando convite no histórico", "invite_id", inv.ID, "err", err)
	}
	a.log.Info("convite gerado", "invite_id", inv.ID, "expires_at", inv.ExpiresAt)

	return Reply{
		Toast: "Convite gerado!",
		Text: fmt.Sprintf("Convite para %s, válido até %s:\n\n%s\n\nÉ só encaminhar o link.",
			p.Note, a.formatTime(inv.ExpiresAt), inv.URL),
	}
}

func (a *Assistant) inviteFailure(ctx context.Context, id int64, p store.PendingInvite, err error) Reply {
	retry := []Button{
		{Text: "🔁 Tentar de novo", Data: cbInviteConfirm + strconv.FormatInt(id, 10)},
		{Text: "❌ Cancelar", Data: cbInviteCancel + strconv.FormatInt(id, 10)},
	}
	switch {
	case errors.Is(err, invites.ErrUnauthorized):
		a.setStatus(ctx, id, "failed")
		return Reply{Toast: "Falhou.", Text: "O Amavio recusou o token do Dudu (401). Confira se INVITE_API_TOKEN é igual nos dois serviços."}
	case errors.Is(err, invites.ErrBadRequest):
		a.setStatus(ctx, id, "failed")
		msg := "O Amavio recusou o pedido (400)."
		var apiErr *invites.APIError
		if errors.As(err, &apiErr) && apiErr.Message != "" {
			msg += " Motivo: " + apiErr.Message
		}
		return Reply{Toast: "Falhou.", Text: msg}
	default:
		// Erro de rede ou 5xx: devolve o pedido para 'pending' e oferece tentar de novo.
		a.setStatus(ctx, id, "pending")
		return Reply{
			Toast:   "Falhou.",
			Text:    fmt.Sprintf("Não consegui gerar o convite para %s agora: o Amavio não respondeu direito. Pode tentar de novo.", p.Note),
			Buttons: [][]Button{retry},
		}
	}
}

func (a *Assistant) setStatus(ctx context.Context, id int64, status string) {
	if err := a.store.SetPendingStatus(ctx, id, status); err != nil {
		a.log.Error("atualizando pedido de convite", "id", id, "status", status, "err", err)
	}
}

func (a *Assistant) cancelInvite(ctx context.Context, rawID string) Reply {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		return Reply{Toast: "Pedido inválido."}
	}
	p, claimed, err := a.store.ClaimPending(ctx, id, "cancelled")
	switch {
	case errors.Is(err, store.ErrNotFound):
		return Reply{Toast: "Não achei esse pedido."}
	case err != nil:
		a.log.Error("cancelando pedido de convite", "id", id, "err", err)
		return Reply{Toast: "Erro ao cancelar. Tente de novo."}
	case !claimed:
		return Reply{Toast: "Esse pedido já foi usado."}
	}
	return Reply{Toast: "Cancelado.", Text: fmt.Sprintf("Convite para %s cancelado.", p.Note)}
}

func (a *Assistant) listInvites(ctx context.Context) Reply {
	list, err := a.store.RecentInvites(ctx, 10)
	if err != nil {
		a.log.Error("listando convites", "err", err)
		return Reply{Text: "Não consegui ler o histórico de convites."}
	}
	if len(list) == 0 {
		return Reply{Text: "Nenhum convite gerado ainda. Use /convite Nome."}
	}
	var b strings.Builder
	b.WriteString("Últimos convites:\n")
	now := a.now()
	for _, inv := range list {
		status := "vale até " + a.formatTime(inv.ExpiresAt)
		if now.After(inv.ExpiresAt) {
			status = "expirado"
		}
		fmt.Fprintf(&b, "\n• %s (%s), %s", inv.Note, a.formatTime(inv.CreatedAt), status)
	}
	return Reply{Text: b.String()}
}

func (a *Assistant) formatTime(t time.Time) string {
	return t.In(a.loc).Format("02/01 15:04")
}

func (a *Assistant) chatHelp() string {
	if a.brain != nil {
		return "Pode falar comigo normalmente, sem comando: \"me lembra amanhã às 9 de pagar o buffet\", \"o que tem na minha fila de vídeos?\". /esquecer apaga o histórico da conversa."
	}
	return "Qualquer texto sem link que você me mandar vira nota."
}
