// Package bot answers students in Telegram: what is coming up, registering, the
// QR ticket and giving up a seat.
//
// It decides nothing about seats. It runs inside the API program and shares the
// website's booking service, so both follow the same rules, and a press here and
// a click there stand in one line for an event.
package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	tg "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/time/rate"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

const (
	// How many updates are taken from Telegram and worked on at once. A press has
	// to be in hand to stand in its event's line, where it waits without a
	// database connection, so this is more than any rush that is expected. What
	// doesn't fit stays unconfirmed with Telegram, in order.
	defaultInHand = 1000

	// No update is worked on for longer than this. It has to cover the wait for a
	// turn to send the answers: a full hand of presses that each bring a message
	// and a ticket takes 80 seconds at the pace.
	defaultTimeout = 90 * time.Second
	// How long a stop waits for what is in hand. The website's requests get as
	// long, side by side, and compose.yml gives the program 35 seconds to stop.
	defaultGrace = 30 * time.Second
	// The wait before the first new attempt at a busy database.
	defaultBusyPause = 500 * time.Millisecond
)

// Config is what the bot needs. A zero number or duration means the default,
// which is what the program uses; tests shorten them.
type Config struct {
	Token     string
	ServerURL string // "" means Telegram itself
	// The website's own two, not others on the same database: a second booking
	// service would be a second line for every event.
	Booking  *booking.Service
	Accounts *accounts.Service
	// Only for the database's clock.
	Pool      *pgxpool.Pool
	PublicURL *url.URL
	Location  *time.Location // the zone every time is written in
	Logger    *slog.Logger

	Timeout   time.Duration
	Grace     time.Duration
	BusyPause time.Duration

	inHand int
	// Only tests set it: a panic can't be provoked from outside.
	onIdentify func(*models.User)
}

// Bot is the running program's one bot.
type Bot struct {
	cfg Config
	log *slog.Logger
	api *tg.Bot
	// Every message and edit passes it.
	pace *rate.Limiter
}

// New checks the token and the server's address. It does not call Telegram.
func New(cfg Config) (*Bot, error) {
	if cfg.inHand <= 0 {
		cfg.inHand = defaultInHand
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Grace <= 0 {
		cfg.Grace = defaultGrace
	}
	if cfg.BusyPause <= 0 {
		cfg.BusyPause = defaultBusyPause
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Location == nil {
		cfg.Location = time.UTC
	}
	if cfg.PublicURL == nil {
		cfg.PublicURL = &url.URL{}
	}
	b := &Bot{
		cfg: cfg,
		log: cfg.Logger,
		// A burst of one spaces the messages evenly. A larger one would let more
		// than the pace through within one second.
		pace: rate.NewLimiter(messagesPerSecond, 1),
	}

	// The library's defaults start a goroutine for every update, without limit,
	// and one panic in them ends the program. Here handlers run in its workers,
	// so there are never more than inHand of them.
	api, err := telegram.NewBot(cfg.Token, cfg.ServerURL,
		tg.WithDefaultHandler(b.handle),
		tg.WithNotAsyncHandlers(),
		tg.WithWorkers(cfg.inHand),
		// Handlers keep working for this long after Run is told to stop.
		tg.WithShutdownGrace(cfg.Grace),
		tg.WithAllowedUpdates(tg.AllowedUpdates{"message", "callback_query"}),
	)
	if err != nil {
		return nil, err
	}
	b.api = api
	return b, nil
}

// Run sets the command menu and answers students until ctx ends. Then it stops
// asking for updates and finishes those in hand, for at most the grace period.
//
// The library takes a batch of at most 100 updates and confirms it to Telegram
// with its next request, which it makes once handlers have taken the whole
// batch: taken, not finished. A clean stop loses none, because those in hand are
// finished and the others are delivered again. Only if more than some 750
// messages are still waiting their turn do the last of them not go out; the
// seats are given all the same, and /my shows them. After a crash or a kill -9
// those in hand are gone, and the student has to press again. The last updates
// can also arrive a second time, which every handler has to put up with.
func (b *Bot) Run(ctx context.Context) {
	b.setCommands(ctx)
	b.api.Start(ctx)
}

// visit is one update being handled.
type visit struct {
	chat  int64
	under int // the message of the pressed button, if Telegram lets us change it
	user  accounts.User
	say   func(string) // gives the answer to a press its words, see answerPress

	// For the log. Never anything a student wrote or is called.
	kind    string // empty for an update that is none of our business
	event   uuid.UUID
	outcome string
}

func (b *Bot) handle(ctx context.Context, _ *tg.Bot, update *models.Update) {
	start := time.Now()

	// Telegram takes the answer to a press only for a short time, so it goes out
	// beside the work: at once, except that Register's waits a little to carry the
	// outcome. A seat never waits for it.
	v := &visit{outcome: "ok", say: func(string) {}}
	if q := update.CallbackQuery; q != nil {
		say, sent := b.answerPress(ctx, q.ID)
		v.say = say
		defer sent() // so that a stop waits for it too
	}

	ctx, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
	defer cancel()

	err := protect(func() error { return b.dispatch(ctx, v, update) })
	// Whatever happened, no words are coming any more. Said before finish, whose
	// apology may queue behind a rush.
	v.say("")
	b.finish(ctx, v, err, time.Since(start))
}

func (b *Bot) dispatch(ctx context.Context, v *visit, update *models.Update) error {
	switch {
	case update.CallbackQuery != nil:
		return b.press(ctx, v, update.CallbackQuery)
	case update.Message != nil:
		return b.message(ctx, v, update.Message)
	}
	return nil
}

func (b *Bot) message(ctx context.Context, v *visit, msg *models.Message) error {
	if msg.Chat.Type != models.ChatTypePrivate || msg.From == nil || msg.From.IsBot {
		return nil
	}
	// Telegram's own notes in the chat, such as the one after a login on the
	// website allowed the bot to write, ask for nothing.
	if msg.WriteAccessAllowed != nil || msg.PinnedMessage != nil || msg.ConnectedWebsite != "" {
		return nil
	}
	v.chat = msg.Chat.ID

	command, args := parseCommand(msg.Text)
	var run func() error
	switch command {
	case "start":
		run = func() error { return b.start(ctx, v, args) }
	case "events":
		run = func() error { return b.list(ctx, v, "") }
	case "my":
		run = func() error { return b.mine(ctx, v) }
	case "name":
		run = func() error { return b.name(ctx, v, args) }
	}
	v.kind = "command:" + command
	if run == nil {
		v.kind = "message" // the text is the student's own and stays out of the log
		run = func() error { return b.send(ctx, v.chat, message{text: helpText}) }
	}

	if err := b.identify(ctx, v, msg.From); err != nil {
		return err
	}
	return run()
}

// parseCommand splits "/name@seatkz_bot  New Name" into "name" and "New Name".
// The command is empty for anything that isn't one.
func parseCommand(text string) (command, args string) {
	words := strings.Fields(text)
	if len(words) == 0 || !strings.HasPrefix(words[0], "/") {
		return "", ""
	}
	command, _, _ = strings.Cut(words[0][1:], "@")
	return strings.ToLower(command), strings.Join(words[1:], " ")
}

// identify finds or creates the person, so that someone who logged in on the
// website is the same person here.
func (b *Bot) identify(ctx context.Context, v *visit, from *models.User) error {
	if b.cfg.onIdentify != nil {
		b.cfg.onIdentify(from)
	}
	user, err := b.cfg.Accounts.UpsertTelegramUser(ctx, from.ID, from.Username,
		strings.TrimSpace(from.FirstName+" "+from.LastName))
	v.user = user
	return err
}

// finish logs what happened and, if the student has had no answer, gives one.
func (b *Bot) finish(ctx context.Context, v *visit, err error, took time.Duration) {
	var panicked *panicError
	isPanic := errors.As(err, &panicked)
	if v.kind == "" && !isPanic {
		return
	}

	level := slog.LevelInfo
	var apology string
	switch {
	case err == nil:
	case errors.Is(err, tg.ErrorForbidden):
		// The student blocked the bot. Nothing is wrong and nothing can be said.
		v.outcome, err = "blocked", nil
	case errors.Is(err, errNotSent):
		level, v.outcome = slog.LevelWarn, "not_sent"
	case errors.Is(err, booking.ErrBusy):
		level, v.outcome = slog.LevelWarn, "busy"
		apology = busyText
	default:
		level, v.outcome = slog.LevelError, "error"
		if isPanic {
			v.outcome = "panic"
		}
		apology = failedText
	}
	if apology != "" && v.chat != 0 {
		if sendErr := b.lastWord(ctx, v.chat, apology); sendErr != nil {
			b.log.Warn("apology not sent", "error", short(sendErr))
		}
	}

	attrs := []any{"kind", v.kind, "outcome", v.outcome, "duration", took}
	if v.user.ID != uuid.Nil {
		attrs = append(attrs, "user", v.user.ID)
	}
	if v.event != uuid.Nil {
		attrs = append(attrs, "event", v.event)
	}
	if err != nil {
		attrs = append(attrs, "error", short(err))
	}
	if isPanic {
		attrs = append(attrs, "stack", panicked.stack)
	}
	b.log.Log(context.WithoutCancel(ctx), level, "update handled", attrs...)
}

type panicError struct {
	what  string
	stack string
}

func (e *panicError) Error() string { return "panic: " + e.what }

// protect turns a panic into an error. Without it one bad update would end the
// program.
func protect(fn func() error) (err error) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		// Only Go's own messages are kept: any other value could quote what a
		// student wrote.
		what := fmt.Sprintf("%T", p)
		if runtimeErr, ok := p.(runtime.Error); ok {
			what = runtimeErr.Error()
		}
		err = &panicError{what: what, stack: string(debug.Stack())}
	}()
	return fn()
}

// short keeps an error to one reasonable log line: the library quotes a whole
// response when it can't decode it.
func short(err error) string {
	const limit = 200
	s := err.Error()
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "") + "..."
	}
	return s
}
