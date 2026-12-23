package outbox

import (
	"bytes"
	"context"
	"image/png"
	"log/slog"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/redis/go-redis/v9"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/notifier"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
)

// The Redis database of this package's tests. It is shared with nobody, and only
// one test here uses it.
const redisDB = 9

// runNotifier starts the real notifier with an empty queue, sending to a fake
// Telegram, and returns its address.
func runNotifier(t *testing.T, e *env, fake *telegramtest.Server) string {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6381"
	}
	flush := func() {
		rdb := redis.NewClient(&redis.Options{Addr: addr, DB: redisDB})
		defer func() { _ = rdb.Close() }()
		if err := rdb.FlushDB(context.Background()).Err(); err != nil {
			t.Errorf("Redis: %v", err)
		}
	}
	flush()
	t.Cleanup(flush)

	bot, err := telegram.NewBot("424242:test-token", fake.URL)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- notifier.Run(ctx, listener, notifier.Config{
			RedisAddr:      addr,
			RedisDB:        redisDB,
			Bot:            bot,
			Logger:         slog.New(slog.NewJSONHandler(e.logs, nil)),
			PollInterval:   10 * time.Millisecond,
			DueInterval:    20 * time.Millisecond,
			HealthInterval: 100 * time.Millisecond,
		})
	}()
	// Runs before the flush, which was registered first.
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("notifier: %v", err)
		}
	})
	return listener.Addr().String()
}

func TestTheNextInLineGetsTheirTicketInTelegram(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake := telegramtest.NewServer()
	t.Cleanup(fake.Close)
	e.box.notifier = client(t, runNotifier(t, e, fake))
	e.box.relayEvery = 20 * time.Millisecond

	seats := booking.New(e.pool)
	event, err := seats.CreateEvent(e.ctx, booking.NewEvent{
		ClubID: e.club, CreatedBy: e.organizer, Title: "Blitz night", Location: "Room 101",
		StartsAt: time.Now().Add(48 * time.Hour), Capacity: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	const firstChat, nextChat = 5001, 5002
	first, next := e.user(firstChat), e.user(nextChat)
	for _, student := range []uuid.UUID{first, next} {
		if _, _, err := seats.Register(e.ctx, event, student, booking.ChannelTelegram); err != nil {
			t.Fatal(err)
		}
	}
	var ticket string
	e.scan(`SELECT ticket_code::text FROM registrations WHERE user_id = $1`, next)(&ticket)
	e.tickets = append(e.tickets, ticket)

	run(t, e.box)
	if err := seats.CancelRegistration(e.ctx, event, first); err != nil {
		t.Fatal(err)
	}

	calls, ok := fake.Await(30*time.Second, 1, "sendPhoto", "sendMessage")
	if !ok {
		t.Fatalf("nothing reached Telegram; log:\n%s", e.logs)
	}
	photo := calls[0]
	if photo.Method != "sendPhoto" || photo.ChatID != nextChat {
		t.Fatalf("%s to chat %d", photo.Method, photo.ChatID)
	}
	if got := decodeQR(t, photo.Photo); got != ticket {
		t.Errorf("the QR code says %q, the ticket is %q", got, ticket)
	}
	eventually(t, "the row to be marked", func() bool {
		return e.number(`SELECT count(*) FROM notifications WHERE outcome = 'queued'`) == 1
	})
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
