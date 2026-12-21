package assistant

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eduardoluiz7/dudu/internal/ai"
)

// fakeBrain devolve respostas prontas e guarda o que recebeu.
type fakeBrain struct {
	replies []ai.Message
	err     error
	got     [][]ai.Message
}

func (f *fakeBrain) Chat(_ context.Context, msgs []ai.Message, tools []ai.Tool) (ai.Message, error) {
	f.got = append(f.got, msgs)
	if f.err != nil {
		return ai.Message{}, f.err
	}
	if len(tools) == 0 {
		return ai.Message{}, errors.New("sem ferramentas")
	}
	m := f.replies[0]
	f.replies = f.replies[1:]
	return m, nil
}

func call(name, args string) ai.Message {
	return ai.Message{Role: "assistant", ToolCalls: []ai.ToolCall{{ID: "c1", Type: "function", Function: ai.FunctionCall{Name: name, Arguments: args}}}}
}

func TestChatCreatesReminder(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	b := &fakeBrain{replies: []ai.Message{call("criar_lembrete", `{"quando":"amanhã 9h","texto":"pagar o buffet"}`)}}
	e.a.brain = b

	r := e.a.HandleText(ctx, "me lembra amanhã às 9 de pagar o buffet", nil)
	if !strings.Contains(r.Text, "pagar o buffet") || len(r.Buttons) == 0 {
		t.Fatalf("reply = %+v", r)
	}
	list, err := e.store.PendingReminders(ctx, time.Time{}, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("lembretes = %v, err = %v", list, err)
	}
	want := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	if !list[0].DueAt.Equal(want) || list[0].Text != "pagar o buffet" {
		t.Errorf("lembrete = %+v", list[0])
	}

	// O prompt de sistema traz a data de agora.
	if sys := b.got[0][0]; sys.Role != "system" || !strings.Contains(sys.Content, "14/12/2026") {
		t.Errorf("system = %q", sys.Content)
	}
}

func TestChatTextReplyAndHistory(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	b := &fakeBrain{replies: []ai.Message{
		{Role: "assistant", Content: "Oi! Tudo certo por aqui."},
		{Role: "assistant", Content: "De nada!"},
	}}
	e.a.brain = b

	if r := e.a.HandleText(ctx, "oi dudu", nil); r.Text != "Oi! Tudo certo por aqui." {
		t.Fatalf("reply = %q", r.Text)
	}
	e.a.HandleText(ctx, "valeu", nil)

	// A segunda chamada leva o histórico: system, user, assistant, user.
	msgs := b.got[1]
	if len(msgs) != 4 || msgs[1].Content != "oi dudu" || msgs[2].Role != "assistant" || msgs[3].Content != "valeu" {
		t.Fatalf("mensagens = %+v", msgs)
	}

	// Nenhuma nota foi criada.
	if notes, _ := e.store.Notes(ctx, "", 10); len(notes) != 0 {
		t.Errorf("notas = %v", notes)
	}

	// /esquecer limpa o histórico.
	e.a.HandleCommand(ctx, "esquecer", "")
	if h, _ := e.store.ChatHistory(ctx, time.Time{}, 10); len(h) != 0 {
		t.Errorf("histórico = %v", h)
	}
}

func TestChatInviteKeepsConfirmation(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	e.a.brain = &fakeBrain{replies: []ai.Message{call("gerar_convite", `{"nome":"Maria Souza","validade":"3d"}`)}}

	r := e.a.HandleText(ctx, "gera um convite pra Maria Souza que vale 3 dias", nil)
	confirmData(t, r)
	if e.api.calls.Load() != 0 {
		t.Fatal("não deveria criar o convite sem o botão")
	}
}

func TestChatFallsBackToNote(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	e.a.brain = &fakeBrain{err: errors.New("429")}

	r := e.a.HandleText(ctx, "ligar para a florista", nil)
	if !strings.Contains(r.Text, "Motivo: 429") || !strings.Contains(r.Text, "Nota #1") {
		t.Fatalf("reply = %q", r.Text)
	}
	if notes, _ := e.store.Notes(ctx, "", 10); len(notes) != 1 {
		t.Errorf("notas = %v", notes)
	}
}

func TestChatLinksSkipAI(t *testing.T) {
	e := setup(t, "segredo")
	b := &fakeBrain{err: errors.New("não deveria ser chamada")}
	e.a.brain = b
	e.a.HandleText(context.Background(), "ver depois https://example.com/artigo", nil)
	if len(b.got) != 0 {
		t.Fatal("link não deveria passar pela IA")
	}
}

func TestChatToolsMatchCommands(t *testing.T) {
	e := setup(t, "segredo")
	for name, tool := range chatTools {
		cmd, _ := tool.command(map[string]any{})
		if r := e.a.HandleCommand(context.Background(), cmd, ""); strings.HasPrefix(r.Text, "Não conheço esse comando") {
			t.Errorf("ferramenta %s aponta para comando inexistente %q", name, cmd)
		}
	}
	if len(toolList) != len(chatTools) {
		t.Errorf("toolList tem %d, chatTools tem %d", len(toolList), len(chatTools))
	}
}
