// The api command serves the REST API.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // so that TIMEZONE also works in an image without zone files

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
	"github.com/Ziyadin23/SeatKZ/internal/config"
	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
	"github.com/Ziyadin23/SeatKZ/internal/httpapi"
	"github.com/Ziyadin23/SeatKZ/internal/outbox"
	"github.com/Ziyadin23/SeatKZ/internal/postgres"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logOptions := &slog.HandlerOptions{Level: cfg.LogLevel}
	var logHandler slog.Handler = slog.NewTextHandler(os.Stderr, logOptions)
	if cfg.Production {
		logHandler = slog.NewJSONHandler(os.Stderr, logOptions)
	}
	logger := slog.New(logHandler)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := postgres.Open(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	var telegramLogin *accounts.TelegramLogin
	if cfg.TelegramClientID != "" {
		telegramLogin = accounts.NewTelegramLogin(accounts.TelegramConfig{
			Issuer:       cfg.TelegramOIDCIssuer,
			ClientID:     cfg.TelegramClientID,
			ClientSecret: cfg.TelegramClientSecret,
			Logger:       logger,
		})
	}

	handler, err := httpapi.New(httpapi.Options{
		Booking:     booking.New(pool),
		Accounts:    accounts.New(pool),
		Clubs:       clubs.New(pool),
		Ping:        pool.Ping,
		Logger:      logger,
		PublicURL:   cfg.PublicURL,
		DevLogin:    cfg.DevLogin,
		Telegram:    telegramLogin,
		BotUsername: cfg.TelegramBotUsername,
		Timezone:    cfg.Timezone,
	})
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		// Longer than the 10 seconds a change to a seat may take.
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  2 * time.Minute,
		ErrorLog:     slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	listener, err := net.Listen("tcp", cfg.APIAddr)
	if err != nil {
		return fmt.Errorf("API_ADDR: %w", err)
	}
	logger.Info("listening", "addr", listener.Addr().String(), "devLogin", cfg.DevLogin,
		"telegramLogin", telegramLogin != nil, "notifier", cfg.NotifierAddr)

	// Reminders and messages to students. Neither needs the notifier to be up now.
	notifierConn, err := outbox.Dial(cfg.NotifierAddr)
	if err != nil {
		return fmt.Errorf("NOTIFIER_ADDR: %w", err)
	}
	defer notifierConn.Close()
	outboxCtx, stopOutbox := context.WithCancel(ctx)
	var outboxDone sync.WaitGroup
	outboxDone.Go(func() {
		outbox.New(pool, notifierv1.NewNotifierServiceClient(notifierConn), logger).Run(outboxCtx)
	})
	// Deferred last, so the loops have stopped before the connections are closed.
	defer func() {
		stopOutbox()
		outboxDone.Wait()
	}()

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	stop() // a second signal stops the program at once

	// Shutdown waits for the requests that are running, including those whose
	// browser has already gone.
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	return nil
}
