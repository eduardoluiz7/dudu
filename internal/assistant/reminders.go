package assistant

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/eduardoluiz7/dudu/internal/store"
)

func (a *Assistant) addReminder(ctx context.Context, args string) Reply {
	when, text, ok := parseWhen(args, a.now(), a.loc)
	if !ok {
		return Reply{Text: strings.Join([]string{
			"Não entendi quando. Exemplos:",
			"/lembrar amanhã 9h pagar o buffet",
			"/lembrar em 30min tirar o bolo",
			"/lembrar sexta 18h buscar o terno",
			"/lembrar 20/12 14:30 cartório",
		}, "\n")}
	}
	if text == "" {
		return Reply{Text: "Do que eu devo lembrar? Ex.: /lembrar amanhã 9h pagar o buffet"}
	}
	id, err := a.store.AddReminder(ctx, text, when)
	if err != nil {
		a.log.Error("salvando lembrete", "err", err)
		return Reply{Text: "Não consegui salvar o lembrete."}
	}
	return Reply{
		Text:    fmt.Sprintf("⏰ Combinado: %s, vou lembrar de \"%s\".", a.formatWhen(when), text),
		Buttons: [][]Button{{{Text: "❌ Cancelar", Data: "rem:cancel:" + strconv.FormatInt(id, 10)}}},
	}
}

func (a *Assistant) listReminders(ctx context.Context) Reply {
	list, err := a.store.PendingReminders(ctx, time.Time{}, 20)
	if err != nil {
		a.log.Error("listando lembretes", "err", err)
		return Reply{Text: "Não consegui ler os lembretes."}
	}
	if len(list) == 0 {
		return Reply{Text: "Nenhum lembrete pendente. Crie um com /lembrar amanhã 9h ..."}
	}
	var b strings.Builder
	b.WriteString("Próximos lembretes:\n")
	for _, r := range list {
		fmt.Fprintf(&b, "\n#%d · %s\n%s\n", r.ID, a.formatWhen(r.DueAt), r.Text)
	}
	b.WriteString("\n/cancelar N para cancelar")
	return Reply{Text: b.String()}
}

func (a *Assistant) cancelReminder(ctx context.Context, args string) Reply {
	id, ok := parseID(args)
	if !ok {
		return Reply{Text: "Diga o número do lembrete, por exemplo: /cancelar 3. Veja em /lembretes."}
	}
	r, err := a.store.GetReminder(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Reply{Text: fmt.Sprintf("Não achei o lembrete #%d.", id)}
	}
	if err == nil && r.Status != "pending" {
		return Reply{Text: fmt.Sprintf("O lembrete #%d não está mais pendente.", id)}
	}
	if err == nil {
		err = a.store.SetReminderStatus(ctx, id, "cancelled")
	}
	if err != nil {
		a.log.Error("cancelando lembrete", "err", err)
		return Reply{Text: "Não consegui cancelar o lembrete."}
	}
	return Reply{Text: fmt.Sprintf("Lembrete cancelado: %s", r.Text)}
}

// reminderCallback trata "cancel:N", "snooze:N:minutos" e "tomorrow:N".
func (a *Assistant) reminderCallback(ctx context.Context, data string) Reply {
	parts := strings.Split(data, ":")
	if len(parts) < 2 {
		return Reply{Toast: "Botão inválido."}
	}
	id, ok := parseID(parts[1])
	if !ok {
		return Reply{Toast: "Botão inválido."}
	}
	switch parts[0] {
	case "cancel":
		r := a.cancelReminder(ctx, parts[1])
		r.Toast = "Cancelado."
		return r
	case "snooze", "tomorrow":
		rem, err := a.store.GetReminder(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return Reply{Toast: "Lembrete não existe mais."}
		}
		if err != nil {
			a.log.Error("lendo lembrete", "err", err)
			return Reply{Toast: "Erro. Tente de novo."}
		}
		var when time.Time
		if parts[0] == "tomorrow" {
			y, m, d := a.now().In(a.loc).AddDate(0, 0, 1).Date()
			when = time.Date(y, m, d, defaultHour, 0, 0, 0, a.loc)
		} else {
			mins := 60
			if len(parts) > 2 {
				if v, err := strconv.Atoi(parts[2]); err == nil && v > 0 && v <= 7*24*60 {
					mins = v
				}
			}
			when = a.now().Add(time.Duration(mins) * time.Minute).Truncate(time.Minute)
		}
		if err := a.store.Reschedule(ctx, id, when); err != nil {
			a.log.Error("adiando lembrete", "err", err)
			return Reply{Toast: "Erro. Tente de novo."}
		}
		return Reply{Toast: "Adiado.", Text: fmt.Sprintf("⏰ %s\n\nAdiado para %s.", rem.Text, a.formatWhen(when))}
	}
	return Reply{Toast: "Botão desconhecido."}
}

// formatWhen mostra "hoje 18:00", "amanhã 09:00", "sex 18/12 10:00" ou "20/12/2027 14:00".
func (a *Assistant) formatWhen(t time.Time) string {
	t = t.In(a.loc)
	now := a.now().In(a.loc)
	ny, nm, nd := now.Date()
	today := time.Date(ny, nm, nd, 0, 0, 0, 0, a.loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, a.loc)
	clock := t.Format("15:04")
	switch days := int(day.Sub(today).Hours() / 24); {
	case days == 0:
		return "hoje " + clock
	case days == 1:
		return "amanhã " + clock
	case days > 1 && days < 7:
		return weekdayShort[t.Weekday()] + " " + t.Format("02/01") + " " + clock
	case t.Year() == now.Year():
		return t.Format("02/01") + " " + clock
	default:
		return t.Format("02/01/2006") + " " + clock
	}
}

var weekdayShort = [...]string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}

// Janela local em que o Dudu confere preços e rastreios.
const (
	checkFromHour  = 7
	checkUntilHour = 23
)

// Notification é uma mensagem que o Dudu manda por conta própria.
type Notification = Reply

// Tick devolve os lembretes vencidos (marcando-os como enviados) e, uma vez por dia, o resumo diário.
// O adaptador chama isso periodicamente.
func (a *Assistant) Tick(ctx context.Context) []Notification {
	var out []Notification
	due, err := a.store.PendingReminders(ctx, a.now(), 20)
	if err != nil {
		a.log.Error("lendo lembretes vencidos", "err", err)
	}
	for _, r := range due {
		if err := a.store.SetReminderStatus(ctx, r.ID, "sent"); err != nil {
			a.log.Error("marcando lembrete", "err", err)
			continue
		}
		sid := strconv.FormatInt(r.ID, 10)
		out = append(out, Notification{
			Text: "⏰ " + r.Text,
			Buttons: [][]Button{{
				{Text: "+15 min", Data: "rem:snooze:" + sid + ":15"},
				{Text: "+1 h", Data: "rem:snooze:" + sid + ":60"},
				{Text: "Amanhã 9h", Data: "rem:tomorrow:" + sid},
			}},
		})
	}
	if n, ok := a.dailySummary(ctx); ok {
		out = append(out, n)
	}
	// Preços e rastreios só fora da madrugada: ninguém quer "baixou!" às 3h, e economiza consultas.
	if h := a.now().In(a.loc).Hour(); h >= checkFromHour && h < checkUntilHour {
		out = append(out, a.checkPrices(ctx)...)
		out = append(out, a.checkParcels(ctx)...)
	}
	return out
}
