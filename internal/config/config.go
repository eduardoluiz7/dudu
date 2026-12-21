// Package config lê a configuração do Dudu das variáveis de ambiente.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config reúne tudo o que o Dudu precisa para rodar.
type Config struct {
	// TelegramToken é o token do bot dado pelo @BotFather.
	TelegramToken string
	// AllowedUserID é o único user id do Telegram que pode usar o bot.
	AllowedUserID int64

	// InviteAPIURL é a URL base do serviço interno de convites (ex.: http://api:8081).
	InviteAPIURL string
	// InviteAPIToken é o bearer token exigido pelo endpoint de convites.
	InviteAPIToken string
	// InviteTimeout limita cada chamada ao endpoint de convites.
	InviteTimeout time.Duration

	// DBPath é o caminho do arquivo SQLite.
	DBPath string

	// Location é o fuso para ler e mostrar horários dos lembretes.
	Location *time.Location
	// DailyHour é a hora local do resumo diário; -1 desliga.
	DailyHour int

	// PacoteVicioAPIKey é a chave da API de rastreio. Vazia desliga o /rastrear.
	PacoteVicioAPIKey string
	// PriceCheckEvery é o intervalo entre checagens de preço.
	PriceCheckEvery time.Duration
	// TrackingCheckEvery é o intervalo entre consultas de rastreio.
	TrackingCheckEvery time.Duration

	// GroqAPIKey e GroqModel configuram a IA principal. Chave vazia = sem Groq.
	GroqAPIKey string
	GroqModel  string
	// GeminiAPIKey e GeminiModel configuram a IA reserva. Chave vazia = sem Gemini.
	GeminiAPIKey string
	GeminiModel  string
}

// FromEnv carrega a configuração a partir de os.Getenv.
func FromEnv() (Config, error) {
	return Load(os.Getenv)
}

// Load carrega a configuração usando getenv, o que facilita os testes.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }

	cfg := Config{
		TelegramToken:  get("TELEGRAM_BOT_TOKEN"),
		InviteAPIURL:   strings.TrimRight(get("INVITE_API_URL"), "/"),
		InviteAPIToken: get("INVITE_API_TOKEN"),
		DBPath:         get("DB_PATH"),
		InviteTimeout:  10 * time.Second,
	}

	if cfg.TelegramToken == "" {
		errs = append(errs, errors.New("TELEGRAM_BOT_TOKEN é obrigatória"))
	}

	if raw := get("TELEGRAM_ALLOWED_USER_ID"); raw == "" {
		errs = append(errs, errors.New("TELEGRAM_ALLOWED_USER_ID é obrigatória"))
	} else if id, err := strconv.ParseInt(raw, 10, 64); err != nil || id <= 0 {
		errs = append(errs, fmt.Errorf("TELEGRAM_ALLOWED_USER_ID inválida: %q", raw))
	} else {
		cfg.AllowedUserID = id
	}

	if cfg.InviteAPIURL == "" {
		cfg.InviteAPIURL = "http://api:8081"
	}
	if u, err := url.Parse(cfg.InviteAPIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, fmt.Errorf("INVITE_API_URL inválida: %q", cfg.InviteAPIURL))
	}
	if cfg.InviteAPIToken == "" {
		errs = append(errs, errors.New("INVITE_API_TOKEN é obrigatória"))
	}

	if raw := get("INVITE_API_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("INVITE_API_TIMEOUT inválida: %q", raw))
		} else {
			cfg.InviteTimeout = d
		}
	}

	if cfg.DBPath == "" {
		cfg.DBPath = "dudu.db"
	}

	tz := get("TIMEZONE")
	if tz == "" {
		tz = "America/Sao_Paulo"
	}
	if loc, err := time.LoadLocation(tz); err != nil {
		errs = append(errs, fmt.Errorf("TIMEZONE inválida: %q", tz))
	} else {
		cfg.Location = loc
	}

	cfg.DailyHour = 8
	switch raw := strings.ToLower(get("DAILY_SUMMARY_HOUR")); raw {
	case "":
	case "off", "-1", "nao", "não":
		cfg.DailyHour = -1
	default:
		h, err := strconv.Atoi(raw)
		if err != nil || h < 0 || h > 23 {
			errs = append(errs, fmt.Errorf("DAILY_SUMMARY_HOUR inválida: %q (use 0 a 23 ou off)", raw))
		} else {
			cfg.DailyHour = h
		}
	}

	cfg.PacoteVicioAPIKey = get("PACOTEVICIO_API_KEY")

	cfg.GroqAPIKey, cfg.GroqModel = get("GROQ_API_KEY"), get("GROQ_MODEL")
	if cfg.GroqModel == "" {
		cfg.GroqModel = "llama-3.3-70b-versatile"
	}
	cfg.GeminiAPIKey, cfg.GeminiModel = get("GEMINI_API_KEY"), get("GEMINI_MODEL")
	if cfg.GeminiModel == "" {
		cfg.GeminiModel = "gemini-flash-latest"
	}
	durations := []struct {
		key string
		def time.Duration
		dst *time.Duration
	}{
		{"PRICE_CHECK_INTERVAL", 6 * time.Hour, &cfg.PriceCheckEvery},
		{"TRACKING_CHECK_INTERVAL", 4 * time.Hour, &cfg.TrackingCheckEvery},
	}
	for _, d := range durations {
		*d.dst = d.def
		if raw := get(d.key); raw != "" {
			v, err := time.ParseDuration(raw)
			if err != nil || v < 30*time.Minute {
				errs = append(errs, fmt.Errorf("%s inválida: %q (use algo como 4h; mínimo 30m)", d.key, raw))
			} else {
				*d.dst = v
			}
		}
	}

	return cfg, errors.Join(errs...)
}
