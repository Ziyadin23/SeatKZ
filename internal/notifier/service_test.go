package notifier

import (
	"context"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
)

type service struct {
	client notifierv1.NotifierServiceClient
	health healthpb.HealthClient
	// stop does what SIGTERM does, and returns once Run has.
	stop func()
}

// run starts the whole service on a free port.
func (e *env) run() service {
	e.t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		e.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, lis, e.cfg) }()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				e.t.Errorf("Run: %v", err)
			}
		case <-time.After(15 * time.Second):
			e.t.Error("Run did not return")
		}
	})
	e.t.Cleanup(stop)

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close() })
	return service{notifierv1.NewNotifierServiceClient(conn), healthpb.NewHealthClient(conn), stop}
}

func send(t *testing.T, s service, req *notifierv1.SendRequest) (*notifierv1.SendResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.client.Send(ctx, req)
}

func (s service) status(t *testing.T, name string) healthpb.HealthCheckResponse_ServingStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := s.health.Check(ctx, &healthpb.HealthCheckRequest{Service: name})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Status
}

func TestSameIDAtOnceIsOneMessage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.run()

	var (
		wg         sync.WaitGroup
		mu         sync.Mutex
		duplicates int
	)
	for range 20 {
		wg.Go(func() {
			resp, err := send(t, s, promoted("a", 1))
			if err != nil {
				t.Error(err)
				return
			}
			if resp.Duplicate {
				mu.Lock()
				duplicates++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	e.waitState("a", asynq.TaskStateCompleted)
	e.waitIdle()
	if duplicates != 19 {
		t.Errorf("%d of 20 were duplicates, want 19", duplicates)
	}
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d messages sent, want 1", n)
	}
	resp, err := send(t, s, promoted("a", 1))
	if err != nil || !resp.Duplicate {
		t.Errorf("one more time: %v, %v", resp, err)
	}
}

func TestInvalidRequestsAreRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.run()

	cases := map[string]struct {
		edit    func(*notifierv1.SendRequest)
		message string
	}{
		"no id":         {func(r *notifierv1.SendRequest) { r.Id = "" }, "id is missing"},
		"blank id":      {func(r *notifierv1.SendRequest) { r.Id = "  " }, "id is missing"},
		"no chat":       {func(r *notifierv1.SendRequest) { r.ChatId = 0 }, "chat_id must be positive"},
		"negative chat": {func(r *notifierv1.SendRequest) { r.ChatId = -5 }, "chat_id must be positive"},
		"no expiry":     {func(r *notifierv1.SendRequest) { r.ExpiresAt = nil }, "expires_at is missing"},
		"bad expiry": {func(r *notifierv1.SendRequest) { r.ExpiresAt = &timestamppb.Timestamp{Nanos: -1} },
			"expires_at is not a valid time"},
		"no message": {func(r *notifierv1.SendRequest) { r.Message = nil }, "message is missing"},
		"no event":   {func(r *notifierv1.SendRequest) { r.Event = nil }, "event is missing"},
		"no title":   {func(r *notifierv1.SendRequest) { r.Event.Title = "" }, "event.title is missing"},
		"no start": {func(r *notifierv1.SendRequest) { r.Event.StartsAt = nil },
			"event.starts_at is missing or not a valid time"},
		"no ticket": {func(r *notifierv1.SendRequest) {
			r.Message = &notifierv1.SendRequest_SeatPromoted{SeatPromoted: &notifierv1.SeatPromoted{}}
		}, "ticket_code is missing"},
		"huge ticket": {func(r *notifierv1.SendRequest) {
			r.Message = &notifierv1.SendRequest_EventReminder{
				EventReminder: &notifierv1.EventReminder{TicketCode: strings.Repeat("x", 257)}}
		}, "ticket_code is too long"},
		"bad event id": {func(r *notifierv1.SendRequest) { r.Event.Id = "7" }, "event.id must be a UUID"},
	}
	for name, c := range cases {
		req := promoted(name, 1)
		c.edit(req)
		_, err := send(t, s, req)
		if got := status.Convert(err); got.Code() != codes.InvalidArgument || got.Message() != c.message {
			t.Errorf("%s: %v %q, want InvalidArgument %q", name, got.Code(), got.Message(), c.message)
		}
	}
	// Messages without a ticket need no event id, having no button.
	req := cancelled("ok", 1)
	req.Event.Id = ""
	if _, err := send(t, s, req); err != nil {
		t.Errorf("event_cancelled without an event id: %v", err)
	}
	e.waitState("ok", asynq.TaskStateCompleted)
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d messages sent, want only the valid one", n)
	}
}

func TestRedisUnreachable(t *testing.T) {
	t.Parallel()
	// Accepts connections and never answers, like a frozen server.
	hung, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var accepted []net.Conn
	go func() {
		for {
			conn, err := hung.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			accepted = append(accepted, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = hung.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range accepted {
			_ = c.Close()
		}
	})

	for name, addr := range map[string]string{"refused": closedAddr(t), "hung": hung.Addr().String()} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.cfg.RedisAddr = addr
			s := e.run()

			began := time.Now()
			_, err := send(t, s, promoted("a", 1))
			if code := status.Code(err); code != codes.Unavailable {
				t.Errorf("%v (%v), want Unavailable", code, err)
			}
			if took := time.Since(began); took > 4*time.Second {
				t.Errorf("took %v", took)
			}
			if got := s.status(t, ""); got != healthpb.HealthCheckResponse_NOT_SERVING {
				t.Errorf("health %v", got)
			}
		})
	}
}

// relay forwards to Redis and can be cut, to lose and regain the connection.
type relay struct {
	lis   net.Listener
	mu    sync.Mutex
	down  bool
	conns []net.Conn
}

func newRelay(t *testing.T) *relay {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{lis: lis}
	go func() {
		for {
			in, err := lis.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", redisAddr())
			r.mu.Lock()
			if r.down || err != nil {
				_ = in.Close()
				if err == nil {
					_ = out.Close()
				}
				r.mu.Unlock()
				continue
			}
			r.conns = append(r.conns, in, out)
			r.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
		}
	}()
	t.Cleanup(func() {
		_ = lis.Close()
		r.set(true)
	})
	return r
}

func (r *relay) set(down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.down = down
	if down {
		for _, c := range r.conns {
			_ = c.Close()
		}
		r.conns = nil
	}
}

func TestHealthFollowsRedis(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	redisLink := newRelay(t)
	e.cfg.RedisAddr = redisLink.lis.Addr().String()
	s := e.run()

	serviceName := notifierv1.NotifierService_ServiceDesc.ServiceName
	both := func(want healthpb.HealthCheckResponse_ServingStatus) func() bool {
		return func() bool { return s.status(t, "") == want && s.status(t, serviceName) == want }
	}
	// Right from the first answer.
	if !both(healthpb.HealthCheckResponse_SERVING)() {
		t.Error("not serving although Redis is there")
	}

	redisLink.set(true)
	eventually(t, "NOT_SERVING", both(healthpb.HealthCheckResponse_NOT_SERVING))
	if _, err := send(t, s, promoted("a", 1)); status.Code(err) != codes.Unavailable {
		t.Errorf("Send without Redis: %v", err)
	}

	redisLink.set(false)
	eventually(t, "SERVING again", both(healthpb.HealthCheckResponse_SERVING))
	if _, err := send(t, s, promoted("b", 1)); err != nil {
		t.Fatal(err)
	}
	e.waitState("b", asynq.TaskStateCompleted)
}

func TestStopFinishesTheMessageBeingSent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.fake.AnswerFunc(func(telegramtest.Call) *telegramtest.Reply {
		return &telegramtest.Reply{Delay: 500 * time.Millisecond}
	})
	s := e.run()

	// A health watch stays open for ever; stopping must not wait for it.
	watch, err := s.health.Watch(context.Background(), &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := watch.Recv(); err != nil {
		t.Fatal(err)
	}

	const n = 40
	for i := range n {
		if _, err := send(t, s, changed(string(rune('A'+i)), int64(i+1))); err != nil {
			t.Fatal(err)
		}
	}
	e.fake.Await(10*time.Second, 1, "sendMessage")
	s.stop()

	info := e.info()
	sent := len(e.calls())
	if info.Active != 0 || info.Completed != sent || sent == 0 || sent == n {
		t.Errorf("%d calls, %d completed, %d active", sent, info.Completed, info.Active)
	}
	if info.Completed+info.Pending+info.Retry != n {
		t.Errorf("messages lost: %d completed, %d pending, %d handed back", info.Completed, info.Pending, info.Retry)
	}
	if _, err := send(t, s, changed("late", 99)); status.Code(err) != codes.Unavailable {
		t.Errorf("Send after stop: %v", err)
	}
}
