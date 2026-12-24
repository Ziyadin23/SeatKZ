package booking_test

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

// world is a database with one club and its organizer.
type world struct {
	t         testing.TB
	ctx       context.Context
	pool      *pgxpool.Pool
	booking   *booking.Service
	organizer uuid.UUID
	club      uuid.UUID
}

func newWorld(t testing.TB) *world {
	t.Helper()
	pool := testdb.New(t)
	w := &world{t: t, ctx: context.Background(), pool: pool, booking: booking.New(pool)}
	w.organizer = w.users(1)[0]
	w.scan(`INSERT INTO clubs (name, created_by) VALUES ('Chess Club', $1) RETURNING id`, w.organizer)(&w.club)
	w.exec(`INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, w.club, w.organizer)
	return w
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// scan returns a function that reads the single row of a query.
func (w *world) scan(sql string, args ...any) func(...any) {
	w.t.Helper()
	return func(dest ...any) {
		w.t.Helper()
		if err := w.pool.QueryRow(w.ctx, sql, args...).Scan(dest...); err != nil {
			w.t.Fatalf("%s: %v", sql, err)
		}
	}
}

func (w *world) number(sql string, args ...any) int {
	w.t.Helper()
	var n int
	w.scan(sql, args...)(&n)
	return n
}

func (w *world) ids(sql string, args ...any) []uuid.UUID {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx, sql, args...)
	if err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return ids
}

// processes returns Services on one database, like several running copies of the
// program. One Service lets only one call at a time reach an event's lock, so a
// test of the lock needs enough of them to fill the pool with competitors.
func (w *world) processes() []*booking.Service {
	services := make([]*booking.Service, w.pool.Config().MaxConns)
	for i := range services {
		services[i] = booking.New(w.pool)
	}
	return services
}

// users adds n users and returns their ids.
func (w *world) users(n int) []uuid.UUID {
	w.t.Helper()
	return w.ids(`
		INSERT INTO users (telegram_id, name)
		SELECT coalesce((SELECT max(telegram_id) FROM users), 0) + i, 'Student ' || i
		  FROM generate_series(1, $1::int) i
		RETURNING id`, n)
}

// event publishes an event that starts tomorrow.
func (w *world) event(capacity int) uuid.UUID {
	w.t.Helper()
	id, err := w.booking.CreateEvent(w.ctx, booking.NewEvent{
		ClubID: w.club, CreatedBy: w.organizer, Title: "Blitz night", Location: "Room 101",
		StartsAt: time.Now().Add(24 * time.Hour), Capacity: capacity,
	})
	if err != nil {
		w.t.Fatalf("create event: %v", err)
	}
	return id
}

// begin moves an event's start into the past.
func (w *world) begin(event uuid.UUID) {
	w.t.Helper()
	w.exec(`UPDATE events SET starts_at = now() - interval '1 minute' WHERE id = $1`, event)
}

func (w *world) register(event, user uuid.UUID) booking.Registration {
	w.t.Helper()
	reg, _, err := w.booking.Register(w.ctx, event, user, booking.ChannelWeb)
	if err != nil {
		w.t.Fatalf("register: %v", err)
	}
	return reg
}

// registerAll registers the users one after another, so their order is known.
func (w *world) registerAll(event uuid.UUID, users []uuid.UUID) []booking.Registration {
	w.t.Helper()
	regs := make([]booking.Registration, len(users))
	for i, user := range users {
		regs[i] = w.register(event, user)
	}
	return regs
}

func (w *world) cancel(event, user uuid.UUID) {
	w.t.Helper()
	if err := w.booking.CancelRegistration(w.ctx, event, user); err != nil {
		w.t.Fatalf("cancel registration: %v", err)
	}
}

// view is the event as the user sees it.
func (w *world) view(event, user uuid.UUID) booking.Event {
	w.t.Helper()
	e, err := w.booking.Event(w.ctx, event, user)
	if err != nil {
		w.t.Fatalf("event: %v", err)
	}
	return e
}

// notifications counts the messages of one kind about an event.
func (w *world) notifications(event uuid.UUID, kind string) int {
	w.t.Helper()
	return w.number(`SELECT count(*) FROM notifications WHERE event_id = $1 AND kind = $2`, event, kind)
}

// checkRules verifies, from the rows, the rules of docs/PLAN.md section 3.
func (w *world) checkRules(event uuid.UUID) {
	w.t.Helper()
	var capacity, confirmedCount, waitlistCount, confirmed, waiting int
	w.scan(`
		SELECT e.capacity, e.confirmed_count, e.waitlist_count,
		       count(*) FILTER (WHERE r.status = 'confirmed'),
		       count(*) FILTER (WHERE r.status = 'waitlisted')
		  FROM events e
		  LEFT JOIN registrations r ON r.event_id = e.id
		 WHERE e.id = $1
		 GROUP BY e.id`, event)(&capacity, &confirmedCount, &waitlistCount, &confirmed, &waiting)

	if confirmed > capacity {
		w.t.Errorf("overbooked: %d confirmed, %d seats", confirmed, capacity)
	}
	if waiting > 0 && confirmed < capacity {
		w.t.Errorf("%d waiting while %d of %d seats are taken", waiting, confirmed, capacity)
	}
	if confirmed != confirmedCount || waiting != waitlistCount {
		w.t.Errorf("counters say %d confirmed and %d waiting, rows say %d and %d",
			confirmedCount, waitlistCount, confirmed, waiting)
	}
	if n := w.number(`
		SELECT count(*) FROM (
			SELECT user_id FROM registrations
			 WHERE event_id = $1 AND status <> 'cancelled'
			 GROUP BY user_id HAVING count(*) > 1) twice`, event); n > 0 {
		w.t.Errorf("%d users hold two live registrations", n)
	}
	if n := w.number(`
		SELECT count(*) FROM registrations
		 WHERE event_id = $1 AND status = 'confirmed' AND queue_number >
		       (SELECT min(queue_number) FROM registrations
		         WHERE event_id = $1 AND status = 'waitlisted')`, event); n > 0 {
		w.t.Errorf("%d people with a seat queued after someone still waiting", n)
	}
}

// waitForBlocked waits until n statements in this database are waiting for a lock.
func (w *world) waitForBlocked(n int) {
	w.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		blocked := w.number(`
			SELECT count(*) FROM pg_stat_activity
			 WHERE datname = current_database() AND wait_event_type = 'Lock'`)
		if blocked >= n {
			return
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("%d statements are waiting for a lock, expected %d", blocked, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// hold locks the rows that a SELECT ... FOR UPDATE finds, until release is called.
func (w *world) hold(sql string, args ...any) (release func()) {
	w.t.Helper()
	tx, err := w.pool.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = tx.Rollback(w.ctx) })
	if _, err := tx.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return func() {
		w.t.Helper()
		if err := tx.Rollback(w.ctx); err != nil {
			w.t.Fatal(err)
		}
	}
}

// wiretapped is a Service that shows send everything it is about to say to the
// database. Once send returns true, that connection hears nothing more: the network
// failing at that moment. What was said still arrives and runs.
func (w *world) wiretapped(send func(p []byte) (deaf bool)) *booking.Service {
	w.t.Helper()
	config := w.pool.Config() // a copy
	// A statement and the request to run it then travel together.
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	config.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &tappedConn{Conn: conn, send: send}, nil
	}
	pool, err := pgxpool.NewWithConfig(w.ctx, config)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(pool.Close)
	return booking.New(pool)
}

type tappedConn struct {
	net.Conn
	send func([]byte) bool
	deaf atomic.Bool
}

func (c *tappedConn) Write(p []byte) (int, error) {
	if c.send(p) {
		c.deaf.Store(true)
	}
	return c.Conn.Write(p)
}

func (c *tappedConn) Read(p []byte) (int, error) {
	for {
		// Once deaf, only an error, such as the deadline pgx sets, gets through.
		n, err := c.Conn.Read(p)
		if err != nil || !c.deaf.Load() {
			return n, err
		}
	}
}

// pauseOn makes every statement that fires the trigger wait until release is
// called, so that a test can do something in the middle of another's work.
func (w *world) pauseOn(trigger, when string) (release func()) {
	w.t.Helper()
	release = w.hold(`SELECT pg_advisory_xact_lock(1)`)
	w.exec(`CREATE FUNCTION pause() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF ` + when + ` THEN PERFORM pg_advisory_xact_lock(1); END IF;
			RETURN NEW;
		END $$`)
	w.exec(`CREATE TRIGGER pause ` + trigger + ` EXECUTE FUNCTION pause()`)
	return release
}

// frontToBack is a Service whose database reads tables as the rows happen to lie,
// never through an index. An order that no ORDER BY asks for then shows.
func (w *world) frontToBack() *booking.Service {
	w.t.Helper()
	config := w.pool.Config() // a copy
	for _, scan := range []string{"enable_indexscan", "enable_indexonlyscan", "enable_bitmapscan"} {
		config.ConnConfig.RuntimeParams[scan] = "off"
	}
	pool, err := pgxpool.NewWithConfig(w.ctx, config)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(pool.Close)
	return booking.New(pool)
}

// constraintName is the constraint that made PostgreSQL refuse, or "".
func constraintName(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}
