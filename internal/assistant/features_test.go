package assistant

import (
	"context"
	"strings"
	"testing"
	"time"
)

type fakeTitles struct{}

func (fakeTitles) Title(_ context.Context, url string) string {
	if strings.Contains(url, "youtube") {
		return "Vídeo legal"
	}
	if strings.Contains(url, "semtitulo") {
		return ""
	}
	return "Artigo bom"
}

func TestSaveLinkListAndDone(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()

	r := e.a.HandleText(ctx, "olha isso https://www.youtube.com/watch?v=1 #casamento #Musica", nil)
	if !strings.Contains(r.Text, "Salvo #1") || !strings.Contains(r.Text, "Vídeo legal") || !strings.Contains(r.Text, "#casamento #musica") {
		t.Errorf("salvar = %q", r.Text)
	}
	// Link escondido em texto (text_link do Telegram).
	r = e.a.HandleText(ctx, "leia este artigo", []string{"https://blog.example.com/post"})
	if !strings.Contains(r.Text, "Salvo #2") || !strings.Contains(r.Text, "📖") {
		t.Errorf("salvar text_link = %q", r.Text)
	}
	// Repetido.
	r = e.a.HandleText(ctx, "https://blog.example.com/post.", nil)
	if !strings.Contains(r.Text, "Já estava na fila: #2") {
		t.Errorf("repetido = %q", r.Text)
	}

	r = e.a.HandleCommand(ctx, "lista", "")
	if !strings.Contains(r.Text, "Na fila (2)") || !strings.Contains(r.Text, "#1 🎬 Vídeo legal") {
		t.Errorf("lista = %q", r.Text)
	}
	r = e.a.HandleCommand(ctx, "lista", "vídeos")
	if !strings.Contains(r.Text, "Na fila (1)") {
		t.Errorf("lista vídeos = %q", r.Text)
	}
	r = e.a.HandleCommand(ctx, "lista", "#casamento")
	if !strings.Contains(r.Text, "Vídeo legal") || strings.Contains(r.Text, "Artigo") {
		t.Errorf("lista #casamento = %q", r.Text)
	}
	if r = e.a.HandleCommand(ctx, "lista", "batata"); !strings.Contains(r.Text, "Não entendi") {
		t.Errorf("filtro inválido = %q", r.Text)
	}

	r = e.a.HandleCommand(ctx, "sorteia", "")
	if len(r.Buttons) != 1 || !strings.Contains(r.Text, "Que tal") {
		t.Errorf("sorteia = %+v", r)
	}

	if r = e.a.HandleCommand(ctx, "feito", "#1"); !strings.Contains(r.Text, "Feito: Vídeo legal") {
		t.Errorf("feito = %q", r.Text)
	}
	// Sorteando "outro" diferente do 2 com só o 2 na fila: não há outro.
	if r = e.a.HandleCallback(ctx, "item:next:2"); r.Toast == "" || r.Text != "" {
		t.Errorf("outro = %+v", r)
	}
	if r = e.a.HandleCallback(ctx, "item:del:2"); !strings.Contains(r.Text, "Apagado") {
		t.Errorf("desfazer = %+v", r)
	}
	if r = e.a.HandleCommand(ctx, "lista", ""); !strings.Contains(r.Text, "vazia") {
		t.Errorf("lista vazia = %q", r.Text)
	}
	if r = e.a.HandleCommand(ctx, "feito", "99"); !strings.Contains(r.Text, "Não achei") {
		t.Errorf("feito 99 = %q", r.Text)
	}
}

func TestNotes(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	if r := e.a.HandleText(ctx, "ligar para a florista", nil); !strings.Contains(r.Text, "Nota #1") {
		t.Errorf("nota = %q", r.Text)
	}
	e.a.HandleCommand(ctx, "nota", "comprar 100% algodão")
	if r := e.a.HandleCommand(ctx, "notas", "FLORISTA"); !strings.Contains(r.Text, "florista") || strings.Contains(r.Text, "algodão") {
		t.Errorf("busca = %q", r.Text)
	}
	if r := e.a.HandleCommand(ctx, "notas", "100%"); !strings.Contains(r.Text, "algodão") || strings.Contains(r.Text, "florista") {
		t.Errorf("busca com %% = %q", r.Text)
	}
	if r := e.a.HandleCallback(ctx, "note:del:1"); !strings.Contains(r.Text, "apagada") {
		t.Errorf("desfazer = %+v", r)
	}
	if r := e.a.HandleCommand(ctx, "notas", ""); strings.Contains(r.Text, "florista") {
		t.Errorf("nota apagada ainda aparece: %q", r.Text)
	}
	if r := e.a.HandleCommand(ctx, "nota", ""); !strings.Contains(r.Text, "Escreva") {
		t.Errorf("nota vazia = %q", r.Text)
	}
}

func TestRemindersFireAndSnooze(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	e.a.dailyHour = -1 // isola do resumo diário

	r := e.a.HandleCommand(ctx, "lembrar", "em 30min tirar o bolo")
	if !strings.Contains(r.Text, "hoje 20:30") || !strings.Contains(r.Text, "tirar o bolo") {
		t.Errorf("lembrar = %q", r.Text)
	}
	e.a.HandleCommand(ctx, "lembrar", "amanhã 9h pagar o buffet")
	if r = e.a.HandleCommand(ctx, "lembrar", "qualquer coisa"); !strings.Contains(r.Text, "Não entendi") {
		t.Errorf("lembrar inválido = %q", r.Text)
	}
	if r = e.a.HandleCommand(ctx, "lembretes", ""); !strings.Contains(r.Text, "#1 · hoje 20:30") || !strings.Contains(r.Text, "#2 · amanhã 09:00") {
		t.Errorf("lembretes = %q", r.Text)
	}

	if n := e.a.Tick(ctx); len(n) != 0 {
		t.Fatalf("nada deveria vencer ainda: %+v", n)
	}
	*e.now = e.now.Add(31 * time.Minute)
	n := e.a.Tick(ctx)
	if len(n) != 1 || n[0].Text != "⏰ tirar o bolo" || len(n[0].Buttons[0]) != 3 {
		t.Fatalf("tick = %+v", n)
	}
	if n := e.a.Tick(ctx); len(n) != 0 {
		t.Fatalf("lembrete repetido: %+v", n)
	}

	r = e.a.HandleCallback(ctx, n[0].Buttons[0][0].Data) // +15 min
	if !strings.Contains(r.Text, "Adiado para hoje 20:46") {
		t.Errorf("adiar = %+v", r)
	}
	*e.now = e.now.Add(16 * time.Minute)
	if n := e.a.Tick(ctx); len(n) != 1 {
		t.Fatalf("adiado não disparou: %+v", n)
	}

	if r = e.a.HandleCommand(ctx, "cancelar", "2"); !strings.Contains(r.Text, "pagar o buffet") {
		t.Errorf("cancelar = %q", r.Text)
	}
	if r = e.a.HandleCommand(ctx, "cancelar", "2"); !strings.Contains(r.Text, "não está mais pendente") {
		t.Errorf("cancelar de novo = %q", r.Text)
	}
	*e.now = e.now.Add(24 * time.Hour)
	if n := e.a.Tick(ctx); len(n) != 0 {
		t.Fatalf("cancelado disparou: %+v", n)
	}
}

func TestDailySummary(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	// setup começa às 20:00 UTC; resumo às 8h.
	if n := e.a.Tick(ctx); len(n) != 0 {
		t.Fatalf("sem nada salvo não manda resumo: %+v", n)
	}
	e.a.HandleText(ctx, "https://blog.example.com/a", nil)
	e.a.HandleCommand(ctx, "lembrar", "amanhã 15h prova do vestido")

	*e.now = time.Date(2026, 12, 15, 7, 59, 0, 0, time.UTC)
	if n := e.a.Tick(ctx); len(n) != 0 {
		t.Fatalf("antes das 8h: %+v", n)
	}
	*e.now = time.Date(2026, 12, 15, 8, 0, 30, 0, time.UTC)
	n := e.a.Tick(ctx)
	if len(n) != 1 || !strings.Contains(n[0].Text, "Bom dia") || !strings.Contains(n[0].Text, "15:00 prova do vestido") ||
		!strings.Contains(n[0].Text, "Artigo bom") || !strings.Contains(n[0].Text, "terça") {
		t.Fatalf("resumo = %+v", n)
	}
	*e.now = e.now.Add(time.Hour)
	if n := e.a.Tick(ctx); len(n) != 0 {
		t.Fatalf("resumo duas vezes: %+v", n)
	}
}

func TestHelpMentionsAmavio(t *testing.T) {
	e := setup(t, "segredo")
	r := e.a.HandleCommand(context.Background(), "ajuda", "")
	for _, want := range []string{"Amavio", "/lembrar", "/lista", "/notas", "resumo"} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("ajuda sem %q", want)
		}
	}
	if strings.Contains(r.Text, "casamentos") {
		t.Error("ajuda ainda fala em app de casamentos")
	}
}

func TestExtractURLsAndTags(t *testing.T) {
	urls := extractURLs("veja (https://a.com/x), e https://b.com/y?z=1#frag. fim", []string{"https://c.com", "javascript:alert(1)"})
	want := []string{"https://c.com", "https://a.com/x", "https://b.com/y?z=1#frag"}
	if strings.Join(urls, " ") != strings.Join(want, " ") {
		t.Errorf("urls = %v", urls)
	}
	tags := extractTags("#Viagem https://x.com/#ancora texto #viagem #lua-de-mel")
	if strings.Join(tags, ",") != "viagem,lua-de-mel" {
		t.Errorf("tags = %v", tags)
	}
}
