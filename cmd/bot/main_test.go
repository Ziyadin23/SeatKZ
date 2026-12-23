package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

const token = "424242:AAvery-Secret_token0123456789"

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func TestABadSettingIsNamed(t *testing.T) {
	for name, c := range map[string]struct {
		vars map[string]string
		want string
	}{
		"no token": {map[string]string{}, "TELEGRAM_BOT_TOKEN is required"},
		"a token with a space": {
			map[string]string{"TELEGRAM_BOT_TOKEN": "1:abc def"}, "TELEGRAM_BOT_TOKEN"},
		"an address without a scheme": {
			map[string]string{"TELEGRAM_BOT_TOKEN": token, "TELEGRAM_API_URL": "api.telegram.org"},
			"TELEGRAM_API_URL"},
	} {
		err := run(context.Background(), env(c.vars))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		} else if strings.Contains(err.Error(), "AAvery") {
			t.Errorf("%s: the error shows the token: %v", name, err)
		}
	}
}

func TestSharedSettingsAreChecked(t *testing.T) {
	t.Setenv("TIMEZONE", "Asia/Nowhere")
	err := run(context.Background(), env(map[string]string{"TELEGRAM_BOT_TOKEN": token}))
	if err == nil || !strings.Contains(err.Error(), "TIMEZONE") {
		t.Errorf("got %v", err)
	}
}

func TestTheProgramAnswersAndStops(t *testing.T) {
	pool := testdb.New(t)
	t.Setenv("DATABASE_URL", pool.Config().ConnString())
	fake := telegramtest.NewServer()
	t.Cleanup(fake.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, env(map[string]string{"TELEGRAM_BOT_TOKEN": token, "TELEGRAM_API_URL": fake.URL}))
	}()

	fake.InjectMessage(models.User{ID: 5, FirstName: "Dana"}, "/events")
	if _, ok := fake.Await(20*time.Second, 1, "sendMessage"); !ok {
		t.Fatal("no answer")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("it did not stop")
	}
}
