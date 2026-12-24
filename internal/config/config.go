// Package config reads the settings of the API and the migrations from
// environment variables, and refuses to start with ones that can't work.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

// Config is the checked settings. See .env.example for what each one means.
type Config struct {
	Production          bool
	APIAddr             string
	PublicURL           *url.URL
	DatabaseURL         string
	DatabaseMaxConns    int32
	DevLogin            bool
	Timezone            string
	LogLevel            slog.Level
	TelegramBotUsername string
	// The bot's token. With it the API also answers students in Telegram.
	TelegramBotToken string
	TelegramAPIURL   string // the Bot API server; "" means Telegram itself
	// Logging in with Telegram is on when both of these are set, and off when
	// neither is.
	TelegramClientID     string
	TelegramClientSecret string
	TelegramOIDCIssuer   string
	NotifierAddr         string
}

// The letters a Telegram username is made of. Empty means there is no bot.
var botUsername = regexp.MustCompile(`^\w*$`)

// Load reads the environment.
func Load() (Config, error) {
	return load(os.Getenv)
}

// load reports the first bad setting by the name of its variable. An empty variable
// means the same as an unset one: use the default.
func load(getenv func(string) string) (Config, error) {
	get := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return fallback
	}
	c := Config{
		APIAddr:              get("API_ADDR", "127.0.0.1:8090"),
		DatabaseURL:          get("DATABASE_URL", "postgres://seatkz:seatkz@127.0.0.1:5433/seatkz?sslmode=disable"),
		Timezone:             get("TIMEZONE", "Asia/Almaty"),
		TelegramBotUsername:  strings.TrimPrefix(get("TELEGRAM_BOT_USERNAME", ""), "@"),
		TelegramBotToken:     get("TELEGRAM_BOT_TOKEN", ""),
		TelegramAPIURL:       get("TELEGRAM_API_URL", ""),
		TelegramClientID:     get("TELEGRAM_CLIENT_ID", ""),
		TelegramClientSecret: get("TELEGRAM_CLIENT_SECRET", ""),
		TelegramOIDCIssuer:   get("TELEGRAM_OIDC_ISSUER", "https://oauth.telegram.org"),
		NotifierAddr:         get("NOTIFIER_ADDR", "127.0.0.1:9090"),
	}

	switch env := get("APP_ENV", "development"); env {
	case "development":
	case "production":
		c.Production = true
	default:
		return Config{}, fmt.Errorf("APP_ENV must be development or production, not %q", env)
	}

	if _, _, err := net.SplitHostPort(c.APIAddr); err != nil {
		return Config{}, fmt.Errorf("API_ADDR must be host:port: %w", err)
	}

	// An empty host means this machine, as the notifier's own ":9090" does.
	if _, port, err := net.SplitHostPort(c.NotifierAddr); err != nil || port == "" {
		return Config{}, fmt.Errorf("NOTIFIER_ADDR must be host:port")
	}

	// The token is a password, so neither message quotes what was set.
	if c.TelegramBotToken != "" && telegram.CheckToken(c.TelegramBotToken) != nil {
		return Config{}, fmt.Errorf("TELEGRAM_BOT_TOKEN has characters that a token never has")
	}
	if c.TelegramAPIURL != "" && telegram.CheckServerURL(c.TelegramAPIURL) != nil {
		return Config{}, fmt.Errorf("TELEGRAM_API_URL must be an http or https address")
	}

	// Half a login setup is a mistake that would otherwise only show as a missing button.
	switch {
	case c.TelegramClientID != "" && c.TelegramClientSecret == "":
		return Config{}, fmt.Errorf("TELEGRAM_CLIENT_SECRET is missing, but TELEGRAM_CLIENT_ID is set")
	case c.TelegramClientID == "" && c.TelegramClientSecret != "":
		return Config{}, fmt.Errorf("TELEGRAM_CLIENT_ID is missing, but TELEGRAM_CLIENT_SECRET is set")
	}
	issuer, err := url.Parse(c.TelegramOIDCIssuer)
	if err != nil || (issuer.Scheme != "http" && issuer.Scheme != "https") || issuer.Host == "" {
		return Config{}, fmt.Errorf("TELEGRAM_OIDC_ISSUER must be an address such as https://oauth.telegram.org")
	}

	// The website and the API live at the root of the address: with a path, the
	// browser would not send the login cookie back.
	publicURL, err := url.Parse(get("PUBLIC_URL", "http://localhost:5173"))
	if err != nil || (publicURL.Scheme != "http" && publicURL.Scheme != "https") || publicURL.Host == "" ||
		strings.Trim(publicURL.Path, "/") != "" {
		return Config{}, fmt.Errorf("PUBLIC_URL must be an address such as https://example.com, with no path")
	}
	c.PublicURL = publicURL

	// The parser hides the password in its message.
	if _, err := pgxpool.ParseConfig(c.DatabaseURL); err != nil {
		return Config{}, fmt.Errorf("DATABASE_URL: %w", err)
	}

	maxConns, err := strconv.ParseInt(get("DATABASE_MAX_CONNS", "20"), 10, 32)
	if err != nil || maxConns < 1 {
		return Config{}, fmt.Errorf("DATABASE_MAX_CONNS must be a whole number, 1 or more")
	}
	c.DatabaseMaxConns = int32(maxConns)

	c.DevLogin, err = strconv.ParseBool(get("DEV_LOGIN", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("DEV_LOGIN must be true or false")
	}
	// Development login lets anyone be anyone.
	if c.DevLogin && c.Production {
		return Config{}, fmt.Errorf("DEV_LOGIN must be false when APP_ENV is production")
	}
	// Without https the session cookie would travel in the clear, and an unset
	// PUBLIC_URL means localhost.
	if c.Production && c.PublicURL.Scheme != "https" {
		return Config{}, fmt.Errorf("PUBLIC_URL must start with https:// when APP_ENV is production")
	}

	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return Config{}, fmt.Errorf("TIMEZONE: %w", err)
	}
	// Go knows "Local", but the website is told this name, and no browser does.
	if c.Timezone == "Local" {
		return Config{}, fmt.Errorf("TIMEZONE must name a zone, such as Asia/Almaty")
	}
	// It goes into links such as https://t.me/<name>.
	if !botUsername.MatchString(c.TelegramBotUsername) {
		return Config{}, fmt.Errorf("TELEGRAM_BOT_USERNAME must be the bot's username alone, such as seatkz_bot")
	}

	if err := c.LogLevel.UnmarshalText([]byte(get("LOG_LEVEL", "info"))); err != nil {
		return Config{}, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error")
	}
	return c, nil
}
