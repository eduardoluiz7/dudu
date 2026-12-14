package telegram

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

func TestParseCommand(t *testing.T) {
	cases := []struct {
		in, cmd, args string
		ok            bool
	}{
		{"/convite Maria Souza 3d", "convite", "Maria Souza 3d", true},
		{"/convite@DuduBot Maria", "convite", "Maria", true},
		{"/ajuda", "ajuda", "", true},
		{"  /convites  ", "convites", "", true},
		{"/convite\nMaria", "convite", "Maria", true},
		{"oi", "", "", false},
		{"/", "", "", false},
	}
	for _, c := range cases {
		cmd, args, ok := ParseCommand(c.in)
		if cmd != c.cmd || args != c.args || ok != c.ok {
			t.Errorf("ParseCommand(%q) = %q, %q, %v", c.in, cmd, args, ok)
		}
	}
}

func TestOnlyUser(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	called := 0
	h := OnlyUser(42, log)(func(context.Context, *bot.Bot, *models.Update) { called++ })

	private := models.Chat{ID: 1, Type: models.ChatTypePrivate}
	group := models.Chat{ID: 2, Type: models.ChatTypeGroup}
	cases := []struct {
		name string
		u    *models.Update
		want bool
	}{
		{"dono em privado", &models.Update{Message: &models.Message{From: &models.User{ID: 42}, Chat: private}}, true},
		{"outro usuário", &models.Update{Message: &models.Message{From: &models.User{ID: 7}, Chat: private}}, false},
		{"dono em grupo", &models.Update{Message: &models.Message{From: &models.User{ID: 42}, Chat: group}}, false},
		{"mensagem sem remetente", &models.Update{Message: &models.Message{Chat: private}}, false},
		{"botão do dono", &models.Update{CallbackQuery: &models.CallbackQuery{From: models.User{ID: 42},
			Message: models.MaybeInaccessibleMessage{Message: &models.Message{Chat: private}}}}, true},
		{"botão de outro", &models.Update{CallbackQuery: &models.CallbackQuery{From: models.User{ID: 7},
			Message: models.MaybeInaccessibleMessage{Message: &models.Message{Chat: private}}}}, false},
	}
	for _, c := range cases {
		called = 0
		h(context.Background(), nil, c.u)
		if (called == 1) != c.want {
			t.Errorf("%s: chamado = %v, quer %v", c.name, called == 1, c.want)
		}
	}
}
