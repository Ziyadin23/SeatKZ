package notifier

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
)

var (
	errExpired  = errors.New("the message expired")
	errStopping = errors.New("the worker is stopping")
	// Wraps what is wrong with the message itself, so no retry can help.
	errUnsendable = errors.New("the message can't be written")
)

// deferred asks for the next attempt after a set time instead of the usual
// growing delay.
type deferred struct{ after time.Duration }

func (d *deferred) Error() string { return "not sent yet" }

// Worker takes messages off the queue and sends them.
//
// A crash loses nothing. What was being sent is sent again once asynq sees that
// nobody renews its lease: about a minute later, or up to two if the restart is
// slow. A student whose message had already reached Telegram gets it twice.
type Worker struct {
	cfg      Config
	redis    *redis.Client
	server   *asynq.Server
	throttle *throttle

	// Cancelled by Stop, to end waits for a turn to send.
	stopping context.Context
	stop     context.CancelFunc
}

func NewWorker(cfg Config) *Worker {
	cfg = cfg.withDefaults()
	w := &Worker{cfg: cfg, redis: redis.NewClient(cfg.redisOptions()), throttle: newThrottle()}
	w.stopping, w.stop = context.WithCancel(context.Background())
	w.server = asynq.NewServerFromRedisClient(w.redis, asynq.Config{
		Concurrency:              workers,
		Queues:                   map[string]int{queueName: 1},
		RetryDelayFunc:           w.retryDelay,
		TaskCheckInterval:        cfg.PollInterval,
		DelayedTaskCheckInterval: cfg.DueInterval,
		// Longer than one send can take, so Stop never abandons a message half
		// way, which could deliver it twice.
		ShutdownTimeout: sendTimeout + 5*time.Second,
		Logger:          asynqLogger{cfg.Logger},
		LogLevel:        asynq.WarnLevel,
	})
	return w
}

// Start begins delivering in the background. It succeeds while Redis is down,
// and starts delivering once Redis is back.
func (w *Worker) Start() error {
	return w.server.Start(asynq.HandlerFunc(w.handle))
}

// Stop finishes the messages being sent and leaves the rest in the queue.
func (w *Worker) Stop() {
	w.server.Stop() // take nothing new
	w.stop()        // hand back what is only waiting
	w.server.Shutdown()
	_ = w.redis.Close()
}

// handle makes one attempt to deliver a message. What it returns decides the
// task's fate: nil completes it, SkipRetry archives it, anything else retries.
func (w *Worker) handle(ctx context.Context, task *asynq.Task) error {
	start := time.Now()
	req := &notifierv1.SendRequest{}
	if err := proto.Unmarshal(task.Payload(), req); err != nil {
		w.cfg.Logger.Error("message dropped", "outcome", "unreadable")
		return fmt.Errorf("%w: unreadable payload", asynq.SkipRetry)
	}
	retried, _ := asynq.GetRetryCount(ctx)
	attempt := retried + 1
	log := w.cfg.Logger.With("id", req.GetId(), "kind", kindOf(req), "attempt", attempt)
	report := func(level slog.Level, msg, outcome string, attrs ...any) {
		attrs = append(attrs, "outcome", outcome, "duration", time.Since(start))
		log.Log(context.Background(), level, msg, attrs...)
	}

	switch err := w.waitTurn(ctx, req.GetExpiresAt().AsTime()); {
	case errors.Is(err, errExpired):
		report(slog.LevelWarn, "message dropped", "expired")
		return nil
	case errors.Is(err, errStopping):
		report(slog.LevelInfo, "message handed back", "interrupted")
		return &deferred{}
	case err != nil:
		return err
	}

	// Looked up last, after the wait for a turn to send.
	if req.GetEventCancelled() == nil {
		switch off, err := w.redis.Exists(ctx, calledOffKey(req.GetEvent().GetId())).Result(); {
		case err != nil:
			report(slog.LevelWarn, "message not sent, will retry", "retry", "error", short(err))
			return err
		case off > 0:
			report(slog.LevelInfo, "message dropped", "called_off")
			return nil
		}
	}

	err := w.send(ctx, req)

	var tooMany *bot.TooManyRequestsError
	var migrated *bot.MigrateError
	switch {
	case err == nil:
		report(slog.LevelInfo, "message sent", "sent")
		return nil

	case errors.As(err, &tooMany):
		wait := max(time.Duration(tooMany.RetryAfter)*time.Second, time.Second)
		w.throttle.pause(wait)
		report(slog.LevelWarn, "Telegram asked to wait", "rate_limited", "retry_after", wait)
		return &deferred{after: wait}

	// 400 and 403: the chat is gone or the student blocked the bot.
	case errors.Is(err, bot.ErrorBadRequest), errors.Is(err, bot.ErrorForbidden),
		errors.As(err, &migrated), errors.Is(err, errUnsendable):
		report(slog.LevelWarn, "message refused", "failed", "error", short(err))
		return fmt.Errorf("%w: %s", asynq.SkipRetry, short(err))

	default:
		report(slog.LevelWarn, "message not sent, will retry", "retry", "error", short(err))
		return errors.New(short(err))
	}
}

// waitTurn blocks until the message may be sent. The wait ends early if the
// message expires or the worker is stopping.
func (w *Worker) waitTurn(ctx context.Context, expiresAt time.Time) error {
	waitCtx, cancel := context.WithDeadline(ctx, expiresAt)
	defer cancel()
	defer context.AfterFunc(w.stopping, cancel)()

	err := w.throttle.wait(waitCtx)
	switch {
	case w.stopping.Err() != nil:
		return errStopping
	case ctx.Err() != nil:
		return ctx.Err()
	// The limiter fails early if the turn would come after the deadline. The clock
	// is read as well, because timers stand still while a computer sleeps.
	case err != nil || !time.Now().Before(expiresAt):
		return errExpired
	}
	return nil
}

func (w *Worker) send(ctx context.Context, req *notifierv1.SendRequest) error {
	msg, err := compose(req, time.Now(), w.cfg.Location)
	if err != nil {
		return fmt.Errorf("%w: %w", errUnsendable, err)
	}
	var markup models.ReplyMarkup
	if msg.button != "" {
		markup = &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
			{{Text: cantComeLabel, CallbackData: msg.button}},
		}}
	}

	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if msg.qr != nil {
		_, err = w.cfg.Bot.SendPhoto(ctx, &bot.SendPhotoParams{
			ChatID:      req.GetChatId(),
			Photo:       &models.InputFileUpload{Filename: "ticket.png", Data: bytes.NewReader(msg.qr)},
			Caption:     msg.text,
			ParseMode:   models.ParseModeHTML,
			ReplyMarkup: markup,
		})
		return err
	}
	_, err = w.cfg.Bot.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:    req.GetChatId(),
		Text:      msg.text,
		ParseMode: models.ParseModeHTML,
	})
	return err
}

func (w *Worker) retryDelay(retried int, err error, _ *asynq.Task) time.Duration {
	var d *deferred
	switch {
	case errors.As(err, &d):
		return notEarlier(d.after)
	// Whoever was sending it died. It has waited long enough already.
	case errors.Is(err, asynq.ErrLeaseExpired):
		return 0
	}
	return notEarlier(backoff(retried, w.cfg.RetryBase, w.cfg.RetryMax))
}

// backoff doubles the wait with every failure, up to limit. The jitter keeps
// messages that failed together from all coming back together.
func backoff(retried int, base, limit time.Duration) time.Duration {
	d := base
	for i := 0; i < retried && d < limit; i++ {
		d *= 2
	}
	d = min(d, limit)
	return min(d-d/4+rand.N(d/2+1), limit)
}

// notEarlier stretches a wait to the next whole second. asynq stores the time of
// a retry in seconds, rounding down, which would cut the wait short. Waits under
// a second are only used by tests and are left alone.
func notEarlier(d time.Duration) time.Duration {
	if d < time.Second {
		return d
	}
	return time.Until(time.Now().Add(d).Truncate(time.Second).Add(time.Second))
}

// short keeps an error to one reasonable log line: the library quotes a whole
// response body when it can't decode it.
func short(err error) string {
	const limit = 200
	s := err.Error()
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "") + "..."
	}
	return s
}

// asynqLogger puts the queue library's own messages into the structured log.
type asynqLogger struct{ log *slog.Logger }

func (l asynqLogger) Debug(args ...any) { l.log.Debug(fmt.Sprint(args...), "source", "asynq") }
func (l asynqLogger) Info(args ...any)  { l.log.Info(fmt.Sprint(args...), "source", "asynq") }
func (l asynqLogger) Warn(args ...any)  { l.log.Warn(fmt.Sprint(args...), "source", "asynq") }
func (l asynqLogger) Error(args ...any) { l.log.Error(fmt.Sprint(args...), "source", "asynq") }
func (l asynqLogger) Fatal(args ...any) {
	l.Error(args...)
	os.Exit(1)
}
