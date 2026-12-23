package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"
)

type settings struct {
	addr      string
	redisAddr string
	redisDB   int
	token     string
	apiURL    string // empty means Telegram itself
	location  *time.Location
	logLevel  slog.Level
}

// loadSettings reads and checks the environment. Every error names the variable.
func loadSettings(getenv func(string) string) (settings, error) {
	value := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return fallback
	}
	s := settings{
		addr:      value("NOTIFIER_ADDR", "127.0.0.1:9090"),
		redisAddr: value("REDIS_ADDR", "127.0.0.1:6381"),
		token:     value("TELEGRAM_BOT_TOKEN", ""),
		apiURL:    value("TELEGRAM_API_URL", ""),
	}

	for _, v := range []struct{ name, addr string }{{"NOTIFIER_ADDR", s.addr}, {"REDIS_ADDR", s.redisAddr}} {
		if _, port, err := net.SplitHostPort(v.addr); err != nil || port == "" {
			return s, fmt.Errorf("%s must be host:port, got %q", v.name, v.addr)
		}
	}
	db, err := strconv.Atoi(value("REDIS_DB", "0"))
	if err != nil || db < 0 {
		return s, fmt.Errorf("REDIS_DB must be a number, 0 or higher, got %q", getenv("REDIS_DB"))
	}
	s.redisDB = db

	if s.token == "" {
		return s, errors.New("TELEGRAM_BOT_TOKEN is required")
	}
	zone := value("TIMEZONE", "Asia/Almaty")
	if s.location, err = time.LoadLocation(zone); err != nil {
		return s, fmt.Errorf("TIMEZONE is not a known time zone: %q", zone)
	}
	level := value("LOG_LEVEL", "info")
	if err := s.logLevel.UnmarshalText([]byte(level)); err != nil {
		return s, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error, got %q", level)
	}
	return s, nil
}
