package config

import (
	"log/slog"
	"strings"
	"testing"
)

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func TestDefaults(t *testing.T) {
	t.Parallel()
	c, err := load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Production || c.APIAddr != "127.0.0.1:8090" || c.PublicURL.String() != "http://localhost:5173" ||
		!strings.Contains(c.DatabaseURL, "127.0.0.1:5433") || c.DatabaseMaxConns != 20 || c.DevLogin ||
		c.Timezone != "Asia/Almaty" || c.LogLevel != slog.LevelInfo ||
		c.TelegramBotUsername != "" || c.TelegramClientID != "" || c.TelegramClientSecret != "" ||
		c.TelegramOIDCIssuer != "https://oauth.telegram.org" || c.NotifierAddr != "127.0.0.1:9090" ||
		c.TelegramBotToken != "" || c.TelegramAPIURL != "" {
		t.Errorf("%+v", c)
	}
}

func TestSettingsAreRead(t *testing.T) {
	t.Parallel()
	c, err := load(env(map[string]string{
		"APP_ENV": "production", "API_ADDR": ":80", "PUBLIC_URL": "https://seatkz.kz",
		"DATABASE_URL": "postgres://a:b@db:5432/c", "DATABASE_MAX_CONNS": "5", "DEV_LOGIN": "false",
		"TIMEZONE": "UTC", "LOG_LEVEL": "WARN", "TELEGRAM_BOT_USERNAME": "@seatkz_bot",
		"TELEGRAM_CLIENT_ID": "123", "TELEGRAM_CLIENT_SECRET": "shh",
		"TELEGRAM_OIDC_ISSUER": "http://127.0.0.1:1234", "NOTIFIER_ADDR": "notifier:9090",
		"TELEGRAM_BOT_TOKEN": " 424242:AAsecret\n", "TELEGRAM_API_URL": "http://127.0.0.1:1235",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Production || c.APIAddr != ":80" || c.PublicURL.Scheme != "https" || c.DatabaseMaxConns != 5 ||
		c.Timezone != "UTC" || c.LogLevel != slog.LevelWarn || c.TelegramBotUsername != "seatkz_bot" ||
		c.TelegramClientID != "123" || c.TelegramClientSecret != "shh" ||
		c.TelegramOIDCIssuer != "http://127.0.0.1:1234" || c.NotifierAddr != "notifier:9090" ||
		c.TelegramBotToken != "424242:AAsecret" || c.TelegramAPIURL != "http://127.0.0.1:1235" {
		t.Errorf("%+v", c)
	}
}

func TestABadSettingIsNamed(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, value string }{
		{"APP_ENV", "staging"},
		{"API_ADDR", "8090"},
		{"PUBLIC_URL", "seatkz.kz"},
		{"DATABASE_URL", "postgres://%"},
		{"DATABASE_MAX_CONNS", "0"},
		{"DATABASE_MAX_CONNS", "many"},
		{"DEV_LOGIN", "yes please"},
		{"TIMEZONE", "Asia/Nowhere"},
		{"LOG_LEVEL", "loud"},
		{"NOTIFIER_ADDR", "notifier"},
		{"NOTIFIER_ADDR", "notifier:"},
		{"TELEGRAM_OIDC_ISSUER", "oauth.telegram.org"},
		{"PUBLIC_URL", "https://seatkz.kz/app"},
		{"TIMEZONE", "Local"},
		{"TELEGRAM_BOT_USERNAME", "https://t.me/seatkz_bot"},
	} {
		_, err := load(env(map[string]string{test.name: test.value}))
		if err == nil || !strings.Contains(err.Error(), test.name) {
			t.Errorf("%s=%s: %v", test.name, test.value, err)
		}
	}
}

func TestABadBotSettingDoesNotShowTheToken(t *testing.T) {
	t.Parallel()
	const secret = "AAvery-Secret_token0123456789"
	for name, c := range map[string]struct {
		vars map[string]string
		want string
	}{
		"a token with a space": {
			map[string]string{"TELEGRAM_BOT_TOKEN": "424242:" + secret + " x"}, "TELEGRAM_BOT_TOKEN"},
		"the address of a request in place of the token": {
			map[string]string{"TELEGRAM_BOT_TOKEN": "https://api.telegram.org/bot424242:" + secret}, "TELEGRAM_BOT_TOKEN"},
		"an address without a scheme": {
			map[string]string{"TELEGRAM_BOT_TOKEN": "424242:" + secret, "TELEGRAM_API_URL": "api.telegram.org"},
			"TELEGRAM_API_URL"},
		"a bad address and no token": {
			map[string]string{"TELEGRAM_API_URL": "ftp://telegram"}, "TELEGRAM_API_URL"},
	} {
		_, err := load(env(c.vars))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		} else if strings.Contains(err.Error(), "AAvery") {
			t.Errorf("%s: the error shows the token: %v", name, err)
		}
	}
}

func TestTelegramLoginNeedsBothSettings(t *testing.T) {
	t.Parallel()
	for set, missing := range map[string]string{
		"TELEGRAM_CLIENT_ID":     "TELEGRAM_CLIENT_SECRET",
		"TELEGRAM_CLIENT_SECRET": "TELEGRAM_CLIENT_ID",
	} {
		_, err := load(env(map[string]string{set: "value-that-must-not-show"}))
		if err == nil || !strings.HasPrefix(err.Error(), missing+" is missing") {
			t.Errorf("only %s: %v", set, err)
		} else if strings.Contains(err.Error(), "value-that-must-not-show") {
			t.Errorf("the error shows the value: %v", err)
		}
	}
}

func TestProductionWantsHTTPS(t *testing.T) {
	t.Parallel()
	// Unset means the development address.
	for _, address := range []string{"", "http://seatkz.kz"} {
		_, err := load(env(map[string]string{"APP_ENV": "production", "PUBLIC_URL": address}))
		if err == nil || !strings.Contains(err.Error(), "PUBLIC_URL") {
			t.Errorf("PUBLIC_URL=%q: %v", address, err)
		}
	}
}

func TestProductionRefusesDevLogin(t *testing.T) {
	t.Parallel()
	_, err := load(env(map[string]string{"APP_ENV": "production", "DEV_LOGIN": "true"}))
	if err == nil || !strings.Contains(err.Error(), "DEV_LOGIN") {
		t.Errorf("got %v", err)
	}
	if c, err := load(env(map[string]string{"DEV_LOGIN": "true"})); err != nil || !c.DevLogin {
		t.Errorf("in development: %v", err)
	}
}
