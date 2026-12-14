package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eduardoluiz7/dudu/internal/store"
)

const dailyKey = "daily_summary_last"

// dailySummary monta o resumo da manhã, uma vez por dia, depois de dailyHour.
func (a *Assistant) dailySummary(ctx context.Context) (Notification, bool) {
	if a.dailyHour < 0 {
		return Notification{}, false
	}
	now := a.now().In(a.loc)
	if now.Hour() < a.dailyHour {
		return Notification{}, false
	}
	today := now.Format("2006-01-02")
	last, err := a.store.GetKV(ctx, dailyKey)
	if err != nil {
		a.log.Error("lendo resumo diário", "err", err)
		return Notification{}, false
	}
	if last == today {
		return Notification{}, false
	}
	// Marca antes de montar: se algo falhar, não manda o resumo várias vezes no mesmo dia.
	if err := a.store.SetKV(ctx, dailyKey, today); err != nil {
		a.log.Error("gravando resumo diário", "err", err)
		return Notification{}, false
	}

	y, m, d := now.Date()
	endOfDay := time.Date(y, m, d, 23, 59, 59, 0, a.loc)
	rems, err := a.store.PendingReminders(ctx, endOfDay, 20)
	if err != nil {
		a.log.Error("resumo: lembretes", "err", err)
	}
	_, total, err := a.store.PendingItems(ctx, store.ItemFilter{}, 1)
	if err != nil {
		a.log.Error("resumo: fila", "err", err)
	}

	if len(rems) == 0 && total == 0 {
		return Notification{}, false
	}

	var b strings.Builder
	fmt.Fprintf(&b, "☀️ Bom dia! Hoje é %s, %s.\n", weekdayLong[now.Weekday()], now.Format("02/01"))
	if len(rems) > 0 {
		b.WriteString("\nLembretes de hoje:")
		for _, r := range rems {
			fmt.Fprintf(&b, "\n• %s %s", r.DueAt.In(a.loc).Format("15:04"), r.Text)
		}
		b.WriteString("\n")
	}
	if total > 0 {
		fmt.Fprintf(&b, "\nNa fila de ver/ler: %d.", total)
		if it, err := a.store.RandomItem(ctx, store.ItemFilter{}, 0); err == nil {
			fmt.Fprintf(&b, " Sugestão do dia:\n%s %s\n%s", kindIcon(it.Kind), itemLabel(it), it.URL)
		} else if !errors.Is(err, store.ErrNotFound) {
			a.log.Error("resumo: sorteio", "err", err)
		}
	}
	return Notification{Text: b.String()}, true
}

var weekdayLong = [...]string{"domingo", "segunda", "terça", "quarta", "quinta", "sexta", "sábado"}
