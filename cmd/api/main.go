// The api command serves the REST API and, given the bot's token, answers students
// in Telegram. The website and the bot share one booking service, so an event has
// one line, wherever a student presses.
package main

import (
	"context"
	"fmt"
	"io"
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
	"github.com/Ziyadin23/SeatKZ/internal/bot"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
	"github.com/Ziyadin23/SeatKZ/internal/config"
	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
	"github.com/Ziyadin23/SeatKZ/internal/httpapi"
	"github.com/Ziyadin23/SeatKZ/internal/outbox"
	"github.com/Ziyadin23/SeatKZ/internal/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal a second one ends the program at once.
	context.AfterFunc(ctx, stop)

	if err := run(ctx, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(1)
	}
}

// run serves until ctx ends, and returns once everything it started has
// finished. It logs to logTo.
func run(ctx context.Context, logTo io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logOptions := &slog.HandlerOptions{Level: cfg.LogLevel}
	var logHandler slog.Handler = slog.NewTextHandler(logTo, logOptions)
	if cfg.Production {
		logHandler = slog.NewJSONHandler(logTo, logOptions)
	}
	logger := slog.New(logHandler)
	slog.SetDefault(logger)

	pool, err := postgres.Open(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	// One of each for the whole program: the lines that students wait in belong
	// to the booking service.
	seats := booking.New(pool)
	people := accounts.New(pool)

	// Telegram lets only one program poll for a bot's messages, so a second copy
	// of the API runs without the token.
	var telegramBot *bot.Bot
	if cfg.TelegramBotToken != "" {
		location, err := time.LoadLocation(cfg.Timezone)
		if err != nil {
			return fmt.Errorf("TIMEZONE: %w", err)
		}
		// This does not call Telegram.
		telegramBot, err = bot.New(bot.Config{
			Token:     cfg.TelegramBotToken,
			ServerURL: cfg.TelegramAPIURL,
			Booking:   seats,
			Accounts:  people,
			Pool:      pool,
			PublicURL: cfg.PublicURL,
			Location:  location,
			Logger:    logger,
		})
		if err != nil {
			return fmt.Errorf("bot: %w", err)
		}
	}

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
		Booking:     seats,
		Accounts:    people,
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
		"telegramLogin", telegramLogin != nil, "bot", telegramBot != nil, "notifier", cfg.NotifierAddr)

	// Reminders and messages to students. Neither needs the notifier to be up now.
	notifierConn, err := outbox.Dial(cfg.NotifierAddr)
	if err != nil {
		return fmt.Errorf("NOTIFIER_ADDR: %w", err)
	}
	defer notifierConn.Close()
	// Not ended by the signal: the loops go on until the requests and presses in
	// hand are done.
	outboxCtx, stopOutbox := context.WithCancel(context.WithoutCancel(ctx))
	var outboxDone sync.WaitGroup
	outboxDone.Go(func() {
		outbox.New(pool, notifierv1.NewNotifierServiceClient(notifierConn), logger).Run(outboxCtx)
	})
	// Deferred after the closing of the connections, so the loops stop before it.
	defer func() {
		stopOutbox()
		outboxDone.Wait()
	}()

	// The bot stops taking updates when ctx ends, the moment the server stops
	// taking requests, and the two finish what they have side by side. Neither
	// the bot nor the website needs Telegram to be up.
	if telegramBot != nil {
		botCtx, stopBot := context.WithCancel(ctx)
		var botDone sync.WaitGroup
		botDone.Go(func() { telegramBot.Run(botCtx) })
		// Deferred last, so it runs first: the bot finishes while the outbox and
		// the database are still there. stopBot is for a server that failed.
		defer func() {
			stopBot()
			botDone.Wait()
		}()
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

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
