package outbox

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

// fakeNotifier is a real gRPC server that only remembers what it was given.
type fakeNotifier struct {
	notifierv1.UnimplementedNotifierServiceServer

	// respond, if set, decides about each call. An error refuses it.
	respond func(context.Context, *notifierv1.SendRequest) error

	mu       sync.Mutex
	attempts []string // ids, in the order they arrived
	accepted []*notifierv1.SendRequest
}

func (f *fakeNotifier) Send(ctx context.Context, req *notifierv1.SendRequest) (*notifierv1.SendResponse, error) {
	f.mu.Lock()
	f.attempts = append(f.attempts, req.GetId())
	respond := f.respond
	f.mu.Unlock()
	if respond != nil {
		if err := respond(ctx, req); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accepted = append(f.accepted, req)
	return &notifierv1.SendResponse{}, nil
}

func (f *fakeNotifier) set(respond func(context.Context, *notifierv1.SendRequest) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.respond = respond
}

func (f *fakeNotifier) got() []*notifierv1.SendRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.accepted)
}

func (f *fakeNotifier) tried() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.attempts)
}

// byID returns the accepted messages, failing the test if one arrived twice.
func (f *fakeNotifier) byID(t *testing.T) map[string]*notifierv1.SendRequest {
	t.Helper()
	out := map[string]*notifierv1.SendRequest{}
	for _, req := range f.got() {
		if out[req.GetId()] != nil {
			t.Errorf("message %s was delivered twice", req.GetId())
		}
		out[req.GetId()] = req
	}
	return out
}

// serve starts the fake on addr and returns the address it listens on.
func (f *fakeNotifier) serve(t *testing.T, addr string) string {
	t.Helper()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	notifierv1.RegisterNotifierServiceServer(server, f)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return listener.Addr().String()
}

func client(t *testing.T, addr string) notifierv1.NotifierServiceClient {
	t.Helper()
	conn, err := Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return notifierv1.NewNotifierServiceClient(conn)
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

// env is a database of its own, a fake notifier and an Outbox between them.
type env struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	logs      *logBuffer
	notifier  *fakeNotifier
	box       *Outbox
	organizer uuid.UUID
	club      uuid.UUID
	people    int64
	tickets   []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, ctx: context.Background(), pool: testdb.New(t), logs: &logBuffer{}, notifier: &fakeNotifier{}}
	log := slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.box = New(e.pool, client(t, e.notifier.serve(t, "127.0.0.1:0")), log)
	e.organizer = e.user(e.nextTelegramID())
	e.scan(`INSERT INTO clubs (name, created_by) VALUES ('Chess Club', $1) RETURNING id`, e.organizer)(&e.club)
	// Whatever a test does, a ticket code must never reach the log.
	t.Cleanup(func() {
		for _, ticket := range e.tickets {
			if strings.Contains(e.logs.String(), ticket) {
				t.Errorf("the log contains the ticket code %s", ticket)
			}
		}
	})
	return e
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) scan(sql string, args ...any) func(...any) {
	e.t.Helper()
	return func(dest ...any) {
		e.t.Helper()
		if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(dest...); err != nil {
			e.t.Fatalf("%s: %v", sql, err)
		}
	}
}

func (e *env) number(sql string, args ...any) int {
	e.t.Helper()
	var n int
	e.scan(sql, args...)(&n)
	return n
}

func (e *env) nextTelegramID() int64 {
	e.people++
	return 1000 + e.people
}

func (e *env) user(telegramID int64) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	e.scan(`INSERT INTO users (telegram_id, name) VALUES ($1, 'Student') RETURNING id`, telegramID)(&id)
	return id
}

// event inserts an event that starts after the given time from now.
func (e *env) event(startsIn time.Duration) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	e.scan(`INSERT INTO events (club_id, title, location, starts_at, capacity, created_by)
		VALUES ($1, 'Blitz night', 'Room 101', now() + $2::interval, 100, $3) RETURNING id`,
		e.club, startsIn, e.organizer)(&id)
	return id
}

type seat struct {
	id, event, user uuid.UUID
	telegramID      int64
	ticket          string
}

// register inserts a registration of a new student, confirmed two days ago if its
// status is confirmed.
func (e *env) register(event uuid.UUID, status string) seat {
	e.t.Helper()
	return e.registerAs(event, status, e.nextTelegramID())
}

func (e *env) registerAs(event uuid.UUID, status string, telegramID int64) seat {
	e.t.Helper()
	s := seat{event: event, telegramID: telegramID, user: e.user(telegramID)}
	e.scan(`INSERT INTO registrations (event_id, user_id, status, channel, confirmed_at, cancelled_at)
		VALUES ($1, $2, $3, 'web',
		        CASE WHEN $3::text = 'confirmed' THEN now() - interval '2 days' END,
		        CASE WHEN $3::text = 'cancelled' THEN now() END)
		RETURNING id, ticket_code::text`, event, s.user, status)(&s.id, &s.ticket)
	e.tickets = append(e.tickets, s.ticket)
	return s
}

// notify inserts a notification about the seat and returns its id.
func (e *env) notify(kind string, s seat) string {
	e.t.Helper()
	var id string
	e.scan(`INSERT INTO notifications (kind, user_id, event_id, registration_id, dedupe_key)
		SELECT $1, $2, e.id, r.id,
		       CASE $1::text WHEN 'event_reminder' THEN `+reminderKey+` ELSE gen_random_uuid()::text END
		  FROM registrations r JOIN events e ON e.id = r.event_id
		 WHERE r.id = $3
		RETURNING id::text`, kind, s.user, s.id)(&id)
	return id
}

type row struct {
	outcome, lastError string // outcome is "" while unfinished
	attempts           int
	// How long until the next attempt.
	wait time.Duration
}

func (e *env) row(id string) row {
	e.t.Helper()
	var r row
	var seconds float64
	var finished bool
	e.scan(`SELECT coalesce(outcome, ''), coalesce(last_error, ''), attempts,
		extract(epoch FROM next_attempt_at - clock_timestamp()), finished_at IS NOT NULL
		FROM notifications WHERE id = $1`, id)(&r.outcome, &r.lastError, &r.attempts, &seconds, &finished)
	if finished != (r.outcome != "") {
		e.t.Errorf("row %s: finished %v with outcome %q", id, finished, r.outcome)
	}
	r.wait = time.Duration(seconds * float64(time.Second))
	return r
}

// relay runs one batch.
func (e *env) relay() (more bool) {
	e.t.Helper()
	more, err := e.box.relay(e.ctx)
	if err != nil {
		e.t.Fatalf("relay: %v", err)
	}
	return more
}

func (e *env) remind() {
	e.t.Helper()
	if _, err := e.box.remind(e.ctx); err != nil {
		e.t.Fatalf("remind: %v", err)
	}
}

// run starts an Outbox and returns a function that stops it and waits for it. The
// test's end stops it as well.
func run(t *testing.T, box *Outbox) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		box.Run(ctx)
		close(done)
	}()
	stop = sync.OnceFunc(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("the outbox didn't stop")
		}
	})
	t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// freeAddress is an address where nothing listens, for now.
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}
