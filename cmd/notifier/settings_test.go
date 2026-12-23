package main

import (
	"log/slog"
	"strings"
	"testing"
)

func environment(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestDefaults(t *testing.T) {
	s, err := loadSettings(environment(map[string]string{"TELEGRAM_BOT_TOKEN": "1:abc\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.addr != "127.0.0.1:9090" || s.redisAddr != "127.0.0.1:6381" || s.redisDB != 0 ||
		s.token != "1:abc" || s.apiURL != "" || s.location.String() != "Asia/Almaty" || s.logLevel != slog.LevelInfo {
		t.Errorf("%+v", s)
	}
}

func TestSettingsFromEnvironment(t *testing.T) {
	s, err := loadSettings(environment(map[string]string{
		"TELEGRAM_BOT_TOKEN": "1:abc", "NOTIFIER_ADDR": ":7000", "REDIS_ADDR": "redis:6379",
		"REDIS_DB": "3", "TELEGRAM_API_URL": "http://fake", "TIMEZONE": "Europe/London", "LOG_LEVEL": "DEBUG",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s.addr != ":7000" || s.redisAddr != "redis:6379" || s.redisDB != 3 || s.apiURL != "http://fake" ||
		s.location.String() != "Europe/London" || s.logLevel != slog.LevelDebug {
		t.Errorf("%+v", s)
	}
}

func TestBadSettingsNameTheVariable(t *testing.T) {
	for name, bad := range map[string]string{
		"TELEGRAM_BOT_TOKEN": "",
		"NOTIFIER_ADDR":      "9090",
		"REDIS_ADDR":         "localhost",
		"REDIS_DB":           "-1",
		"TIMEZONE":           "Almaty",
		"LOG_LEVEL":          "loud",
	} {
		env := map[string]string{"TELEGRAM_BOT_TOKEN": "1:abc"}
		env[name] = bad
		if _, err := loadSettings(environment(env)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%q: %v", name, bad, err)
		}
	}
}
