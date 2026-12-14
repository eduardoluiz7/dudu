package assistant

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/eduardoluiz7/dudu/internal/store"
)

const maxNoteRunes = 4000

func (a *Assistant) addNote(ctx context.Context, text string) Reply {
	text = strings.TrimSpace(text)
	if text == "" {
		return Reply{Text: "Escreva a nota depois do comando, por exemplo: /nota ligar para a florista."}
	}
	if utf8.RuneCountInString(text) > maxNoteRunes {
		return Reply{Text: fmt.Sprintf("Nota grande demais (máximo de %d caracteres).", maxNoteRunes)}
	}
	id, err := a.store.AddNote(ctx, text)
	if err != nil {
		a.log.Error("salvando nota", "err", err)
		return Reply{Text: "Não consegui salvar a nota."}
	}
	sid := strconv.FormatInt(id, 10)
	return Reply{
		Text:    fmt.Sprintf("📝 Nota #%d salva. Veja em /notas.", id),
		Buttons: [][]Button{{{Text: "🗑 Desfazer", Data: "note:del:" + sid}}},
	}
}

func (a *Assistant) listNotes(ctx context.Context, query string) Reply {
	notes, err := a.store.Notes(ctx, query, 15)
	if err != nil {
		a.log.Error("listando notas", "err", err)
		return Reply{Text: "Não consegui ler as notas."}
	}
	if len(notes) == 0 {
		if strings.TrimSpace(query) != "" {
			return Reply{Text: "Nenhuma nota com esse termo."}
		}
		return Reply{Text: "Nenhuma nota ainda. Qualquer texto sem link que você me mandar vira nota."}
	}
	var b strings.Builder
	if strings.TrimSpace(query) != "" {
		fmt.Fprintf(&b, "Notas com %q:\n", strings.TrimSpace(query))
	} else {
		b.WriteString("Últimas notas:\n")
	}
	for _, n := range notes {
		text := n.Text
		if utf8.RuneCountInString(text) > 300 {
			text = string([]rune(text)[:300]) + "…"
		}
		fmt.Fprintf(&b, "\n#%d · %s\n%s\n", n.ID, a.formatTime(n.CreatedAt), text)
	}
	return Reply{Text: b.String()}
}

func (a *Assistant) deleteNote(ctx context.Context, args string) Reply {
	id, ok := parseID(args)
	if !ok {
		return Reply{Text: "Diga o número da nota, por exemplo: /apagarnota 5."}
	}
	_, err := a.store.DeleteNote(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Reply{Text: fmt.Sprintf("Não achei a nota #%d.", id)}
	}
	if err != nil {
		a.log.Error("apagando nota", "err", err)
		return Reply{Text: "Não consegui apagar a nota."}
	}
	return Reply{Text: fmt.Sprintf("🗑 Nota #%d apagada.", id)}
}

func (a *Assistant) noteCallback(ctx context.Context, data string) Reply {
	action, rawID, _ := strings.Cut(data, ":")
	if action != "del" {
		return Reply{Toast: "Botão desconhecido."}
	}
	r := a.deleteNote(ctx, rawID)
	r.Toast = "Apagada."
	return r
}
