package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/hibiken/asynq"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/types/known/timestamppb"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
)

const (
	testToken = "424242:AAvery-Secret_token0123456789"
	eventID   = "6f1c2a9e-0b7d-4c1e-9a53-2d8f4b6e7a10"
	ticket    = "b3e0f6c2-91a4-4f7d-8c3b-5e2a7d9014ff"
	title     = "Chess night"
	cancelBtn = "cancel:6f1c2a9e0b7d4c1e9a532d8f4b6e7a10"
)

// A Thursday, far enough ahead never to have expired: 18:00 in Almaty.
var startsAt = time.Date(2030, 12, 26, 13, 0, 0, 0, time.UTC)

func redisAddr() string {
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		return addr
	}
	return "127.0.0.1:6381"
}

// Redis is shared, so tests only use databases 10 to 15, one test in each at a time.
var databases = func() chan int {
	c := make(chan int, 6)
	for db := 10; db <= 15; db++ {
		c <- db
	}
	return c
}()

func emptyDatabase(t *testing.T) int {
	t.Helper()
	db := <-databases
	t.Cleanup(func() { databases <- db })
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr(), DB: db})
	defer func() { _ = rdb.Close() }()
	if err := rdb.FlushDB(context.Background()).Err(); err != nil {
		t.Fatalf("Redis: %v", err)
	}
	return db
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

// lines returns the log records about one message.
func (b *logBuffer) lines(t *testing.T, id string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.Lines(b.String()) {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line is not JSON: %s", line)
		}
		if record["id"] == id {
			out = append(out, record)
		}
	}
	return out
}

func (b *logBuffer) outcomes(t *testing.T, id string) []string {
	t.Helper()
	var out []string
	for _, record := range b.lines(t, id) {
		out = append(out, record["outcome"].(string))
	}
	return out
}

type env struct {
	t         *testing.T
	cfg       Config
	fake      *telegramtest.Server
	logs      *logBuffer
	queue     *Queue
	inspector *asynq.Inspector
}

func almaty(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Almaty")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// newEnv is an empty queue and a fake Telegram, with no worker running yet.
func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, logs: &logBuffer{}}
	db := emptyDatabase(t)

	e.fake = telegramtest.NewServer()
	t.Cleanup(e.fake.Close)
	client, err := telegram.NewBot(testToken, e.fake.URL)
	if err != nil {
		t.Fatal(err)
	}

	e.cfg = Config{
		RedisAddr:      redisAddr(),
		RedisDB:        db,
		Bot:            client,
		Location:       almaty(t),
		Logger:         slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		RetryBase:      10 * time.Millisecond,
		RetryMax:       40 * time.Millisecond,
		PollInterval:   10 * time.Millisecond,
		DueInterval:    20 * time.Millisecond,
		HealthInterval: 20 * time.Millisecond,
	}
	e.queue = NewQueue(e.cfg)
	t.Cleanup(func() { _ = e.queue.Close() })
	e.inspector = asynq.NewInspector(asynq.RedisClientOpt{Addr: redisAddr(), DB: db})
	t.Cleanup(func() { _ = e.inspector.Close() })

	// Whatever a test does, none of this may ever reach the log.
	t.Cleanup(func() {
		for _, private := range []string{testToken, "AAvery-Secret", ticket, title} {
			if strings.Contains(e.logs.String(), private) {
				t.Errorf("the log contains %q", private)
			}
		}
	})
	return e
}

// start runs a worker until the test ends or the returned function is called.
func (e *env) start() (stop func()) {
	e.t.Helper()
	w := NewWorker(e.cfg)
	if err := w.Start(); err != nil {
		e.t.Fatal(err)
	}
	stop = sync.OnceFunc(w.Stop)
	e.t.Cleanup(stop)
	return stop
}

func (e *env) add(req *notifierv1.SendRequest) (duplicate bool) {
	e.t.Helper()
	duplicate, err := e.queue.Add(context.Background(), req)
	if err != nil {
		e.t.Fatal(err)
	}
	return duplicate
}

func (e *env) info() *asynq.QueueInfo {
	e.t.Helper()
	info, err := e.inspector.GetQueueInfo(queueName)
	if err != nil {
		e.t.Fatal(err)
	}
	return info
}

func (e *env) task(id string) *asynq.TaskInfo {
	e.t.Helper()
	info, err := e.inspector.GetTaskInfo(queueName, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return info
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *env) waitState(id string, state asynq.TaskState) {
	e.t.Helper()
	eventually(e.t, id+" to be "+state.String(), func() bool { return e.task(id).State == state })
}

// waitIdle waits until no message is queued, being sent or due for a retry.
func (e *env) waitIdle() {
	e.t.Helper()
	eventually(e.t, "the queue to empty", func() bool {
		i := e.info()
		return i.Pending+i.Active+i.Retry+i.Scheduled == 0
	})
}

func (e *env) calls() []telegramtest.Call { return e.fake.Calls("sendMessage", "sendPhoto") }

func request(id string, chatID int64) *notifierv1.SendRequest {
	return &notifierv1.SendRequest{
		Id:        id,
		ChatId:    chatID,
		ExpiresAt: timestamppb.New(startsAt),
		Event: &notifierv1.Event{
			Id:       eventID,
			Title:    title,
			Location: "Room 101",
			StartsAt: timestamppb.New(startsAt),
			ClubName: "Chess Club",
		},
	}
}

func promoted(id string, chatID int64) *notifierv1.SendRequest {
	req := request(id, chatID)
	req.Message = &notifierv1.SendRequest_SeatPromoted{SeatPromoted: &notifierv1.SeatPromoted{TicketCode: ticket}}
	return req
}

func reminder(id string, chatID int64) *notifierv1.SendRequest {
	req := request(id, chatID)
	req.Message = &notifierv1.SendRequest_EventReminder{EventReminder: &notifierv1.EventReminder{TicketCode: ticket}}
	return req
}

func changed(id string, chatID int64) *notifierv1.SendRequest {
	req := request(id, chatID)
	req.Message = &notifierv1.SendRequest_EventChanged{EventChanged: &notifierv1.EventChanged{}}
	return req
}

func cancelled(id string, chatID int64) *notifierv1.SendRequest {
	req := request(id, chatID)
	req.Message = &notifierv1.SendRequest_EventCancelled{EventCancelled: &notifierv1.EventCancelled{}}
	return req
}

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
	// The picture is drawn, not photographed, so its grid is read straight off. The
	// library's search for the symbol misses about one clean code in eighty.
	result, err := qrcode.NewQRCodeReader().Decode(bitmap,
		map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_PURE_BARCODE: true})
	if err != nil {
		t.Fatal(err)
	}
	return result.GetText()
}

// closedAddr is an address where nothing listens.
func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}
