package telegram_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"github.com/Ziyadin23/SeatKZ/internal/telegram"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
)

const (
	token   = "424242:AAvery-Secret_token0123456789"
	secret  = "AAvery-Secret_token0123456789"
	eventID = "6f1c2a9e-0b7d-4c1e-9a53-2d8f4b6e7a10"
	ticket  = "b3e0f6c2-91a4-4f7d-8c3b-5e2a7d9014ff"
)

func TestWhen(t *testing.T) {
	almaty, err := time.LoadLocation("Asia/Almaty")
	if err != nil {
		t.Fatal(err)
	}
	// 13:00 UTC is 18:00 in Almaty.
	at := time.Date(2026, 12, 26, 13, 0, 0, 0, time.UTC)
	if got, want := telegram.When(at, almaty), "Saturday 26 December, 18:00"; got != want {
		t.Errorf("When = %q, want %q", got, want)
	}
	// The date is the one in that place, not the one in UTC.
	late := time.Date(2026, 12, 31, 20, 30, 0, 0, time.UTC)
	if got, want := telegram.Day(late, almaty), "Friday 1 January"; got != want {
		t.Errorf("Day = %q, want %q", got, want)
	}
}

func TestEscape(t *testing.T) {
	got := telegram.Escape(`<b>Chess & "Go"</b>`)
	want := "&lt;b&gt;Chess &amp; &quot;Go&quot;&lt;/b&gt;"
	if got != want {
		t.Errorf("Escape = %q, want %q", got, want)
	}
}

func TestQR(t *testing.T) {
	data, err := telegram.QR(ticket)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	size := img.Bounds().Dx()
	if size < 512 || img.Bounds().Dy() != size {
		t.Fatalf("image is %v, want a square of at least 512 px", img.Bounds())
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
	if result.GetText() != ticket {
		t.Errorf("decoded %q, want %q", result.GetText(), ticket)
	}
	if level := result.GetResultMetadata()[gozxing.ResultMetadataType_ERROR_CORRECTION_LEVEL]; level != "M" {
		t.Errorf("error correction level %v, want M", level)
	}

	margin, module := measure(img)
	if margin < 4*module {
		t.Errorf("quiet zone is %d px, want at least 4 modules of %d px", margin, module)
	}
}

// measure finds the white border around the symbol and the size of a module.
// The top row of a finder pattern is a dark run of seven modules.
func measure(img image.Image) (margin, module int) {
	b := img.Bounds()
	dark := func(x, y int) bool { return color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y < 128 }
	left, top, right, bottom := b.Max.X, b.Max.Y, 0, 0
	for y := range b.Max.Y {
		for x := range b.Max.X {
			if dark(x, y) {
				left, top = min(left, x), min(top, y)
				right, bottom = max(right, x), max(bottom, y)
			}
		}
	}
	run := 0
	for dark(left+run, top) {
		run++
	}
	return min(left, top, b.Max.X-1-right, b.Max.Y-1-bottom), run / 7
}

func TestButtonData(t *testing.T) {
	data, err := telegram.ButtonData(telegram.ActionCancel, eventID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "cancel:6f1c2a9e0b7d4c1e9a532d8f4b6e7a10"; data != want {
		t.Errorf("ButtonData = %q, want %q", data, want)
	}
	if len(data) > 64 {
		t.Errorf("button data is %d bytes, Telegram allows 64", len(data))
	}
	action, id, err := telegram.ParseButtonData(data)
	if err != nil || action != telegram.ActionCancel || id != eventID {
		t.Errorf("ParseButtonData = %q, %q, %v", action, id, err)
	}
	if upper, err := telegram.ButtonData(telegram.ActionCancel, strings.ToUpper(eventID)); upper != data {
		t.Errorf("upper-case id gave %q, %v", upper, err)
	}

	for _, id := range []string{"", "1", eventID[:35], eventID + "0", "6f1c2a9e_0b7d_4c1e_9a53_2d8f4b6e7a10", strings.Repeat("g", 32)} {
		if _, err := telegram.ButtonData(telegram.ActionCancel, id); err == nil {
			t.Errorf("ButtonData accepted the id %q", id)
		}
	}
	if _, err := telegram.ButtonData("delete", eventID); err == nil {
		t.Error("ButtonData accepted an unknown action")
	}

	hex := strings.ReplaceAll(eventID, "-", "")
	for _, bad := range []string{
		"", "cancel", "cancel:", ":" + hex, "delete:" + hex, "cancel:" + eventID,
		"cancel:" + hex[:31], "cancel:" + hex + "0", "cancel:" + strings.ToUpper(hex),
		"cancel:" + hex + ":x", " cancel:" + hex, "Cancel:" + hex,
	} {
		if _, _, err := telegram.ParseButtonData(bad); err == nil {
			t.Errorf("ParseButtonData accepted %q", bad)
		}
	}
}

func TestNewBotRejectsBadSettings(t *testing.T) {
	for _, bad := range []string{"", "has space:abc", "1:abc/def", "1:abc?x", "1:abc\n", "1:%zz"} {
		_, err := telegram.NewBot(bad, "")
		if !errors.Is(err, telegram.ErrToken) {
			t.Errorf("token %q: error %v, want ErrToken", bad, err)
		}
	}
	for _, bad := range []string{"api.telegram.org", "ftp://x", "http://", "http://host?a=1", "://"} {
		if _, err := telegram.NewBot(token, bad); !errors.Is(err, telegram.ErrServerURL) {
			t.Errorf("server URL %q: error %v, want ErrServerURL", bad, err)
		}
	}
	// No call is made, so neither the default server nor a dead one matters.
	for _, url := range []string{"", closedPort(t)} {
		if _, err := telegram.NewBot(token, url); err != nil {
			t.Errorf("NewBot(%q): %v", url, err)
		}
	}
}

func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return "http://" + addr
}

func send(ctx context.Context, b *bot.Bot) error {
	_, err := b.SendMessage(ctx, &bot.SendMessageParams{ChatID: int64(7), Text: "hi"})
	return err
}

func assertNoToken(t *testing.T, what, s string) {
	t.Helper()
	if strings.Contains(s, secret) || strings.Contains(s, token) {
		t.Errorf("%s contains the token: %s", what, s)
	}
}

func TestErrorsNeverContainTheToken(t *testing.T) {
	fake := telegramtest.NewServer()
	defer fake.Close()
	ctx := context.Background()

	cases := []struct {
		name  string
		url   string
		reply *telegramtest.Reply
		check func(error) bool
	}{
		{name: "closed port", url: closedPort(t)},
		{name: "page echoing the path", url: fake.URL, reply: &telegramtest.Reply{
			Status: 502, Body: "<html>cannot reach /bot" + token + "/sendMessage, was sending hi</html>"},
			// Nothing of a page that is not Telegram's is quoted, and its status
			// is not taken as Telegram's verdict.
			check: func(err error) bool {
				return strings.Contains(err.Error(), "HTTP 502") && !strings.Contains(err.Error(), "html")
			}},
		{name: "a proxy refusing", url: fake.URL, reply: &telegramtest.Reply{Status: 403, Body: "blocked by firewall"},
			check: func(err error) bool { return !errors.Is(err, bot.ErrorForbidden) }},
		{name: "JSON with an encoded colon", url: fake.URL, reply: &telegramtest.Reply{
			Status: 404, Body: `{"ok":false,"error_code":404,"description":"no /bot424242%3A` + secret + `"}`}},
		{name: "description echoing the token", url: fake.URL, reply: &telegramtest.Reply{
			Status: 400, Description: "bad path /bot" + token},
			check: func(err error) bool { return errors.Is(err, bot.ErrorBadRequest) }},
		{name: "deadline", url: fake.URL, reply: &telegramtest.Reply{Delay: time.Second},
			check: func(err error) bool { return errors.Is(err, context.DeadlineExceeded) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, err := telegram.NewBot(token, c.url)
			if err != nil {
				t.Fatal(err)
			}
			if c.reply != nil {
				fake.Answer("sendMessage", *c.reply)
			}
			ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			err = send(ctx, b)
			if err == nil {
				t.Fatal("no error")
			}
			assertNoToken(t, "error", err.Error())
			var urlErr *url.Error
			if errors.As(err, &urlErr) {
				t.Errorf("the error still carries a URL: %v", urlErr.URL)
			}
			for e := err; e != nil; e = errors.Unwrap(e) {
				assertNoToken(t, "wrapped error", e.Error())
			}
			if c.check != nil && !c.check(err) {
				t.Errorf("the cause is lost: %v", err)
			}
		})
	}
}

// Here the token is inside the transport's own error, not only in the URL that
// wraps it.
func TestMalformedRedirectDoesNotShowTheToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "://nowhere"+r.URL.Path)
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()
	b, err := telegram.NewBot(token, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = send(context.Background(), b)
	if err == nil || !strings.Contains(err.Error(), "Location") {
		t.Fatalf("error %v, want one about the Location header", err)
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		assertNoToken(t, "error", e.Error())
	}
}

// lockedBuffer lets a test read logs while the library still writes them.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// The library reports polling errors by itself, without returning them.
func TestPollingLogsNeverContainTheToken(t *testing.T) {
	var logs lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)

	b, err := telegram.NewBot(token, closedPort(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		b.Start(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), "error get updates") {
		if time.Now().After(deadline) {
			t.Fatal("the failing poll was not logged")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	assertNoToken(t, "log", logs.String())
}

// Every button the bot makes has to come back as it was.
func TestEveryActionSurvivesAButton(t *testing.T) {
	for _, action := range []telegram.Action{
		telegram.ActionCancel, telegram.ActionOpen, telegram.ActionRegister, telegram.ActionTicket,
		telegram.ActionGiveUp, telegram.ActionLeave, telegram.ActionKeep,
	} {
		data, err := telegram.ButtonData(action, eventID)
		if err != nil || len(data) > 64 {
			t.Errorf("%s: %q, %v", action, data, err)
			continue
		}
		got, id, err := telegram.ParseButtonData(data)
		if err != nil || got != action || id != eventID {
			t.Errorf("%s came back as %q, %q, %v", action, got, id, err)
		}
	}
}

func TestAPollThatKeepsFailingIsLoggedOnce(t *testing.T) {
	var logs lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)

	fake := telegramtest.NewServer()
	defer fake.Close()
	refused := telegramtest.Reply{Status: http.StatusUnauthorized}
	fake.Answer("getUpdates", refused, refused, refused, refused)
	b, err := telegram.NewBot(token, fake.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		b.Start(ctx)
		close(done)
	}()
	// The fifth poll comes after four failures have been dealt with.
	_, polled := fake.Await(20*time.Second, 5, "getUpdates")
	cancel()
	<-done
	if !polled {
		t.Fatal("the failing poll was not tried again")
	}
	if n := strings.Count(logs.String(), "error get updates"); n != 1 || !strings.Contains(logs.String(), "unauthorized") {
		t.Errorf("%d lines for four refused polls: %s", n, logs.String())
	}
}

func TestAnUnreadableUpdateIsNotQuotedInTheLog(t *testing.T) {
	var logs lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)

	fake := telegramtest.NewServer()
	defer fake.Close()
	// A date that isn't a number can't be decoded.
	fake.Answer("getUpdates", telegramtest.Reply{Status: http.StatusOK,
		Body: `{"ok":true,"result":[{"update_id":1,"message":{"date":"x","text":"my private words"}}]}`})
	b, err := telegram.NewBot(token, fake.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		b.Start(ctx)
		close(done)
	}()
	// The second poll comes after the first answer has been dealt with.
	_, polled := fake.Await(5*time.Second, 2, "getUpdates")
	cancel()
	<-done
	if !polled || !strings.Contains(logs.String(), "error decode update") {
		t.Fatalf("the bad update was not logged: %s", logs.String())
	}
	if strings.Contains(logs.String(), "private words") {
		t.Errorf("the log quotes the update: %s", logs.String())
	}
}

// Exercises the fake the way the bot will use it: long polling, a command, a
// button press and every method the bot calls.
func TestFakeServer(t *testing.T) {
	fake := telegramtest.NewServer()
	defer fake.Close()

	got := make(chan string, 2)
	b, err := telegram.NewBot(token, fake.URL,
		bot.WithDefaultHandler(func(context.Context, *bot.Bot, *models.Update) {}))
	if err != nil {
		t.Fatal(err)
	}
	b.RegisterHandler(bot.HandlerTypeMessageText, "start", bot.MatchTypeCommand,
		func(_ context.Context, _ *bot.Bot, u *models.Update) { got <- u.Message.Text })
	b.RegisterHandler(bot.HandlerTypeCallbackQueryData, "cancel:", bot.MatchTypePrefix,
		func(_ context.Context, _ *bot.Bot, u *models.Update) {
			got <- u.CallbackQuery.Data + " in chat " + string(u.CallbackQuery.Message.Message.Chat.Type)
		})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		b.Start(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	expect := func(want string) {
		t.Helper()
		select {
		case text := <-got:
			if text != want {
				t.Errorf("handler got %q, want %q", text, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no update for %q", want)
		}
	}
	user := models.User{ID: 55, FirstName: "Dana"}
	// The bot is now waiting inside a long poll.
	if _, ok := fake.Await(5*time.Second, 1, "getUpdates"); !ok {
		t.Fatal("the bot is not polling")
	}
	fake.InjectMessage(user, "/start e_"+eventID)
	expect("/start e_" + eventID)
	fake.InjectCallback(user, 9, "cancel:abc")
	expect("cancel:abc in chat private")

	me, err := b.GetMe(ctx)
	if err != nil || me.ID != 424242 || me.Username == "" {
		t.Errorf("GetMe = %+v, %v", me, err)
	}
	keyboard := &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: "Yes", CallbackData: "a"}},
	}}
	sent, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID: int64(55), Text: "<b>x</b>", ParseMode: models.ParseModeHTML, ReplyMarkup: keyboard})
	if err != nil || sent.ID == 0 || sent.Chat.ID != 55 {
		t.Fatalf("SendMessage = %+v, %v", sent, err)
	}
	_, errPhoto := b.SendPhoto(ctx, &bot.SendPhotoParams{ChatID: int64(55), Caption: "c",
		Photo: &models.InputFileUpload{Filename: "a.png", Data: strings.NewReader("image bytes")}})
	_, errAnswer := b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{CallbackQueryID: "callback-1"})
	edited, errText := b.EditMessageText(ctx, &bot.EditMessageTextParams{ChatID: int64(55), MessageID: sent.ID, Text: "new"})
	_, errMarkup := b.EditMessageReplyMarkup(ctx, &bot.EditMessageReplyMarkupParams{ChatID: int64(55), MessageID: sent.ID, ReplyMarkup: keyboard})
	_, errCommands := b.SetMyCommands(ctx, &bot.SetMyCommandsParams{Commands: []models.BotCommand{{Command: "my", Description: "Mine"}}})
	_, errWebhook := b.DeleteWebhook(ctx, &bot.DeleteWebhookParams{})
	if err := errors.Join(errPhoto, errAnswer, errText, errMarkup, errCommands, errWebhook); err != nil {
		t.Fatal(err)
	}
	if edited.ID != sent.ID {
		t.Errorf("edited message %d, want %d", edited.ID, sent.ID)
	}

	messages := fake.Sent()
	if len(messages) != 2 {
		t.Fatalf("%d messages sent, want 2", len(messages))
	}
	first, photo := messages[0], messages[1]
	if first.ChatID != 55 || first.Text != "<b>x</b>" || first.ParseMode != "HTML" ||
		len(first.Buttons) != 1 || first.Buttons[0][0].CallbackData != "a" {
		t.Errorf("recorded message: %+v", first)
	}
	if photo.Text != "c" || string(photo.Photo) != "image bytes" {
		t.Errorf("recorded photo: %+v", photo)
	}

	fake.Answer("sendMessage", telegramtest.Reply{Status: 429, RetryAfter: 3})
	var tooMany *bot.TooManyRequestsError
	if err := send(ctx, b); !errors.As(err, &tooMany) || tooMany.RetryAfter != 3 {
		t.Errorf("429 reply gave %v", err)
	}
	fake.Answer("sendMessage", telegramtest.Reply{Status: 403})
	if err := send(ctx, b); !errors.Is(err, bot.ErrorForbidden) {
		t.Errorf("403 reply gave %v", err)
	}
	if err := send(ctx, b); err != nil {
		t.Errorf("after the queued replies: %v", err)
	}
}
