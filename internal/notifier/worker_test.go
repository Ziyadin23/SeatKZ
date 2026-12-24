package notifier

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Ziyadin23/SeatKZ/internal/telegram"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
)

var (
	always500 = func(telegramtest.Call) *telegramtest.Reply { return &telegramtest.Reply{Status: 500} }
	status500 = telegramtest.Reply{Status: 500}
)

func TestRepeatedIDWhileWaitingAndAfterDelivery(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	// Pending: nothing is taking messages yet.
	if e.add(promoted("a", 1)) {
		t.Error("the first message was reported as a duplicate")
	}
	if !e.add(promoted("a", 1)) {
		t.Error("a repeat of a pending message was accepted")
	}

	e.start()
	e.waitState("a", asynq.TaskStateCompleted)
	if !e.add(promoted("a", 1)) {
		t.Error("a repeat of a delivered message was accepted")
	}
	e.waitIdle()
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d messages sent, want 1", n)
	}
	// The id is remembered for three days.
	kept := e.task("a")
	if kept.Retention != 72*time.Hour {
		t.Errorf("retention %v, want 72h", kept.Retention)
	}
}

func TestRepeatedIDWhileRetrying(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.cfg.RetryBase, e.cfg.RetryMax = time.Hour, time.Hour
	e.fake.AnswerFunc(always500)
	e.start()

	e.add(promoted("a", 1))
	e.waitState("a", asynq.TaskStateRetry)
	if !e.add(promoted("a", 1)) {
		t.Error("a repeat of a message waiting for a retry was accepted")
	}
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d attempts, want 1: the retry is an hour away", n)
	}
}

func TestBlockedOrBadChatIsFinal(t *testing.T) {
	t.Parallel()
	for _, status := range []int{400, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			e := newEnv(t)
			e.fake.Answer("sendPhoto", telegramtest.Reply{Status: status})
			e.start()

			e.add(promoted("a", 1))
			e.waitState("a", asynq.TaskStateArchived)
			if !e.add(promoted("a", 1)) {
				t.Error("a repeat of a message given up on was accepted")
			}
			e.waitIdle()
			if n := len(e.calls()); n != 1 {
				t.Errorf("%d attempts, want 1", n)
			}
			if got := e.logs.outcomes(t, "a"); !slices.Equal(got, []string{"failed"}) {
				t.Errorf("outcomes %v", got)
			}
		})
	}
}

func TestServerErrorsAreRetried(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.fake.Answer("sendPhoto", status500, telegramtest.Reply{Status: 502, Body: "<html>Bad Gateway</html>"})
	e.start()

	e.add(promoted("a", 1))
	e.waitState("a", asynq.TaskStateCompleted)
	calls := e.calls()
	if len(calls) != 3 || calls[2].Status != 200 {
		t.Fatalf("%d attempts, want 3 with the last one successful", len(calls))
	}
	lines := e.logs.lines(t, "a")
	last := lines[len(lines)-1]
	if last["outcome"] != "sent" || last["attempt"] != float64(3) || last["kind"] != "seat_promoted" {
		t.Errorf("last log record: %v", last)
	}
	if _, ok := last["duration"]; !ok {
		t.Error("no duration logged")
	}
}

// Only expiry ends the retries of a failure that may pass, however long an
// outage lasts.
func TestSurvivesManyFailures(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const failures = 40 // far more than a dozen, and than asynq's own limit of 25
	e.fake.Answer("sendPhoto", slices.Repeat([]telegramtest.Reply{status500}, failures)...)
	e.start()

	e.add(promoted("a", 1))
	e.waitState("a", asynq.TaskStateCompleted)
	calls := e.calls()
	if len(calls) != failures+1 || calls[failures].Status != 200 {
		t.Fatalf("%d attempts, want %d with the last one successful", len(calls), failures+1)
	}
	lines := e.logs.lines(t, "a")
	if last := lines[len(lines)-1]; last["outcome"] != "sent" || last["attempt"] != float64(failures+1) {
		t.Errorf("last log record: %v", last)
	}
}

func TestStopsRetryingOnceExpired(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.fake.AnswerFunc(always500)
	e.start()

	req := promoted("a", 1)
	expiresAt := time.Now().Add(time.Second)
	req.ExpiresAt = timestamppb.New(expiresAt)
	e.add(req)
	e.waitState("a", asynq.TaskStateCompleted)
	e.waitIdle()

	calls := e.calls()
	if len(calls) < 2 {
		t.Fatalf("%d attempts, want retries until it expired", len(calls))
	}
	// An attempt started just in time arrives after, and on a busy computer well after.
	if late := calls[len(calls)-1].At.Sub(expiresAt); late > 2*time.Second {
		t.Errorf("still trying %v after it expired", late)
	}
	got := e.logs.outcomes(t, "a")
	if got[len(got)-1] != "expired" || len(got) != len(calls)+1 {
		t.Errorf("%d attempts, outcomes %v", len(calls), got)
	}
}

func TestEveryoneWaitsAfterTooManyRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.fake.Answer("sendPhoto", telegramtest.Reply{Status: 429, RetryAfter: 1})
	e.start()

	e.add(promoted("first", 1))
	if _, ok := e.fake.Await(10*time.Second, 1, "sendPhoto"); !ok {
		t.Fatal("nothing sent")
	}
	// The refusal has to reach the worker before the others are queued.
	eventually(t, "the refusal to be handled", func() bool { return len(e.logs.outcomes(t, "first")) == 1 })
	e.add(promoted("second", 2))
	e.add(changed("third", 3))

	calls, ok := e.fake.Await(10*time.Second, 4, "sendMessage", "sendPhoto")
	if !ok {
		t.Fatalf("%d calls, want 4", len(calls))
	}
	refused := calls[0].At
	for _, c := range calls[1:] {
		if wait := c.At.Sub(refused); wait < time.Second {
			t.Errorf("chat %d was tried %v after a 429 that asked for 1s", c.ChatID, wait)
		}
	}
	e.waitIdle()
	if n := len(e.fake.Sent()); n != 3 {
		t.Errorf("%d delivered, want 3", n)
	}
}

func TestExpiredIsNeverSent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.start()

	req := promoted("a", 1)
	req.ExpiresAt = timestamppb.New(time.Now().Add(-time.Second))
	e.add(req)
	e.waitState("a", asynq.TaskStateCompleted)
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d messages sent", n)
	}
	if got := e.logs.outcomes(t, "a"); !slices.Equal(got, []string{"expired"}) {
		t.Errorf("outcomes %v", got)
	}
	if !e.add(req) {
		t.Error("a repeat of an expired message was accepted")
	}
}

func TestExpiresWhileWaitingForARetry(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.cfg.RetryBase, e.cfg.RetryMax = 2*time.Second, 2*time.Second
	e.fake.Answer("sendPhoto", status500)
	e.start()

	req := promoted("a", 1)
	req.ExpiresAt = timestamppb.New(time.Now().Add(time.Second))
	e.add(req)
	e.waitState("a", asynq.TaskStateCompleted)
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d attempts, want only the one before it expired", n)
	}
	if got := e.logs.outcomes(t, "a"); !slices.Equal(got, []string{"retry", "expired"}) {
		t.Errorf("outcomes %v", got)
	}
}

func TestExpiresWhileTelegramAsksToWait(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.fake.Answer("sendPhoto", telegramtest.Reply{Status: 429, RetryAfter: 30})
	e.start()

	e.add(promoted("first", 1))
	eventually(t, "the refusal to be handled", func() bool { return len(e.logs.outcomes(t, "first")) == 1 })

	req := promoted("second", 2)
	req.ExpiresAt = timestamppb.New(time.Now().Add(300 * time.Millisecond))
	e.add(req)
	// It is dropped when it expires, not when the pause ends.
	e.waitState("second", asynq.TaskStateCompleted)
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d calls, want only the refused one", n)
	}
	if got := e.logs.outcomes(t, "second"); !slices.Equal(got, []string{"expired"}) {
		t.Errorf("outcomes %v", got)
	}
}

func TestRateLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const n = 60
	for i := range n {
		e.add(changed(fmt.Sprint(i), int64(i+1)))
	}
	// Counted from here and not from the first arrival, which a busy computer can hold up.
	began := time.Now()
	e.start()
	calls, ok := e.fake.Await(20*time.Second, n, "sendMessage")
	if !ok {
		t.Fatalf("%d sent, want %d", len(calls), n)
	}
	// n messages have n-1 gaps of 1/25 s.
	least := (n - 1) * time.Second / messagesPerSecond
	if took := calls[n-1].At.Sub(began); took < least {
		t.Errorf("%d messages in %v, the limit of %d a second needs %v", n, took, messagesPerSecond, least)
	}
}

func TestRestartLosesAndRepeatsNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// Slow answers, so that the first worker is stopped in the middle of some.
	e.fake.AnswerFunc(func(telegramtest.Call) *telegramtest.Reply {
		return &telegramtest.Reply{Delay: 100 * time.Millisecond}
	})
	const n = 30
	for i := range n {
		e.add(changed(fmt.Sprint(i), int64(i+1)))
	}

	stop := e.start()
	e.fake.Await(10*time.Second, 5, "sendMessage")
	stop()

	sent := len(e.calls())
	if sent >= n {
		t.Fatal("everything was sent before the stop, so this test proves nothing")
	}
	// Every send that was started has been finished and recorded.
	if info := e.info(); info.Active != 0 || info.Completed != sent || info.Completed+info.Pending+info.Retry != n {
		t.Errorf("after stop: %d calls, %d completed, %d pending, %d handed back, %d active",
			sent, info.Completed, info.Pending, info.Retry, info.Active)
	}

	e.start()
	e.waitIdle()
	perChat := map[int64]int{}
	for _, c := range e.calls() {
		perChat[c.ChatID]++
	}
	for chat := int64(1); chat <= n; chat++ {
		if perChat[chat] != 1 {
			t.Errorf("chat %d got %d messages", chat, perChat[chat])
		}
	}
}

func TestStopDoesNotSitOutAPause(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.fake.Answer("sendMessage", telegramtest.Reply{Status: 429, RetryAfter: 60})
	stop := e.start()

	e.add(changed("first", 1))
	eventually(t, "the refusal to be handled", func() bool { return len(e.logs.outcomes(t, "first")) == 1 })
	e.add(changed("second", 2))
	e.waitState("second", asynq.TaskStateActive)

	began := time.Now()
	stop()
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("stop took %v", took)
	}
	if got := e.logs.outcomes(t, "second"); !slices.Equal(got, []string{"interrupted"}) {
		t.Errorf("outcomes %v", got)
	}
	e.start()
	e.waitState("second", asynq.TaskStateCompleted)
}

// A network failure's error holds the request URL, and so the token. It must
// reach neither the log nor the error stored with the task.
func TestTokenStaysOutOfLogsAndRedis(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dead, err := telegram.NewBot(testToken, "http://"+closedAddr(t))
	if err != nil {
		t.Fatal(err)
	}
	e.cfg.Bot = dead
	e.start()

	e.add(promoted("a", 1))
	eventually(t, "a few failed attempts", func() bool { return e.task("a").Retried >= 3 })

	stored := e.task("a").LastErr
	if !strings.Contains(stored, "connection refused") {
		t.Errorf("stored error does not say what happened: %q", stored)
	}
	for what, s := range map[string]string{"stored error": stored, "log": e.logs.String()} {
		if strings.Contains(s, "AAvery-Secret") {
			t.Errorf("%s contains the token: %s", what, s)
		}
	}
	// newEnv checks the log for the token, ticket code and title as well.
}

func TestUnreadableTaskIsArchived(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: redisAddr(), DB: e.cfg.RedisDB})
	defer func() { _ = client.Close() }()
	_, err := client.EnqueueContext(context.Background(), asynq.NewTask(taskType, []byte{0xff, 0xff}),
		asynq.TaskID("junk"), asynq.Queue(queueName))
	if err != nil {
		t.Fatal(err)
	}
	e.start()
	e.waitState("junk", asynq.TaskStateArchived)
}

func TestBackoff(t *testing.T) {
	base, limit := time.Second, 5*time.Minute
	for retried, want := range map[int]time.Duration{
		0: time.Second, 1: 2 * time.Second, 3: 8 * time.Second, 8: 256 * time.Second,
		9: limit, 11: limit, 1000: limit,
	} {
		seen := map[time.Duration]bool{}
		for range 200 {
			d := backoff(retried, base, limit)
			seen[d] = true
			if d < want*3/4 || d > want*5/4 || d > limit {
				t.Fatalf("after %d retries: %v, want about %v and at most %v", retried, d, want, limit)
			}
		}
		if len(seen) < 2 {
			t.Errorf("after %d retries: no jitter", retried)
		}
	}
}

// A message recovered from a dead worker goes at once, however often it had
// failed before.
func TestRecoveredMessageIsNotDelayed(t *testing.T) {
	w := &Worker{cfg: Config{}.withDefaults()}
	if d := w.retryDelay(40, asynq.ErrLeaseExpired, nil); d != 0 {
		t.Errorf("delay %v", d)
	}
}

func TestNotEarlier(t *testing.T) {
	for range 100 {
		now := time.Now()
		d := notEarlier(2 * time.Second)
		// asynq adds d to the clock and keeps whole seconds.
		if stored := time.Unix(now.Add(d+time.Millisecond).Unix(), 0); stored.Sub(now) < 2*time.Second {
			t.Fatalf("stored time is only %v ahead", stored.Sub(now))
		}
		time.Sleep(time.Millisecond)
	}
}

// A message that is waiting for another attempt is overtaken by newer ones. After
// "this event is off", a reminder would send the student to an event that isn't.
func TestNothingElseIsSentOnceAnEventIsCalledOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var down atomic.Bool
	down.Store(true)
	e.fake.AnswerFunc(func(c telegramtest.Call) *telegramtest.Reply {
		if c.Method == "sendPhoto" && down.Load() {
			return &status500
		}
		return nil
	})
	e.start()

	e.add(reminder("reminder", 1))
	eventually(t, "a failed attempt", func() bool { return len(e.calls()) > 0 })
	e.add(cancelled("off", 1))
	e.waitState("off", asynq.TaskStateCompleted)

	down.Store(false)
	e.waitIdle()
	if sent := e.fake.Sent(); len(sent) != 1 || sent[0].Method != "sendMessage" {
		t.Errorf("%d messages delivered, want only the cancellation", len(sent))
	}
	if got := e.logs.outcomes(t, "reminder"); got[len(got)-1] != "called_off" {
		t.Errorf("outcomes %v", got)
	}
}

// A worker that is already waiting for its turn must still sit out a pause that
// another one's 429 asks for, and a shorter one asked later doesn't cut it.
func TestAPauseHoldsThoseAlreadyInLine(t *testing.T) {
	t.Parallel()
	th := newThrottle()
	th.limiter = rate.NewLimiter(2, 1) // half a second between turns: room to get in line
	if err := th.wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	turn := make(chan time.Time)
	go func() {
		_ = th.wait(t.Context())
		turn <- time.Now()
	}()
	time.Sleep(50 * time.Millisecond)

	began := time.Now()
	th.pause(800 * time.Millisecond)
	th.pause(time.Millisecond)
	if waited := (<-turn).Sub(began); waited < 800*time.Millisecond {
		t.Errorf("sent after %v of a pause of 800ms", waited)
	}
}
