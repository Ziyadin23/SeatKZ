// Command bot answers SeatKZ's students in Telegram. It polls Telegram, which
// allows one poller to a bot, so exactly one of these runs.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the container image may carry no time zone database

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/bot"
	"github.com/Ziyadin23/SeatKZ/internal/config"
	"github.com/Ziyadin23/SeatKZ/internal/postgres"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	// After the first signal a second one ends the process at once.
	context.AfterFunc(ctx, stop)

	if err := run(ctx, os.Getenv); err != nil {
		slog.Error("bot failed", "error", err.Error())
		os.Exit(1)
	}
}

// run works until ctx ends. getenv gives the two settings that only the bot
// reads; the others come from the environment through config.
func run(ctx context.Context, getenv func(string) string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	token := strings.TrimSpace(getenv("TELEGRAM_BOT_TOKEN"))
	if token == "" {
		return errors.New("TELEGRAM_BOT_TOKEN is required")
	}
	location, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return fmt.Errorf("TIMEZONE: %w", err)
	}

	logOptions := &slog.HandlerOptions{Level: cfg.LogLevel}
	var logHandler slog.Handler = slog.NewTextHandler(os.Stderr, logOptions)
	if cfg.Production {
		logHandler = slog.NewJSONHandler(os.Stderr, logOptions)
	}
	logger := slog.New(logHandler)
	slog.SetDefault(logger)

	pool, err := postgres.Open(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	students, err := bot.New(bot.Config{
		Token:     token,
		ServerURL: strings.TrimSpace(getenv("TELEGRAM_API_URL")),
		Booking:   booking.New(pool),
		Accounts:  accounts.New(pool),
		Pool:      pool,
		PublicURL: cfg.PublicURL,
		Location:  location,
		Logger:    logger,
	})
	switch {
	case errors.Is(err, telegram.ErrServerURL):
		return fmt.Errorf("TELEGRAM_API_URL: %w", err)
	case err != nil:
		return fmt.Errorf("TELEGRAM_BOT_TOKEN: %w", err)
	}

	logger.Info("bot started")
	students.Run(ctx)
	logger.Info("bot stopped")
	return nil
}
