// Comando dudu: assistente pessoal no Telegram.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // fuso America/Sao_Paulo mesmo em imagens sem tzdata

	"github.com/eduardoluiz7/dudu/internal/assistant"
	"github.com/eduardoluiz7/dudu/internal/config"
	"github.com/eduardoluiz7/dudu/internal/invites"
	"github.com/eduardoluiz7/dudu/internal/linkmeta"
	"github.com/eduardoluiz7/dudu/internal/price"
	"github.com/eduardoluiz7/dudu/internal/store"
	"github.com/eduardoluiz7/dudu/internal/telegram"
	"github.com/eduardoluiz7/dudu/internal/tracking"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("encerrando com erro", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	inv := invites.NewClient(cfg.InviteAPIURL, cfg.InviteAPIToken, cfg.InviteTimeout, nil)
	var tracker assistant.Tracker // nil (de verdade) desliga o /rastrear
	if cfg.PacoteVicioAPIKey != "" {
		tracker = tracking.NewClient("", cfg.PacoteVicioAPIKey, 15*time.Second)
	} else {
		log.Warn("PACOTEVICIO_API_KEY vazia: /rastrear desligado")
	}
	a := assistant.New(assistant.Options{
		Store:      st,
		Invites:    inv,
		Titles:     linkmeta.NewFetcher(8 * time.Second),
		Log:        log,
		Location:   cfg.Location,
		DailyHour:  cfg.DailyHour,
		Prices:     price.NewFetcher(15 * time.Second),
		Tracker:    tracker,
		PriceEvery: cfg.PriceCheckEvery,
		TrackEvery: cfg.TrackingCheckEvery,
	})

	log.Info("iniciando", "invite_api", cfg.InviteAPIURL, "db", cfg.DBPath, "timezone", cfg.Location, "daily_hour", cfg.DailyHour, "price_every", cfg.PriceCheckEvery, "tracking_every", cfg.TrackingCheckEvery, "allowed_user_id", cfg.AllowedUserID)
	return telegram.Run(ctx, cfg.TelegramToken, cfg.AllowedUserID, a, log)
}
