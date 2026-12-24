// The whole program, website and bot, on a database of its own and with a fake
// Telegram.
package main

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"regexp"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

const token = "424242:AAvery-Secret_token0123456789"

// The website must not depend on Telegram.
func TestTheWebsiteServesWhateverTelegramDoes(t *testing.T) {
	// telegramThat answers every call like this.
	telegramThat := func(reply telegramtest.Reply) string {
		fake := telegramtest.NewServer()
		t.Cleanup(fake.Close)
		fake.AnswerFunc(func(telegramtest.Call) *telegramtest.Reply { return &reply })
		return fake.URL
	}
	refusing := telegramThat(telegramtest.Reply{Status: http.StatusUnauthorized})
	silent := telegramThat(telegramtest.Reply{Delay: time.Hour})

	for name, c := range map[string]struct {
		settings map[string]string
		bot      bool
		logged   string // what the log says is wrong
	}{
		"without a token":                    {map[string]string{"TELEGRAM_BOT_TOKEN": ""}, false, ""},
		"with Telegram unreachable":          {map[string]string{"TELEGRAM_API_URL": closedPort(t)}, true, "connection refused"},
		"with Telegram not answering":        {map[string]string{"TELEGRAM_API_URL": silent}, true, ""},
		"with a token that Telegram refuses": {map[string]string{"TELEGRAM_API_URL": refusing}, true, "unauthorized"},
	} {
		t.Run(name, func(t *testing.T) {
			p := start(t, c.settings)
			first, _, _ := strings.Cut(p.logs.String(), "\n")
			if want := fmt.Sprintf("bot=%t", c.bot); !strings.Contains(first, want) {
				t.Errorf("the first line does not say %s: %s", want, first)
			}
			if c.logged != "" {
				eventually(t, "the log to say what is wrong", func() bool {
					logs := p.logs.String()
					return strings.Contains(logs, "error get updates") && strings.Contains(logs, c.logged)
				})
			}
			for _, path := range []string{"/readyz", "/api/v1/events"} {
				if status, _ := p.request("GET", path, "", nil); status != http.StatusOK {
					t.Errorf("%s: status %d", path, status)
				}
			}
			p.stop()
			p.awaitStop()
			if n := len(p.telegram.Calls()); !c.bot && n != 0 {
				t.Errorf("%d calls to Telegram without a token", n)
			}
		})
	}
}

// One line for an event, wherever the student presses. With a line each, the
// first in the bot would be served between the first two on the website.
func TestOneLineForTheWebsiteAndTheBot(t *testing.T) {
	p := start(t, nil)
	event := p.event(10)
	release := p.lock(event)

	var pressed []string
	var website sync.WaitGroup
	for i := range 3 {
		name := fmt.Sprintf("Web %d", i+1)
		student := p.login(name)
		website.Go(func() {
			if status := p.register(student, event); status != http.StatusCreated {
				t.Errorf("%s: status %d", name, status)
			}
		})
		pressed = append(pressed, name)
		p.waitForLine(len(pressed))
	}
	for i := range 3 {
		student := models.User{ID: int64(100 + i), FirstName: fmt.Sprintf("Bot %d", i+1)}
		p.press(student, event)
		pressed = append(pressed, student.FirstName)
		p.waitForLine(len(pressed))
	}
	release()
	website.Wait()
	eventually(t, "every press to take effect", func() bool {
		return p.number(`SELECT count(*) FROM registrations`) == len(pressed)
	})

	rows, err := p.pool.Query(context.Background(),
		`SELECT u.name FROM registrations r JOIN users u ON u.id = r.user_id ORDER BY r.queue_number`)
	if err != nil {
		t.Fatal(err)
	}
	served, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(served, pressed) {
		t.Errorf("served in the order %q, pressed in the order %q", served, pressed)
	}
}

// A press that is in the line when the program is told to stop is still decided
// and answered.
func TestStoppingWaitsForAPressInTheLine(t *testing.T) {
	p := start(t, nil)
	event := p.event(10)
	release := p.lock(event)
	dana := models.User{ID: 100, FirstName: "Dana"}
	p.press(dana, event)
	p.waitForLine(1)

	p.stop()
	// Only the bot has work left, so a program that didn't wait for it would be
	// gone by now.
	select {
	case <-p.stopped:
		t.Fatal("the program ended with a press in the line")
	case <-time.After(time.Second):
	}
	release()
	p.awaitStop()

	var seat, ticket bool
	for _, call := range p.telegram.Calls("editMessageText", "sendPhoto") {
		seat = seat || call.ChatID == dana.ID && strings.Contains(call.Text, "You have a seat")
		ticket = ticket || call.ChatID == dana.ID && call.Method == "sendPhoto"
	}
	if !seat || !ticket {
		t.Errorf("Dana heard of the seat: %t, got the ticket: %t; log:\n%s", seat, ticket, p.logs)
	}
}

// Neither half goes on taking work while the other finishes.
func TestStoppingClosesTheWebsiteAndTheBotTogether(t *testing.T) {
	p := start(t, nil)
	event := p.event(10)
	release := p.lock(event)
	student := p.login("Aru")
	status := make(chan int, 1)
	go func() { status <- p.register(student, event) }()
	p.waitForLine(1)

	p.stop()
	eventually(t, "the website to take nobody new", func() bool {
		conn, err := net.Dial("tcp", p.addr)
		if err == nil {
			_ = conn.Close()
		}
		return err != nil
	})
	// The website's request still holds the server up. The bot has stopped taking
	// presses all the same.
	p.press(models.User{ID: 101, FirstName: "Late"}, event)
	time.Sleep(time.Second)
	release()
	p.awaitStop()

	if got := <-status; got != http.StatusCreated {
		t.Errorf("the request that was running got status %d", got)
	}
	if n := p.number(`SELECT count(*) FROM users WHERE name = 'Late'`); n != 0 {
		t.Error("the bot took a press after the stop")
	}
}

// program is a running api.
type program struct {
	t        *testing.T
	addr     string
	pool     *pgxpool.Pool // the test's own, on the program's database
	telegram *telegramtest.Server
	logs     *logBuffer
	// stop does what SIGTERM does. stopped is closed once the program has ended.
	stop    context.CancelFunc
	stopped chan struct{}
}

// start runs the program with the settings of a development machine, a bot's
// token, and these beside them.
func start(t *testing.T, settings map[string]string) *program {
	t.Helper()
	p := &program{
		t: t, pool: testdb.New(t), telegram: telegramtest.NewServer(), logs: &logBuffer{},
		stopped: make(chan struct{}),
	}
	t.Cleanup(p.telegram.Close)

	// Every setting the program reads, so that none comes from the machine the
	// test runs on. An empty one means the default.
	env := map[string]string{
		"APP_ENV": "", "API_ADDR": "127.0.0.1:0", "PUBLIC_URL": "", "DATABASE_URL": p.pool.Config().ConnString(),
		"DATABASE_MAX_CONNS": "", "DEV_LOGIN": "true", "TIMEZONE": "", "LOG_LEVEL": "",
		"TELEGRAM_BOT_USERNAME": "", "TELEGRAM_CLIENT_ID": "", "TELEGRAM_CLIENT_SECRET": "",
		"TELEGRAM_OIDC_ISSUER": "", "TELEGRAM_BOT_TOKEN": token, "TELEGRAM_API_URL": p.telegram.URL,
		// Nothing listens there, and no test here has a message to hand over.
		"NOTIFIER_ADDR": "127.0.0.1:1",
	}
	maps.Copy(env, settings)
	for name, value := range env {
		t.Setenv(name, value)
	}

	ctx, cancel := context.WithCancel(context.Background())
	p.stop = cancel
	var err error
	go func() {
		defer close(p.stopped)
		err = run(ctx, p.logs)
	}()
	t.Cleanup(func() {
		cancel()
		p.awaitStop()
		if err != nil {
			t.Errorf("run: %v", err)
		}
		if strings.Contains(p.logs.String(), "AAvery") {
			t.Errorf("the log shows the token:\n%s", p.logs)
		}
	})

	listening := regexp.MustCompile(`msg=listening addr=(\S+)`)
	eventually(t, "the program to listen", func() bool {
		m := listening.FindStringSubmatch(p.logs.String())
		if m != nil {
			p.addr = m[1]
		}
		return m != nil
	})
	return p
}

func (p *program) awaitStop() {
	p.t.Helper()
	select {
	case <-p.stopped:
	case <-time.After(40 * time.Second):
		p.t.Fatal("the program did not stop")
	}
}

// request is one request of the website. It may be made from any goroutine.
func (p *program) request(method, path, body string, cookie *http.Cookie) (int, []*http.Cookie) {
	req, err := http.NewRequest(method, "http://"+p.addr+path, strings.NewReader(body))
	if err != nil {
		p.t.Error(err)
		return 0, nil
	}
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Error(err)
		return 0, nil
	}
	_ = res.Body.Close()
	return res.StatusCode, res.Cookies()
}

// login gives the session cookie of a student on the website.
func (p *program) login(name string) *http.Cookie {
	p.t.Helper()
	status, cookies := p.request("POST", "/api/v1/auth/dev-login", `{"name":"`+name+`"}`, nil)
	if status != http.StatusOK || len(cookies) != 1 {
		p.t.Fatalf("log in: status %d, %d cookies", status, len(cookies))
	}
	return cookies[0]
}

// register presses Register on the website.
func (p *program) register(student *http.Cookie, event uuid.UUID) int {
	status, _ := p.request("POST", "/api/v1/events/"+event.String()+"/registration", "", student)
	return status
}

// press presses Register in the bot.
func (p *program) press(student models.User, event uuid.UUID) {
	p.t.Helper()
	data, err := telegram.ButtonData(telegram.ActionRegister, event.String())
	if err != nil {
		p.t.Fatal(err)
	}
	p.telegram.InjectCallback(student, 500, data)
}

// event publishes an event that starts tomorrow.
func (p *program) event(capacity int) uuid.UUID {
	p.t.Helper()
	ctx := context.Background()
	organizer, err := accounts.New(p.pool).UpsertDevUser(ctx, "Organizer")
	if err != nil {
		p.t.Fatal(err)
	}
	club, err := clubs.New(p.pool).Create(ctx, organizer.ID, "Chess Club")
	if err != nil {
		p.t.Fatal(err)
	}
	id, err := booking.New(p.pool).CreateEvent(ctx, booking.NewEvent{
		ClubID: club.ID, CreatedBy: organizer.ID, Title: "Blitz night", Location: "Room 101",
		StartsAt: time.Now().Add(24 * time.Hour), Capacity: capacity,
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return id
}

// lock holds the event's row, as a change in progress would, until release.
func (p *program) lock(event uuid.UUID) (release func()) {
	p.t.Helper()
	ctx := context.Background()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	release = sync.OnceFunc(func() { _ = tx.Rollback(ctx) })
	p.t.Cleanup(release)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, event); err != nil {
		p.t.Fatal(err)
	}
	return release
}

func (p *program) number(sql string) int {
	p.t.Helper()
	var n int
	if err := p.pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		p.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// waitForLine waits until n registrations are in line: the one that waits for the
// event's row in PostgreSQL, and those that wait behind it for their turn. Only
// the goroutines' stacks show the latter.
func (p *program) waitForLine(n int) {
	p.t.Helper()
	eventually(p.t, fmt.Sprintf("%d to be in line", n), func() bool {
		var stacks bytes.Buffer
		if err := pprof.Lookup("goroutine").WriteTo(&stacks, 2); err != nil {
			p.t.Fatal(err)
		}
		waiting := p.number(`SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`)
		for _, stack := range strings.Split(stacks.String(), "\n\n") {
			state, calls, _ := strings.Cut(stack, "\n")
			if strings.Contains(state, "[select") && strings.Contains(calls, "booking.(*Service).waitTurn(") {
				waiting++
			}
		}
		return waiting == n
	})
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

// closedPort is the address of a server that is not there.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	return "http://" + l.Addr().String()
}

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
