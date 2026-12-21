package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eduardoluiz7/dudu/internal/ai"
)

// Brain é o modelo de linguagem; *ai.Client implementa.
type Brain interface {
	Chat(ctx context.Context, msgs []ai.Message, tools []ai.Tool) (ai.Message, error)
}

const (
	// chatWindow é até quando uma conversa anterior ainda entra no contexto.
	chatWindow = 6 * time.Hour
	// chatTurns é quantas mensagens do histórico vão para o modelo.
	chatTurns = 12
	// maxChatStored limita cada mensagem guardada no histórico.
	maxChatStored = 1500
	// maxChatInput limita a mensagem mandada para a IA.
	maxChatInput = 2000
)

var weekdaysPT = [...]string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}

func (a *Assistant) systemPrompt() string {
	now := a.now().In(a.loc)
	return strings.Join([]string{
		"Você é o Dudu, assistente pessoal no Telegram de uma única pessoa, o seu dono.",
		"Responda sempre em português do Brasil, em tom informal e curto (de uma a três frases). Texto simples, sem Markdown.",
		fmt.Sprintf("Agora é %s, %s (fuso %s).", weekdaysPT[now.Weekday()], now.Format("02/01/2006 15:04"), a.loc),
		"Use as ferramentas para agir: guardar notas, criar e listar lembretes, ver a fila de ver/ler depois, alertas de preço, rastreio de encomendas e convites do Amavio (o app de casamento do dono; um convite é um link de cadastro).",
		"Nunca diga que fez algo sem chamar a ferramenta. Não invente ids: use os que aparecem nas mensagens anteriores ou liste primeiro.",
		"Se a mensagem for só uma informação solta para guardar, use salvar_nota. Se for conversa ou uma pergunta geral, responda direto, sem ferramenta.",
		"Se faltar algo essencial (por exemplo, quando lembrar), pergunte em vez de chutar.",
	}, "\n")
}

func obj(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	o := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }

// chatTool liga uma ferramenta da IA a um comando do Dudu.
type chatTool struct {
	desc   string
	params map[string]any
	// command devolve o comando e os argumentos equivalentes, como se o dono tivesse digitado.
	command func(args map[string]any) (cmd, cmdArgs string)
}

func arg(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func join(parts ...string) string { return strings.Join(strings.Fields(strings.Join(parts, " ")), " ") }

var chatTools = map[string]chatTool{
	"salvar_nota": {
		desc:    "Guarda uma nota de texto.",
		params:  obj(map[string]any{"texto": str("O texto da nota.")}, "texto"),
		command: func(m map[string]any) (string, string) { return "nota", arg(m, "texto") },
	},
	"buscar_notas": {
		desc:    "Lista as últimas notas ou busca notas que contêm um termo.",
		params:  obj(map[string]any{"busca": str("Termo a buscar. Vazio lista as últimas.")}),
		command: func(m map[string]any) (string, string) { return "notas", arg(m, "busca") },
	},
	"criar_lembrete": {
		desc: "Agenda um lembrete.",
		params: obj(map[string]any{
			"quando": str(`Quando lembrar, num destes formatos: "em 30min", "em 2h", "em 3 dias", "hoje 18h", "amanhã 9h", "depois de amanhã 10:30", "sexta 18h", "20/12 14h", "20/12/2027 14:30". Sem hora, vale 9h.`),
			"texto":  str("Do que lembrar."),
		}, "quando", "texto"),
		command: func(m map[string]any) (string, string) {
			return "lembrar", join(arg(m, "quando"), arg(m, "texto"))
		},
	},
	"listar_lembretes": {
		desc:    "Lista os próximos lembretes, com seus ids.",
		params:  obj(nil),
		command: func(map[string]any) (string, string) { return "lembretes", "" },
	},
	"cancelar_lembrete": {
		desc:    "Cancela um lembrete pelo id.",
		params:  obj(map[string]any{"id": num("Id do lembrete.")}, "id"),
		command: func(m map[string]any) (string, string) { return "cancelar", arg(m, "id") },
	},
	"ver_fila": {
		desc:    "Mostra a fila de links para ver/ler depois, com seus ids.",
		params:  obj(map[string]any{"filtro": str(`Opcional: "video", "leitura", "assistir", "podcast" ou uma #tag.`)}),
		command: func(m map[string]any) (string, string) { return "lista", arg(m, "filtro") },
	},
	"sortear_da_fila": {
		desc:    "Sorteia algo da fila de ver/ler depois.",
		params:  obj(map[string]any{"filtro": str(`Opcional: "video", "leitura", "assistir", "podcast" ou uma #tag.`)}),
		command: func(m map[string]any) (string, string) { return "sorteia", arg(m, "filtro") },
	},
	"marcar_visto": {
		desc:    "Marca um item da fila como visto/lido, pelo id.",
		params:  obj(map[string]any{"id": num("Id do item.")}, "id"),
		command: func(m map[string]any) (string, string) { return "feito", arg(m, "id") },
	},
	"monitorar_preco": {
		desc: "Cria um alerta de preço para um produto.",
		params: obj(map[string]any{
			"link":         str("Link do produto."),
			"preco_maximo": num("Opcional: avisar quando o preço ficar igual ou abaixo deste valor em reais."),
		}, "link"),
		command: func(m map[string]any) (string, string) {
			return "monitorar", join(arg(m, "link"), arg(m, "preco_maximo"))
		},
	},
	"listar_precos": {
		desc:    "Lista os produtos com alerta de preço.",
		params:  obj(nil),
		command: func(map[string]any) (string, string) { return "precos", "" },
	},
	"rastrear_encomenda": {
		desc: "Começa a rastrear uma encomenda.",
		params: obj(map[string]any{
			"codigo":  str("Código de rastreio, ex.: QB123456789BR."),
			"apelido": str("Opcional: nome curto da encomenda."),
		}, "codigo"),
		command: func(m map[string]any) (string, string) {
			return "rastrear", join(arg(m, "codigo"), arg(m, "apelido"))
		},
	},
	"listar_encomendas": {
		desc:    "Lista as encomendas em rastreio.",
		params:  obj(nil),
		command: func(map[string]any) (string, string) { return "encomendas", "" },
	},
	"gerar_convite": {
		desc: "Prepara um convite (link de cadastro) do Amavio. O dono ainda confirma num botão.",
		params: obj(map[string]any{
			"nome":     str("Para quem é o convite."),
			"validade": str(`Opcional: validade como "72h" ou "3d" (padrão 7 dias, máximo 30d).`),
		}, "nome"),
		command: func(m map[string]any) (string, string) {
			return "convite", join(arg(m, "nome"), arg(m, "validade"))
		},
	},
	"listar_convites": {
		desc:    "Lista os últimos convites do Amavio.",
		params:  obj(nil),
		command: func(map[string]any) (string, string) { return "convites", "" },
	},
	"ajuda": {
		desc:    "Mostra tudo o que o Dudu sabe fazer.",
		params:  obj(nil),
		command: func(map[string]any) (string, string) { return "ajuda", "" },
	},
}

var toolList = func() []ai.Tool {
	names := []string{
		"salvar_nota", "buscar_notas", "criar_lembrete", "listar_lembretes", "cancelar_lembrete",
		"ver_fila", "sortear_da_fila", "marcar_visto", "monitorar_preco", "listar_precos",
		"rastrear_encomenda", "listar_encomendas", "gerar_convite", "listar_convites", "ajuda",
	}
	out := make([]ai.Tool, 0, len(names))
	for _, n := range names {
		t := chatTools[n]
		out = append(out, ai.Tool{Type: "function", Function: ai.Function{Name: n, Description: t.desc, Parameters: t.params}})
	}
	return out
}()

// converse manda a mensagem para a IA. Se ela pedir ferramentas, o Dudu roda os comandos
// equivalentes e mostra a resposta deles; senão, mostra o texto da IA.
func (a *Assistant) converse(ctx context.Context, text string) Reply {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > maxChatInput {
		return a.addNote(ctx, text) // texto longo é quase sempre algo para guardar
	}

	msgs := []ai.Message{{Role: "system", Content: a.systemPrompt()}}
	hist, err := a.store.ChatHistory(ctx, a.now().Add(-chatWindow), chatTurns)
	if err != nil {
		a.log.Warn("lendo histórico da conversa", "err", err)
	}
	for _, h := range hist {
		msgs = append(msgs, ai.Message{Role: h.Role, Content: h.Content})
	}
	msgs = append(msgs, ai.Message{Role: "user", Content: text})

	resp, err := a.brain.Chat(ctx, msgs, toolList)
	if err != nil {
		a.log.Warn("IA indisponível, salvando como nota", "err", err)
		r := a.addNote(ctx, text)
		r.Text = "🤖 Não consegui falar com a IA agora, então guardei sua mensagem como nota.\nMotivo: " + errReason(err) + "\n\n" + r.Text
		return r
	}

	var r Reply
	if len(resp.ToolCalls) > 0 {
		r = a.runTools(ctx, resp.ToolCalls)
	} else {
		r = Reply{Text: strings.TrimSpace(resp.Content)}
	}
	if r.Text == "" {
		r = Reply{Text: "Hmm, não entendi. Pode falar de outro jeito? Os comandos também funcionam: /ajuda."}
	}
	a.remember(ctx, "user", text)
	a.remember(ctx, "assistant", r.Text)
	return r
}

func (a *Assistant) runTools(ctx context.Context, calls []ai.ToolCall) Reply {
	var out Reply
	var texts []string
	for _, c := range calls {
		t, ok := chatTools[c.Function.Name]
		if !ok {
			a.log.Warn("IA pediu ferramenta desconhecida", "tool", c.Function.Name)
			continue
		}
		args := map[string]any{}
		if s := strings.TrimSpace(c.Function.Arguments); s != "" && s != "null" {
			if err := json.Unmarshal([]byte(s), &args); err != nil {
				a.log.Warn("argumentos inválidos da IA", "tool", c.Function.Name, "args", s, "err", err)
				continue
			}
		}
		cmd, cmdArgs := t.command(args)
		a.log.Info("IA chamou ferramenta", "tool", c.Function.Name, "cmd", cmd)
		r := a.HandleCommand(ctx, cmd, cmdArgs)
		if r.Text != "" {
			texts = append(texts, r.Text)
		}
		out.Buttons = append(out.Buttons, r.Buttons...)
		out.NoPreview = out.NoPreview || r.NoPreview
	}
	out.Text = strings.Join(texts, "\n\n")
	return out
}

func (a *Assistant) remember(ctx context.Context, role, content string) {
	if utf8.RuneCountInString(content) > maxChatStored {
		content = string([]rune(content)[:maxChatStored]) + "…"
	}
	if err := a.store.AddChat(ctx, role, content); err != nil {
		a.log.Warn("salvando histórico da conversa", "err", err)
	}
}

func (a *Assistant) forget(ctx context.Context) Reply {
	if err := a.store.ClearChat(ctx); err != nil {
		a.log.Error("apagando histórico da conversa", "err", err)
		return Reply{Text: "Não consegui apagar o histórico."}
	}
	return Reply{Text: "🧹 Pronto, esqueci a nossa conversa. Notas, fila e lembretes continuam guardados."}
}

// errReason resume o erro da IA numa linha curta para mostrar no chat.
func errReason(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if utf8.RuneCountInString(s) > 300 {
		s = string([]rune(s)[:300]) + "…"
	}
	return s
}
