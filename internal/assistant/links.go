package assistant

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/eduardoluiz7/dudu/internal/linkmeta"
	"github.com/eduardoluiz7/dudu/internal/store"
)

var (
	urlRe = regexp.MustCompile(`https?://[^\s<>"']+`)
	tagRe = regexp.MustCompile(`(?:^|\s)#([\p{L}\p{N}_-]{1,30})`)
)

// extractURLs junta as URLs do texto com as que o Telegram marcou, sem repetir.
func extractURLs(text string, links []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		u = strings.TrimRight(u, ".,;:!?)]}»”")
		if p, err := url.Parse(u); err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
			return
		}
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	for _, l := range links {
		add(l)
	}
	for _, u := range urlRe.FindAllString(text, -1) {
		add(u)
	}
	return out
}

// extractTags pega as #tags do texto (fora das URLs), em minúsculas.
func extractTags(text string) []string {
	text = urlRe.ReplaceAllString(text, " ")
	seen := map[string]bool{}
	var out []string
	for _, m := range tagRe.FindAllStringSubmatch(text, -1) {
		t := strings.ToLower(m[1])
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func (a *Assistant) saveLinks(ctx context.Context, text string, urls []string) Reply {
	tags := extractTags(text)
	if len(urls) > 5 {
		urls = urls[:5]
	}
	var lines []string
	var lastID int64
	for _, u := range urls {
		title := ""
		if a.titles != nil {
			title = a.titles.Title(ctx, u)
		}
		it := store.Item{URL: u, Title: title, Kind: linkmeta.KindOf(u), Tags: tags}
		id, existed, err := a.store.AddItem(ctx, it)
		if err != nil {
			a.log.Error("salvando link", "err", err)
			lines = append(lines, "Não consegui salvar "+u)
			continue
		}
		lastID = id
		if existed {
			lines = append(lines, fmt.Sprintf("Já estava na fila: #%d %s", id, itemLabel(it)))
			continue
		}
		lines = append(lines, fmt.Sprintf("Salvo #%d %s %s", id, kindIcon(it.Kind), itemLabel(it)))
	}
	if len(tags) > 0 {
		lines = append(lines, "Tags: #"+strings.Join(tags, " #"))
	}
	r := Reply{Text: strings.Join(lines, "\n")}
	if len(urls) == 1 && lastID != 0 {
		sid := strconv.FormatInt(lastID, 10)
		r.Buttons = [][]Button{{{Text: "🗑 Desfazer", Data: "item:del:" + sid}}}
	}
	return r
}

func kindIcon(kind string) string {
	switch kind {
	case linkmeta.KindVideo:
		return "🎬"
	case linkmeta.KindWatch:
		return "📺"
	case linkmeta.KindPodcast:
		return "🎧"
	default:
		return "📖"
	}
}

func itemLabel(it store.Item) string {
	if it.Title != "" {
		return it.Title
	}
	if u, err := url.Parse(it.URL); err == nil {
		s := u.Host + u.Path
		if utf8.RuneCountInString(s) > 60 {
			s = string([]rune(s)[:60]) + "…"
		}
		return s
	}
	return it.URL
}

// parseItemFilter lê "video", "vídeos", "#tag".
func parseItemFilter(args string) (store.ItemFilter, error) {
	var f store.ItemFilter
	for _, w := range strings.Fields(strings.ToLower(args)) {
		if strings.HasPrefix(w, "#") {
			f.Tag = strings.TrimPrefix(w, "#")
			continue
		}
		w = strings.TrimSuffix(strings.ReplaceAll(w, "í", "i"), "s")
		switch w {
		case "video":
			f.Kind = linkmeta.KindVideo
		case "leitura", "ler", "artigo":
			f.Kind = linkmeta.KindReading
		case "assistir", "filme", "serie", "série":
			f.Kind = linkmeta.KindWatch
		case "podcast", "ouvir":
			f.Kind = linkmeta.KindPodcast
		default:
			return f, fmt.Errorf("Não entendi o filtro %q. Use video, leitura, assistir, podcast ou #tag.", w)
		}
	}
	return f, nil
}

func (a *Assistant) listItems(ctx context.Context, args string) Reply {
	f, err := parseItemFilter(args)
	if err != nil {
		return Reply{Text: err.Error()}
	}
	items, total, err := a.store.PendingItems(ctx, f, 20)
	if err != nil {
		a.log.Error("listando itens", "err", err)
		return Reply{Text: "Não consegui ler a fila."}
	}
	if total == 0 {
		if f != (store.ItemFilter{}) {
			return Reply{Text: "Nada na fila com esse filtro."}
		}
		return Reply{Text: "Sua fila está vazia. Mande um link para eu guardar."}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Na fila (%d):\n", total)
	for _, it := range items {
		fmt.Fprintf(&b, "\n#%d %s %s", it.ID, kindIcon(it.Kind), itemLabel(it))
		if len(it.Tags) > 0 {
			b.WriteString("  #" + strings.Join(it.Tags, " #"))
		}
		fmt.Fprintf(&b, "\n%s\n", it.URL)
	}
	if total > len(items) {
		fmt.Fprintf(&b, "\n… e mais %d. Use um filtro, como /lista video.", total-len(items))
	}
	b.WriteString("\n/feito N quando terminar · /sorteia para escolher")
	return Reply{Text: b.String()}
}

func (a *Assistant) randomItem(ctx context.Context, args string, exclude int64) Reply {
	f, err := parseItemFilter(args)
	if err != nil {
		return Reply{Text: err.Error()}
	}
	it, err := a.store.RandomItem(ctx, f, exclude)
	if errors.Is(err, store.ErrNotFound) {
		if exclude != 0 {
			return Reply{Toast: "Não há outro item na fila."}
		}
		return Reply{Text: "Sua fila está vazia. Mande um link para eu guardar."}
	}
	if err != nil {
		a.log.Error("sorteando item", "err", err)
		return Reply{Text: "Não consegui ler a fila."}
	}
	sid := strconv.FormatInt(it.ID, 10)
	return Reply{
		Text: fmt.Sprintf("🎲 Que tal este?\n\n#%d %s %s\n%s", it.ID, kindIcon(it.Kind), itemLabel(it), it.URL),
		Buttons: [][]Button{{
			{Text: "✅ Feito", Data: "item:done:" + sid},
			{Text: "🎲 Outro", Data: "item:next:" + sid},
		}},
	}
}

func parseID(args string) (int64, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(args), "#")
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0
}

func (a *Assistant) itemDone(ctx context.Context, args string) Reply {
	id, ok := parseID(args)
	if !ok {
		return Reply{Text: "Diga o número do item, por exemplo: /feito 12. Veja os números em /lista."}
	}
	it, err := a.store.MarkItemDone(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Reply{Text: fmt.Sprintf("Não achei o item #%d.", id)}
	}
	if err != nil {
		a.log.Error("marcando item", "err", err)
		return Reply{Text: "Não consegui marcar o item."}
	}
	return Reply{Text: fmt.Sprintf("✅ Feito: %s", itemLabel(it))}
}

func (a *Assistant) deleteItem(ctx context.Context, args string) Reply {
	id, ok := parseID(args)
	if !ok {
		return Reply{Text: "Diga o número do item, por exemplo: /apagar 12."}
	}
	it, err := a.store.DeleteItem(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Reply{Text: fmt.Sprintf("Não achei o item #%d.", id)}
	}
	if err != nil {
		a.log.Error("apagando item", "err", err)
		return Reply{Text: "Não consegui apagar o item."}
	}
	return Reply{Text: fmt.Sprintf("🗑 Apagado: %s", itemLabel(it))}
}

// itemCallback trata "done:N", "next:N" e "del:N".
func (a *Assistant) itemCallback(ctx context.Context, data string) Reply {
	action, rawID, _ := strings.Cut(data, ":")
	id, ok := parseID(rawID)
	if !ok {
		return Reply{Toast: "Item inválido."}
	}
	switch action {
	case "done":
		r := a.itemDone(ctx, rawID)
		r.Toast = "Feito!"
		return r
	case "next":
		r := a.randomItem(ctx, "", id)
		return r
	case "del":
		r := a.deleteItem(ctx, rawID)
		r.Toast = "Apagado."
		return r
	}
	return Reply{Toast: "Botão desconhecido."}
}
