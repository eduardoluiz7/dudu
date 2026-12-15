// Package telegram liga o Assistant ao Telegram por long polling.
package telegram

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/eduardoluiz7/dudu/internal/assistant"
)

// Handler é a parte do Assistant que o adaptador usa.
type Handler interface {
	HandleCommand(ctx context.Context, cmd, args string) assistant.Reply
	HandleText(ctx context.Context, text string, links []string) assistant.Reply
	HandleCallback(ctx context.Context, data string) assistant.Reply
	Tick(ctx context.Context) []assistant.Reply
}

// tickEvery é o intervalo em que o Dudu confere lembretes e o resumo diário.
const tickEvery = 30 * time.Second

// Run inicia o bot e bloqueia até ctx ser cancelado.
func Run(ctx context.Context, token string, allowedUserID int64, h Handler, log *slog.Logger) error {
	ad := &adapter{h: h, log: log}
	b, err := bot.New(token,
		bot.WithMiddlewares(OnlyUser(allowedUserID, log)),
		bot.WithDefaultHandler(ad.handle),
		bot.WithAllowedUpdates(bot.AllowedUpdates{"message", "callback_query"}),
		bot.WithErrorsHandler(func(err error) { log.Error("telegram", "err", err) }),
	)
	if err != nil {
		return err
	}

	cmds := make([]models.BotCommand, 0, len(assistant.Commands()))
	for _, c := range assistant.Commands() {
		cmds = append(cmds, models.BotCommand{Command: c[0], Description: c[1]})
	}
	if _, err := b.SetMyCommands(ctx, &bot.SetMyCommandsParams{Commands: cmds}); err != nil {
		log.Warn("não consegui registrar o menu de comandos", "err", err)
	}

	go ad.tickLoop(ctx, b, allowedUserID)

	log.Info("Dudu no ar (long polling)")
	b.Start(ctx)
	return nil
}

// OnlyUser deixa passar só updates do usuário permitido, em chat privado. O resto é ignorado e logado.
func OnlyUser(allowed int64, log *slog.Logger) bot.Middleware {
	return func(next bot.HandlerFunc) bot.HandlerFunc {
		return func(ctx context.Context, b *bot.Bot, u *models.Update) {
			var from *models.User
			private := false
			switch {
			case u.Message != nil:
				from = u.Message.From
				private = u.Message.Chat.Type == models.ChatTypePrivate
			case u.CallbackQuery != nil:
				from = &u.CallbackQuery.From
				m := u.CallbackQuery.Message.Message
				private = m != nil && m.Chat.Type == models.ChatTypePrivate
			}
			if from == nil || from.ID != allowed || !private {
				var id int64
				var username string
				if from != nil {
					id, username = from.ID, from.Username
				}
				log.Warn("update ignorado: usuário não autorizado", "user_id", id, "username", username, "private", private)
				return
			}
			next(ctx, b, u)
		}
	}
}

type adapter struct {
	h   Handler
	log *slog.Logger
}

// tickLoop manda os lembretes vencidos e o resumo diário. Em chat privado, o chat id é o user id.
func (a *adapter) tickLoop(ctx context.Context, b *bot.Bot, chatID int64) {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		for _, r := range a.h.Tick(ctx) {
			a.send(ctx, b, chatID, r)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *adapter) handle(ctx context.Context, b *bot.Bot, u *models.Update) {
	switch {
	case u.CallbackQuery != nil:
		a.handleCallback(ctx, b, u.CallbackQuery)
	case u.Message != nil:
		m := u.Message
		text, entities := m.Text, m.Entities
		if text == "" { // foto, vídeo ou documento encaminhado com legenda
			text, entities = m.Caption, m.CaptionEntities
		}
		if text == "" {
			a.send(ctx, b, m.Chat.ID, assistant.Reply{Text: "Por enquanto eu só entendo texto e links. Mande /ajuda para ver o que eu sei fazer."})
			return
		}
		var r assistant.Reply
		if cmd, args, ok := ParseCommand(text); ok {
			r = a.h.HandleCommand(ctx, cmd, args)
		} else {
			r = a.h.HandleText(ctx, text, Links(entities))
		}
		a.send(ctx, b, m.Chat.ID, r)
	}
}

// Links devolve as URLs escondidas em texto (text_link), que não aparecem no texto da mensagem.
func Links(entities []models.MessageEntity) []string {
	var out []string
	for _, e := range entities {
		if e.Type == models.MessageEntityTypeTextLink && e.URL != "" {
			out = append(out, e.URL)
		}
	}
	return out
}

func (a *adapter) handleCallback(ctx context.Context, b *bot.Bot, q *models.CallbackQuery) {
	// Responde logo ao Telegram para o botão parar de girar; o resultado vem na edição da mensagem.
	r := a.h.HandleCallback(ctx, q.Data)
	if _, err := b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: q.ID,
		Text:            r.Toast,
	}); err != nil {
		a.log.Warn("answerCallbackQuery", "err", err)
	}
	if r.Text == "" {
		return
	}
	m := q.Message.Message
	if m == nil {
		return
	}
	if _, err := b.EditMessageText(ctx, &bot.EditMessageTextParams{
		ChatID:             m.Chat.ID,
		MessageID:          m.ID,
		Text:               r.Text,
		ReplyMarkup:        keyboard(r.Buttons, true),
		LinkPreviewOptions: linkPreview(r),
	}); err != nil {
		a.log.Warn("editMessageText", "err", err)
		a.send(ctx, b, m.Chat.ID, r)
	}
}

func (a *adapter) send(ctx context.Context, b *bot.Bot, chatID int64, r assistant.Reply) {
	if r.Text == "" {
		return
	}
	params := &bot.SendMessageParams{ChatID: chatID, Text: r.Text, LinkPreviewOptions: linkPreview(r)}
	if kb := keyboard(r.Buttons, false); kb != nil {
		params.ReplyMarkup = kb
	}
	if _, err := b.SendMessage(ctx, params); err != nil {
		a.log.Error("sendMessage", "err", err)
	}
}

// linkPreview desliga a prévia de links quando a resposta pede.
func linkPreview(r assistant.Reply) *models.LinkPreviewOptions {
	if !r.NoPreview {
		return nil
	}
	off := true
	return &models.LinkPreviewOptions{IsDisabled: &off}
}

// keyboard monta o teclado inline. Com empty = true, devolve um teclado vazio (remove os botões).
func keyboard(rows [][]assistant.Button, empty bool) models.ReplyMarkup {
	if len(rows) == 0 {
		if empty {
			return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{}}
		}
		return nil
	}
	kb := make([][]models.InlineKeyboardButton, 0, len(rows))
	for _, row := range rows {
		r := make([]models.InlineKeyboardButton, 0, len(row))
		for _, btn := range row {
			r = append(r, models.InlineKeyboardButton{Text: btn.Text, CallbackData: btn.Data})
		}
		kb = append(kb, r)
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: kb}
}

// ParseCommand separa "/convite@DuduBot Maria 3d" em ("convite", "Maria 3d").
func ParseCommand(text string) (cmd, args string, ok bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", "", false
	}
	head, rest, _ := strings.Cut(text[1:], " ")
	if i := strings.IndexByte(head, '\n'); i >= 0 {
		rest = head[i+1:] + " " + rest
		head = head[:i]
	}
	head, _, _ = strings.Cut(head, "@")
	if head == "" {
		return "", "", false
	}
	return head, strings.TrimSpace(rest), true
}
