// Command notifier delivers SeatKZ's messages to students in Telegram.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	// The container image may carry no time zone database.
	_ "time/tzdata"

	"github.com/redis/go-redis/v9"

	"github.com/Ziyadin23/SeatKZ/internal/notifier"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

func main() {
	if err := run(); err != nil {
		slog.Error("notifier failed", "error", err.Error())
		os.Exit(1)
	}
}

func run() error {
	s, err := loadSettings(os.Getenv)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: s.logLevel}))
	slog.SetDefault(logger)
	redis.SetLogger(redisLogger{logger})

	client, err := telegram.NewBot(s.token, s.apiURL)
	switch {
	case errors.Is(err, telegram.ErrServerURL):
		return fmt.Errorf("TELEGRAM_API_URL: %w", err)
	case err != nil:
		return fmt.Errorf("TELEGRAM_BOT_TOKEN: %w", err)
	}
	lis, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("NOTIFIER_ADDR: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	// After the first signal a second one ends the process at once.
	context.AfterFunc(ctx, stop)

	return notifier.Run(ctx, lis, notifier.Config{
		RedisAddr: s.redisAddr,
		RedisDB:   s.redisDB,
		Bot:       client,
		Location:  s.location,
		Logger:    logger,
	})
}

// redisLogger puts the Redis client's own messages into the structured log.
type redisLogger struct{ log *slog.Logger }

func (l redisLogger) Printf(ctx context.Context, format string, args ...any) {
	l.log.DebugContext(ctx, fmt.Sprintf(format, args...), "source", "redis")
}
