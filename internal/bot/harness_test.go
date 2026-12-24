package bot

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
	"github.com/Ziyadin23/SeatKZ/internal/postgres"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

const testToken = "424242:AAvery-Secret_token0123456789"

var (
	dana = models.User{ID: 100, FirstName: "Dana", LastName: "Seitkali", Username: "dana_s"}
	aru  = models.User{ID: 200, FirstName: "Aruzhan"}
)

// The methods that put words in front of a student.
var speaking = []string{"sendMessage", "sendPhoto", "editMessageText"}

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// env is a bot's surroundings: a database of its own with one club, and a fake
// Telegram that refuses what the real one would.
type env struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	fake     *telegramtest.Server
	logs     *logBuffer
	cfg      Config
	booking  *booking.Service
	accounts *accounts.Service
	club     uuid.UUID
	admin    uuid.UUID
	read     map[int64]int // how many of a chat's messages a test has looked at

	mu      sync.Mutex
	hook    func(telegramtest.Call) *telegramtest.Reply
	refused []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	almaty, err := time.LoadLocation("Asia/Almaty")
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		t: t, ctx: context.Background(), pool: pool, logs: &logBuffer{}, read: map[int64]int{},
		booking: booking.New(pool), accounts: accounts.New(pool),
	}
	e.fake = telegramtest.NewServer()
	t.Cleanup(e.fake.Close)
	e.fake.AnswerFunc(e.judge)

	admin, err := e.accounts.UpsertTelegramUser(e.ctx, 1, "", "Organizer Person")
	if err != nil {
		t.Fatal(err)
	}
	e.admin = admin.ID
	e.club = e.newClub("Chess Club")
	e.cfg = Config{
		Token:     testToken,
		ServerURL: e.fake.URL,
		Booking:   e.booking,
		Accounts:  e.accounts,
		Pool:      pool,
		PublicURL: &url.URL{Scheme: "https", Host: "seatkz.example"},
		Location:  almaty,
		Logger:    slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		BusyPause: 10 * time.Millisecond,
	}
	// Runs after the bot has stopped and before the database is dropped.
	t.Cleanup(e.check)
	return e
}

// check is what must hold whatever a test did.
func (e *env) check() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, why := range e.refused {
		e.t.Errorf("Telegram would have refused: %s", why)
	}
	private := []string{testToken, "AAvery-Secret"}
	for _, sql := range []string{
		`SELECT ticket_code::text FROM registrations`,
		`SELECT name FROM users`,
		`SELECT title FROM events`,
		`SELECT location FROM events`,
	} {
		rows, err := e.pool.Query(e.ctx, sql)
		if err != nil {
			e.t.Errorf("%s: %v", sql, err)
			return
		}
		values, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			e.t.Errorf("%s: %v", sql, err)
			return
		}
		private = append(private, values...)
	}
	logged := e.logs.String()
	for _, secret := range private {
		if strings.Contains(logged, secret) {
			e.t.Errorf("the log contains %q", secret)
		}
	}
}

var (
	boldTags = regexp.MustCompile(`<b>([^<]*)</b>`)
	escapes  = regexp.MustCompile(`&(amp|lt|gt|quot);`)
)

// judge refuses the calls that Telegram refuses, and otherwise leaves the call
// to the test's hook or to the fake.
func (e *env) judge(call telegramtest.Call) *telegramtest.Reply {
	e.mu.Lock()
	defer e.mu.Unlock()
	if why := refusal(call); why != "" {
		e.refused = append(e.refused, call.Method+": "+why)
		return &telegramtest.Reply{Status: http.StatusBadRequest, Description: "Bad Request: " + why}
	}
	if e.hook != nil {
		return e.hook(call)
	}
	return nil
}

func refusal(call telegramtest.Call) string {
	// The answer to a press is plain text.
	if call.Method == "answerCallbackQuery" {
		if n := length(call.Text); n > 200 || strings.ContainsRune(call.Text, '<') {
			return "an answer to a press with tags or over 200 characters: " + call.Text
		}
		return ""
	}
	if !slices.Contains(speaking, call.Method) {
		return ""
	}
	if call.ParseMode != "HTML" {
		return "not sent as HTML"
	}
	rest := boldTags.ReplaceAllString(call.Text, "$1")
	if strings.ContainsAny(rest, "<>") {
		return "broken tags in " + call.Text
	}
	if strings.Contains(escapes.ReplaceAllString(rest, ""), "&") {
		return "broken escape in " + call.Text
	}
	limit := 4096
	if call.Method == "sendPhoto" {
		limit = 1024
	}
	if n := length(visible(call.Text)); n == 0 || n > limit {
		return fmt.Sprintf("%d characters, limit %d", n, limit)
	}
	for _, row := range call.Buttons {
		for _, button := range row {
			switch {
			case button.URL != "" && !strings.HasPrefix(button.URL, "https://"):
				return "link button to " + button.URL
			case button.URL == "" && (len(button.CallbackData) == 0 || len(button.CallbackData) > 64):
				return fmt.Sprintf("button data of %d bytes", len(button.CallbackData))
			}
		}
	}
	return ""
}

// setHook decides about calls from now on; nil lets them all succeed.
func (e *env) setHook(hook func(telegramtest.Call) *telegramtest.Reply) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hook = hook
}

// run starts a bot. cancel tells it to stop, and done is closed once it has.
func (e *env) run() (cancel func(), done <-chan struct{}) {
	e.t.Helper()
	b, err := New(e.cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		b.Run(ctx)
	}()
	e.t.Cleanup(func() {
		cancel()
		e.wait(stopped)
	})
	return cancel, stopped
}

func (e *env) wait(done <-chan struct{}) {
	e.t.Helper()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		e.t.Error("the bot did not stop")
	}
}

// start runs a bot until the test ends or stop is called, which returns once the
// bot has finished what it had.
func (e *env) start() (stop func()) {
	e.t.Helper()
	cancel, done := e.run()
	return func() {
		e.t.Helper()
		cancel()
		e.wait(done)
	}
}

func (e *env) say(user models.User, text string) { e.fake.InjectMessage(user, text) }

// press presses a button under the message 500 of the user's chat.
func (e *env) press(user models.User, data string) { e.fake.InjectCallback(user, 500, data) }

// tap presses the button with this label under a message the bot sent.
func (e *env) tap(user models.User, call telegramtest.Call, label string) {
	e.t.Helper()
	for _, row := range call.Buttons {
		for _, button := range row {
			if button.Text == label {
				e.press(user, button.CallbackData)
				return
			}
		}
	}
	e.t.Fatalf("no button %q among %q", label, labels(call))
}

// reply returns the next message or edit in the user's chat that a test has not
// seen yet, waiting for it if need be.
func (e *env) reply(user models.User) telegramtest.Call {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		all := e.fake.Calls(speaking...)
		mine := e.saidTo(user.ID)
		if seen := e.read[user.ID]; len(mine) > seen {
			e.read[user.ID]++
			return mine[seen]
		}
		if _, ok := e.fake.Await(time.Until(deadline), len(all)+1, speaking...); !ok {
			e.t.Fatalf("no answer to %s; log:\n%s", user.FirstName, e.logs)
		}
	}
}

// answer returns the n-th answer to a press, counting from 1, waiting for it if
// need be.
func (e *env) answer(n int) telegramtest.Call {
	e.t.Helper()
	all, ok := e.fake.Await(20*time.Second, n, "answerCallbackQuery")
	if !ok {
		e.t.Fatalf("%d presses answered, want %d; log:\n%s", len(all), n, e.logs)
	}
	return all[n-1]
}

// saidTo is every message and edit that reached a chat.
func (e *env) saidTo(chat int64) []telegramtest.Call {
	return slices.DeleteFunc(e.fake.Calls(speaking...), func(c telegramtest.Call) bool {
		return c.ChatID != chat || c.Status != http.StatusOK
	})
}

// nothingMore fails if the chat got a message the test didn't expect. Only
// meaningful once the bot has stopped or answered something later.
func (e *env) nothingMore(user models.User) {
	e.t.Helper()
	for _, extra := range e.saidTo(user.ID)[e.read[user.ID]:] {
		e.t.Errorf("%s also got %s: %q", user.FirstName, extra.Method, extra.Text)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func labels(call telegramtest.Call) []string {
	var out []string
	for _, row := range call.Buttons {
		for _, button := range row {
			out = append(out, button.Text)
		}
	}
	return out
}

// expect checks how a message was sent, what it says and what it offers.
func expect(t *testing.T, call telegramtest.Call, method string, parts []string, buttons ...string) {
	t.Helper()
	if call.Method != method {
		t.Errorf("%s, want %s: %q", call.Method, method, call.Text)
	}
	for _, part := range parts {
		if !strings.Contains(call.Text, part) {
			t.Errorf("%q does not say %q", call.Text, part)
		}
	}
	if got := labels(call); !slices.Equal(got, buttons) {
		t.Errorf("buttons under %q are %q, want %q", call.Text, got, buttons)
	}
}

func says(parts ...string) []string { return parts }

func decodeQR(t *testing.T, data []byte) string {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	// The picture is drawn, not photographed, so its grid is read straight off.
	// The library's search for the symbol misses about one clean code in eighty,
	// which the door page's decoder reads without trouble.
	result, err := qrcode.NewQRCodeReader().Decode(bitmap,
		map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_PURE_BARCODE: true})
	if err != nil {
		t.Fatal(err)
	}
	return result.GetText()
}

func (e *env) newClub(name string) uuid.UUID {
	e.t.Helper()
	club, err := clubs.New(e.pool).Create(e.ctx, e.admin, name)
	if err != nil {
		e.t.Fatal(err)
	}
	return club.ID
}

// event publishes an event of the club that starts after the given time.
func (e *env) event(title string, capacity int, after time.Duration) uuid.UUID {
	e.t.Helper()
	return e.publish(booking.NewEvent{Title: title, Capacity: capacity, StartsAt: time.Now().Add(after)})
}

func (e *env) publish(event booking.NewEvent) uuid.UUID {
	e.t.Helper()
	if event.ClubID == uuid.Nil {
		event.ClubID = e.club
	}
	if event.Location == "" {
		event.Location = "Room 101"
	}
	event.CreatedBy = e.admin
	id, err := e.booking.CreateEvent(e.ctx, event)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) number(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(&n); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (e *env) text(sql string, args ...any) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(&s); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// begin moves an event's start into the past.
func (e *env) begin(event uuid.UUID, ago time.Duration) {
	e.t.Helper()
	e.exec(`UPDATE events SET starts_at = now() - make_interval(secs => $2) WHERE id = $1`,
		event, ago.Seconds())
}

func (e *env) callOff(event uuid.UUID) {
	e.t.Helper()
	if err := e.booking.CancelEvent(e.ctx, event); err != nil {
		e.t.Fatal(err)
	}
}

// user is the account the bot will find for this Telegram user.
func (e *env) user(u models.User) uuid.UUID {
	e.t.Helper()
	user, err := e.accounts.UpsertTelegramUser(e.ctx, u.ID, u.Username,
		strings.TrimSpace(u.FirstName+" "+u.LastName))
	if err != nil {
		e.t.Fatal(err)
	}
	return user.ID
}

func (e *env) register(event uuid.UUID, u models.User) {
	e.t.Helper()
	if _, _, err := e.booking.Register(e.ctx, event, e.user(u), booking.ChannelWeb); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) checkIn(event uuid.UUID, u models.User) {
	e.t.Helper()
	e.exec(`UPDATE registrations SET checked_in_at = now() WHERE event_id = $1 AND user_id = $2`,
		event, e.user(u))
}

// status is the state of the user's live registration, or "".
func (e *env) status(event uuid.UUID, u models.User) string {
	e.t.Helper()
	return e.text(`
		SELECT coalesce(min(r.status), '') FROM registrations r JOIN users u ON u.id = r.user_id
		 WHERE r.event_id = $1 AND u.telegram_id = $2 AND r.status <> 'cancelled'`, event, u.ID)
}

func (e *env) ticketCode(event uuid.UUID, u models.User) string {
	e.t.Helper()
	return e.text(`
		SELECT r.ticket_code::text FROM registrations r JOIN users u ON u.id = r.user_id
		 WHERE r.event_id = $1 AND u.telegram_id = $2 AND r.status = 'confirmed'`, event, u.ID)
}

func (e *env) when(event uuid.UUID) string {
	e.t.Helper()
	var at time.Time
	if err := e.pool.QueryRow(e.ctx, `SELECT starts_at FROM events WHERE id = $1`, event).Scan(&at); err != nil {
		e.t.Fatal(err)
	}
	return telegram.When(at, e.cfg.Location)
}

func data(t *testing.T, action telegram.Action, event uuid.UUID) string {
	t.Helper()
	d, err := telegram.ButtonData(action, event.String())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// link is the text a student's app sends for a shared link.
func link(event uuid.UUID) string {
	return "/start e_" + strings.ReplaceAll(event.String(), "-", "")
}

// students are n people with telegram ids from 1000 on.
func students(n int) []models.User {
	out := make([]models.User, n)
	for i := range out {
		out[i] = models.User{ID: int64(1000 + i), FirstName: "Rusher " + strconv.Itoa(1000+i)}
	}
	return out
}

// poolWith is a second pool on the test's database, with settings of its own.
func (e *env) poolWith(settings string) *pgxpool.Pool {
	e.t.Helper()
	pool, err := postgres.Open(e.ctx, e.pool.Config().ConnString()+"&"+settings, 10)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(pool.Close)
	return pool
}

// useDB points the bot at another pool on the test's database, or at none.
func (e *env) useDB(pool *pgxpool.Pool) {
	e.cfg.Booking, e.cfg.Accounts, e.cfg.Pool = booking.New(pool), accounts.New(pool), pool
}

// lock holds the event's row, as a change in progress would, until release.
func (e *env) lock(event uuid.UUID) (release func()) {
	e.t.Helper()
	tx, err := e.pool.Begin(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	release = sync.OnceFunc(func() { _ = tx.Rollback(e.ctx) })
	e.t.Cleanup(release)
	if _, err := tx.Exec(e.ctx, `SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, event); err != nil {
		e.t.Fatal(err)
	}
	return release
}

// inHand is how many of the students a worker has taken up: that is when their
// account is made. The count of those waiting for a lock can't say this, because
// only one registration per event goes to the database at a time.
func (e *env) inHand() int {
	e.t.Helper()
	return e.number(`SELECT count(*) FROM users WHERE telegram_id >= 1000`)
}

// waiting is how many statements in this database wait for a lock.
func (e *env) waiting() int {
	e.t.Helper()
	return e.number(`SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock'`)
}

func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}
