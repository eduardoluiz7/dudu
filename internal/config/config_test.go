package config

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"TELEGRAM_BOT_TOKEN":       "123:abc",
		"TELEGRAM_ALLOWED_USER_ID": "42",
		"INVITE_API_TOKEN":         "segredo",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AllowedUserID != 42 || cfg.InviteAPIURL != "http://api:8081" || cfg.DBPath != "dudu.db" || cfg.InviteTimeout != 10*time.Second {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadErrors(t *testing.T) {
	_, err := Load(env(map[string]string{
		"TELEGRAM_ALLOWED_USER_ID": "abc",
		"INVITE_API_URL":           "api:8081",
		"INVITE_API_TIMEOUT":       "x",
	}))
	if err == nil {
		t.Fatal("esperava erro")
	}
	for _, want := range []string{"TELEGRAM_BOT_TOKEN", "TELEGRAM_ALLOWED_USER_ID", "INVITE_API_URL", "INVITE_API_TOKEN", "INVITE_API_TIMEOUT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("erro não menciona %s: %v", want, err)
		}
	}
}

func TestLoadTimezoneAndDaily(t *testing.T) {
	base := map[string]string{
		"TELEGRAM_BOT_TOKEN":       "123:abc",
		"TELEGRAM_ALLOWED_USER_ID": "42",
		"INVITE_API_TOKEN":         "segredo",
	}
	cfg, err := Load(env(base))
	if err != nil || cfg.Location.String() != "America/Sao_Paulo" || cfg.DailyHour != 8 {
		t.Fatalf("padrões: %+v %v", cfg, err)
	}
	base["DAILY_SUMMARY_HOUR"] = "off"
	base["TIMEZONE"] = "America/Manaus"
	if cfg, err = Load(env(base)); err != nil || cfg.DailyHour != -1 || cfg.Location.String() != "America/Manaus" {
		t.Fatalf("off: %+v %v", cfg, err)
	}
	base["DAILY_SUMMARY_HOUR"] = "24"
	base["TIMEZONE"] = "Marte/Olympus"
	_, err = Load(env(base))
	if err == nil || !strings.Contains(err.Error(), "DAILY_SUMMARY_HOUR") || !strings.Contains(err.Error(), "TIMEZONE") {
		t.Fatalf("erros: %v", err)
	}
}
