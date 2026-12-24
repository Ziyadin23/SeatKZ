// Package notifier takes "send this message to this chat" over gRPC, keeps it
// in a Redis queue and delivers it through Telegram. It knows nothing about
// seats.
package notifier

import (
	"log/slog"
	"time"

	"github.com/go-telegram/bot"
	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
)

const (
	// Telegram allows about 30 a second for the whole bot, and the API answers
	// students with the same token: see internal/bot for what happens then.
	messagesPerSecond = 25
	workers           = 10
	// How long a delivered message's id is remembered.
	retention   = 72 * time.Hour
	sendTimeout = 15 * time.Second
	queueName   = "notifications"
	taskType    = "notification:send"
)

// Config is what the service needs. A zero duration means the default, which is
// what the program uses; tests shorten them.
type Config struct {
	RedisAddr string
	RedisDB   int
	Bot       *bot.Bot
	Location  *time.Location // the zone every time is written in
	Logger    *slog.Logger

	RetryBase      time.Duration // wait after the first failure, doubling after each
	RetryMax       time.Duration // longest wait between two attempts
	PollInterval   time.Duration // how often idle workers look for messages
	DueInterval    time.Duration // how often retries that are due are picked up
	HealthInterval time.Duration // how often Redis is checked
}

func (c Config) withDefaults() Config {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Location == nil {
		c.Location = time.UTC
	}
	for _, d := range []struct {
		value    *time.Duration
		fallback time.Duration
	}{
		{&c.RetryBase, time.Second},
		{&c.RetryMax, 5 * time.Minute},
		{&c.PollInterval, 500 * time.Millisecond},
		{&c.DueInterval, time.Second},
		{&c.HealthInterval, 2 * time.Second},
	} {
		if *d.value <= 0 {
			*d.value = d.fallback
		}
	}
	return c
}

func (c Config) redisOptions() *redis.Options {
	return &redis.Options{
		Addr: c.RedisAddr,
		DB:   c.RedisDB,
		// The queue library retries by itself, and shuts its loops down one
		// after another. With go-redis's own retries on top, a frozen Redis
		// would hold up a stop for many times the timeout. One retry is enough
		// to replace a connection that went stale.
		DialTimeout:   time.Second,
		ReadTimeout:   time.Second,
		WriteTimeout:  time.Second,
		DialerRetries: 1,
		MaxRetries:    1,
		// Only Redis's cloud offerings send these, and asking a plain server
		// about them is noise on every connection.
		MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
	}
}
