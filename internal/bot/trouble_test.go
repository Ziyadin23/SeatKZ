// What can go wrong around the bot: Telegram, the database, a bug, a restart and
// a crowd.
package bot

import (
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/Ziyadin23/SeatKZ/internal/postgres"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
)

var tooMany = telegramtest.Reply{Status: http.StatusTooManyRequests, RetryAfter: 1}

func TestWaitsAsLongAsTelegramAsks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.fake.Answer("sendMessage", tooMany)
	e.start()

	e.say(dana, "/name")
	expect(t, e.reply(dana), "sendMessage", says("Organizers see you as"))
	calls := e.fake.Calls("sendMessage")
	if len(calls) != 2 {
		t.Fatalf("%d calls", len(calls))
	}
	if waited := calls[1].At.Sub(calls[0].At); waited < time.Second {
		t.Errorf("tried again after %v", waited)
	}
}

func TestATicketIsUploadedAgainAfterAWait(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	e.register(event, dana)
	e.fake.Answer("sendPhoto", tooMany)
	e.start()

	e.say(dana, "/my")
	ticket := e.reply(dana)
	if got := decodeQR(t, ticket.Photo); got != e.ticketCode(event, dana) {
		t.Errorf("the second upload says %q", got)
	}
}

func TestGivesUpOnTooManyRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.cfg.inHand = 1
	e.fake.Answer("sendMessage", tooMany, tooMany, tooMany, tooMany)
	e.start()

	e.say(dana, "/name")
	e.say(aru, "/name")
	e.reply(aru)
	if n := len(e.fake.Calls("sendMessage")); n != callAttempts+1 {
		t.Errorf("%d calls, want %d for Dana and one for Aruzhan", n, callAttempts)
	}
	if !strings.Contains(e.logs.String(), `"outcome":"not_sent"`) {
		t.Errorf("not logged: %s", e.logs)
	}

	// A wait longer than the handler has left is not worth starting.
	e.fake.Answer("sendMessage", telegramtest.Reply{Status: http.StatusTooManyRequests, RetryAfter: 3600})
	e.say(dana, "/name")
	e.say(aru, "/name")
	e.reply(aru)
	e.nothingMore(dana)
}

func TestABlockedBotIsNotAnError(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.cfg.inHand = 1
	e.register(e.event("Blitz night", 3, day), dana)
	blocked := telegramtest.Reply{Status: http.StatusForbidden}
	e.fake.Answer("sendMessage", blocked)
	e.fake.Answer("sendPhoto", blocked)
	stop := e.start()

	e.say(dana, "/name")
	e.say(dana, "/my")
	e.say(dana, "/name")
	e.reply(dana)
	stop()
	e.nothingMore(dana)

	if n := len(e.fake.Calls("sendMessage", "sendPhoto")); n != 3 {
		t.Errorf("%d calls: a refusal was tried again or apologized for", n)
	}
	if got := strings.Count(e.logs.String(), `"outcome":"blocked"`); got != 2 {
		t.Errorf("%d logged as blocked: %s", got, e.logs)
	}
	if strings.Contains(e.logs.String(), `"level":"ERROR"`) {
		t.Errorf("logged as an error: %s", e.logs)
	}
}

func TestAMessageThatIsNotModifiedIsFine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	e.fake.Answer("editMessageText", telegramtest.Reply{Status: http.StatusBadRequest,
		Description: "Bad Request: message is not modified: specified new message content and reply markup are exactly the same"})
	stop := e.start()

	e.press(dana, data(t, telegram.ActionRegister, event))
	expect(t, e.reply(dana), "sendPhoto", says("You have a seat."), "I can't come")
	stop()
	e.nothingMore(dana)
	if strings.Contains(e.logs.String(), "not_sent") || strings.Contains(e.logs.String(), `"level":"ERROR"`) {
		t.Errorf("%s", e.logs)
	}
}

func TestAMessageThatCanNotBeChangedIsSentAnew(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	e.fake.Answer("editMessageText", telegramtest.Reply{Status: http.StatusBadRequest,
		Description: "Bad Request: message to edit not found"})
	e.start()

	e.press(dana, data(t, telegram.ActionRegister, event))
	expect(t, e.reply(dana), "sendMessage", says("<b>You have a seat</b>"),
		"Show my QR code", "Give up my seat", "Open on the website")
	expect(t, e.reply(dana), "sendPhoto", says("You have a seat."), "I can't come")
}

func TestADeadDatabase(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dead, err := postgres.Open(e.ctx, "postgres://seatkz:seatkz@"+closedAddr(t)+"/seatkz?sslmode=disable", 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dead.Close)
	event := e.event("Blitz night", 3, day)
	e.useDB(dead)
	stop := e.start()

	for _, text := range []string{"/start", "/events", "/my", "/name X", link(event), "hello"} {
		e.say(dana, text)
		if got := e.reply(dana).Text; got != failedText {
			t.Errorf("%q: %q", text, got)
		}
	}
	e.press(dana, data(t, telegram.ActionRegister, event))
	if got := e.reply(dana).Text; got != failedText {
		t.Errorf("a press: %q", got)
	}
	stop()
	if len(e.fake.Calls("answerCallbackQuery")) != 1 {
		t.Error("the press was not answered")
	}
	if !strings.Contains(e.logs.String(), `"level":"ERROR"`) {
		t.Error("not logged")
	}
}

func TestAPanicInAHandlerDoesNotEndTheBot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.cfg.onIdentify = func(from *models.User) {
		if from.ID == aru.ID {
			panic("with what a student wrote")
		}
	}
	e.start()

	e.say(aru, "/name")
	if got := e.reply(aru).Text; got != failedText {
		t.Errorf("%q", got)
	}
	e.say(dana, "/name")
	expect(t, e.reply(dana), "sendMessage", says("Organizers see you as"))
	eventually(t, "the panic to be logged", func() bool {
		return strings.Contains(e.logs.String(), `"outcome":"panic"`)
	})
	logs := e.logs.String()
	if !strings.Contains(logs, `"stack"`) {
		t.Errorf("no stack: %s", logs)
	}
	if strings.Contains(logs, "what a student wrote") {
		t.Error("the log has the panic's own words")
	}
}

func TestAHandlerHasADeadline(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.cfg.inHand, e.cfg.Timeout = 1, 2*time.Second
	e.setHook(func(c telegramtest.Call) *telegramtest.Reply {
		if c.ChatID == dana.ID {
			return &telegramtest.Reply{Delay: time.Hour}
		}
		return nil
	})
	e.start()

	e.say(dana, "/name")
	e.say(aru, "/name")
	// With one worker, this answer only comes once Dana's was given up on.
	e.reply(aru)
}

func TestASeatDoesNotWaitForTheAnswerToThePress(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	e.setHook(func(c telegramtest.Call) *telegramtest.Reply {
		if c.Method == "answerCallbackQuery" {
			return &telegramtest.Reply{Delay: time.Hour}
		}
		return nil
	})
	stop := e.start()
	// What the bot says once it stops waiting for the answer.
	const givenUp = "button not answered"

	e.press(dana, data(t, telegram.ActionRegister, event))
	expect(t, e.reply(dana), "editMessageText", says("<b>You have a seat</b>"),
		"Show my QR code", "Give up my seat", "Open on the website")
	expect(t, e.reply(dana), "sendPhoto", says("You have a seat."), "I can't come")
	if e.status(event, dana) != "confirmed" {
		t.Error("no seat")
	}
	if strings.Contains(e.logs.String(), givenUp) {
		t.Error("the registration waited for the answer")
	}

	stop()
	if !strings.Contains(e.logs.String(), givenUp) {
		t.Error("the stop did not wait for the answer")
	}
}

func TestABusyDatabaseIsTriedAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	e.useDB(e.poolWith("lock_timeout=300ms"))
	release := e.lock(event)
	e.start()

	e.press(dana, data(t, telegram.ActionRegister, event))
	eventually(t, "a second attempt", func() bool { return strings.Contains(e.logs.String(), "trying again") })
	release()
	expect(t, e.reply(dana), "editMessageText", says("<b>You have a seat</b>"),
		"Show my QR code", "Give up my seat", "Open on the website")
	expect(t, e.reply(dana), "sendPhoto", says("You have a seat."), "I can't come")
}

func TestADatabaseThatStaysBusy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	mine := e.event("Mine", 3, day)
	e.register(mine, dana)
	e.useDB(e.poolWith("lock_timeout=50ms"))
	release, releaseMine := e.lock(event), e.lock(mine)
	e.start()

	e.press(dana, data(t, telegram.ActionRegister, event))
	if got := e.answer(1).Text; got != "Too many people are registering at once, so nothing changed. Press Register again." {
		t.Errorf("%q", got)
	}

	// The next message is about this press: the busy Register brought none.
	e.press(dana, data(t, telegram.ActionGiveUp, mine))
	if got := e.reply(dana).Text; got != "The server is too busy, so nothing changed. Try again." {
		t.Errorf("%q", got)
	}
	if e.status(mine, dana) != "confirmed" {
		t.Error("something changed")
	}

	release()
	releaseMine()
	// Even reading can be held up, by a migration for instance.
	tx, err := e.pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(e.ctx) })
	if _, err := tx.Exec(e.ctx, `LOCK TABLE events IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	e.say(dana, "/events")
	if got := e.reply(dana).Text; got != busyText {
		t.Errorf("%q", got)
	}
	if err := tx.Rollback(e.ctx); err != nil {
		t.Fatal(err)
	}

	e.press(dana, data(t, telegram.ActionRegister, event))
	expect(t, e.reply(dana), "editMessageText", says("<b>You have a seat</b>"),
		"Show my QR code", "Give up my seat", "Open on the website")
}

// Otherwise the student would not hear that nothing changed.
func TestABusyPressIsToldByMessageIfTheAnswerDidNot(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lockTimeout string
		answers     []telegramtest.Reply
		answered    string
	}{
		"Telegram refused the answer": {"50ms", []telegramtest.Reply{{Status: http.StatusBadRequest}}, busyRegisterText},
		// Four attempts at this take longer than the answer waits.
		"the answer went without words": {"900ms", nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			event := e.event("Blitz night", 3, day)
			e.useDB(e.poolWith("lock_timeout=" + c.lockTimeout))
			e.lock(event)
			e.fake.Answer("answerCallbackQuery", c.answers...)
			e.start()

			e.press(dana, data(t, telegram.ActionRegister, event))
			if got := e.reply(dana); got.Method != "sendMessage" || got.Text != busyRegisterText {
				t.Errorf("%s: %q", got.Method, got.Text)
			}
			if got := e.answer(1).Text; got != c.answered {
				t.Errorf("answered %q, want %q", got, c.answered)
			}
		})
	}
}

func TestASlowDecisionIsAnsweredWithoutWords(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	release := e.lock(event)
	stop := e.start()

	pressed := time.Now()
	e.press(dana, data(t, telegram.ActionRegister, event))
	got := e.answer(1)
	if got.Text != "" {
		t.Errorf("answered %q with nothing decided", got.Text)
	}
	if waited := got.At.Sub(pressed); waited < answerWait {
		t.Errorf("answered after %v, so the outcome was not waited for", waited)
	}
	release()
	expect(t, e.reply(dana), "editMessageText", says("<b>You have a seat</b>"),
		"Show my QR code", "Give up my seat", "Open on the website")
	expect(t, e.reply(dana), "sendPhoto", says("You have a seat."), "I can't come")
	stop()
	if n := len(e.fake.Calls("answerCallbackQuery")); n != 1 {
		t.Errorf("%d answers to one press", n)
	}
}

// Only Register has an outcome to wait for.
func TestOtherButtonsAreAnsweredAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	// No handler gets past looking up who pressed.
	hold := make(chan struct{})
	e.cfg.onIdentify = func(*models.User) { <-hold }
	stop := e.start()
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)

	buttons := []string{"an old button"}
	for _, action := range []telegram.Action{
		telegram.ActionOpen, telegram.ActionTicket, telegram.ActionCancel,
		telegram.ActionGiveUp, telegram.ActionLeave, telegram.ActionKeep,
	} {
		buttons = append(buttons, data(t, action, event))
	}
	for i, button := range buttons {
		pressed := time.Now()
		e.press(dana, button)
		got := e.answer(i + 1)
		if waited := got.At.Sub(pressed); got.Text != "" || waited > answerWait/2 {
			t.Errorf("%s: answered %q after %v", button, got.Text, waited)
		}
	}
	release()
	stop()
}

// Nor may a stop wait for words that are not coming.
func TestAPressWhoseHandlerFailsIsAnsweredAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	e.cfg.onIdentify = func(*models.User) { panic("on purpose") }
	stop := e.start()

	pressed := time.Now()
	e.press(dana, data(t, telegram.ActionRegister, event))
	got := e.answer(1)
	if waited := got.At.Sub(pressed); got.Text != "" || waited > answerWait/2 {
		t.Errorf("answered %q after %v", got.Text, waited)
	}
	stop()
	if n := len(e.fake.Calls("answerCallbackQuery")); n != 1 {
		t.Errorf("%d answers to one press", n)
	}
}

// A press that waited outside its event's line could be passed by everyone who
// pressed later on the website.
func TestEveryPressStandsInTheLineAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 10, day)
	release := e.lock(event)
	stop := e.start()

	// More than one batch of Telegram's 100.
	crowd := students(120)
	for _, s := range crowd {
		e.press(s, data(t, telegram.ActionRegister, event))
	}
	// One waits for the event's row and the others for their turn behind it.
	eventually(t, "every press to be taken up", func() bool {
		return e.inHand() == len(crowd) && e.waiting() == 1
	})
	release()
	stop()
	if n := e.number(`SELECT count(*) FROM registrations`); n != len(crowd) {
		t.Errorf("%d of %d presses took effect", n, len(crowd))
	}
}

// Otherwise the last to win a seat in a great rush would never get their ticket.
func TestAHandlersTimeCoversAFullHand(t *testing.T) {
	t.Parallel()
	all := 2 * defaultInHand * time.Second / messagesPerSecond
	if all >= defaultTimeout {
		t.Errorf("answering a full hand takes %v, a handler has %v", all, defaultTimeout)
	}
}

func TestAnApologyWaitsForItsTurnBehindARush(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.useDB(e.poolWith("lock_timeout=50ms"))
	event := e.event("Blitz night", 3, day)
	e.register(event, dana)
	e.lock(event)
	e.start()

	// Six seconds' worth of messages.
	const n = 150
	for _, s := range students(n) {
		e.press(s, "an old button")
	}
	if _, ok := e.fake.Await(20*time.Second, n, "answerCallbackQuery"); !ok {
		t.Fatal("the presses were not answered")
	}
	e.press(dana, data(t, telegram.ActionGiveUp, event))
	if got := e.reply(dana).Text; got != busyText {
		t.Errorf("%q", got)
	}
}

func TestAStopFinishesWhatIsInHand(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 10, day)
	release := e.lock(event)
	cancel, done := e.run()

	crowd := students(5)
	for _, s := range crowd {
		e.press(s, data(t, telegram.ActionRegister, event))
	}
	// Once the bot asks for what follows the fifth press, Telegram forgets all five.
	eventually(t, "the presses to be confirmed", func() bool {
		return slices.ContainsFunc(e.fake.Calls("getUpdates"), func(c telegramtest.Call) bool {
			offset, _ := strconv.Atoi(c.Fields["offset"])
			return offset > len(crowd)
		})
	})
	eventually(t, "all five to be in line", func() bool { return e.waiting() == 1 && e.inHand() == len(crowd) })
	cancel()
	release()
	e.wait(done)

	if n := e.number(`SELECT count(*) FROM registrations`); n != len(crowd) {
		t.Errorf("%d of %d presses took effect", n, len(crowd))
	}
	if n := len(e.fake.Calls("sendPhoto")); n != len(crowd) {
		t.Errorf("%d of %d tickets were sent", n, len(crowd))
	}
}

var position = regexp.MustCompile(`<b>You're (\d+)(st|nd|rd|th) in line</b>`)

// checkRush verifies that everyone got exactly what their place entitles them
// to: the seats one ticket each, the others their place in line.
func checkRush(t *testing.T, e *env, crowd []models.User, seats int) {
	t.Helper()
	tickets := 0
	var positions []int
	for _, s := range crowd {
		var photos, place int
		for _, c := range e.saidTo(s.ID) {
			if c.Method == "sendPhoto" {
				photos++
			}
			if m := position.FindStringSubmatch(c.Text); m != nil {
				place, _ = strconv.Atoi(m[1])
			}
		}
		switch {
		case photos == 1 && place == 0:
			tickets++
		case photos == 0 && place > 0:
			positions = append(positions, place)
		default:
			t.Errorf("%s got %d tickets and place %d", s.FirstName, photos, place)
		}
	}
	slices.Sort(positions)
	if tickets != seats {
		t.Errorf("%d tickets for %d seats", tickets, seats)
	}
	for i, p := range positions {
		if p != i+1 {
			t.Errorf("places in line are %v, want 1 to %d", positions, len(crowd)-seats)
			break
		}
	}
	if n := e.number(`SELECT count(*) FROM registrations WHERE status = 'confirmed'`); n != seats {
		t.Errorf("%d confirmed", n)
	}
	if n := e.number(`SELECT count(DISTINCT user_id) FROM registrations`); n != len(crowd) ||
		e.number(`SELECT count(*) FROM registrations`) != len(crowd) {
		t.Errorf("%d people registered, want %d, once each", n, len(crowd))
	}
}

func TestMessagesKeepTelegramsPace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const n = 40
	event := e.event("Blitz night", n, day)
	stop := e.start()

	for _, s := range students(n) {
		e.press(s, data(t, telegram.ActionRegister, event))
	}
	// Every press changes a message, and every seat brings a ticket.
	said, ok := e.fake.Await(60*time.Second, 2*n, speaking...)
	if !ok {
		t.Fatalf("%d of %d messages: %s", len(said), 2*n, e.logs)
	}
	stop()

	slices.SortFunc(said, func(a, b telegramtest.Call) int { return a.At.Compare(b.At) })
	// The jitter is for a busy machine, which can deliver late calls together.
	const jitter = 5
	for i := range said {
		inOneSecond := 0
		for _, c := range said[i:] {
			if c.At.Sub(said[i].At) < time.Second {
				inOneSecond++
			}
		}
		if inOneSecond > messagesPerSecond+jitter {
			t.Fatalf("%d messages and edits within a second", inOneSecond)
		}
	}
	if took, least := said[2*n-1].At.Sub(said[0].At), (2*n-1-jitter)*time.Second/messagesPerSecond; took < least {
		t.Errorf("%d messages and edits in %v, want at least %v", 2*n, took, least)
	}
}

func TestSixtyPressRegisterForTenSeats(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 10, day)
	stop := e.start()

	crowd := students(60)
	updates := make([]*models.Update, len(crowd))
	for i, s := range crowd {
		updates[i] = &models.Update{CallbackQuery: &models.CallbackQuery{
			ID: "rush-" + strconv.Itoa(i), From: s, Data: data(t, telegram.ActionRegister, event),
			Message: models.MaybeInaccessibleMessage{
				Type: models.MaybeInaccessibleMessageTypeMessage,
				Message: &models.Message{
					ID: 500, Date: 1, Chat: models.Chat{ID: s.ID, Type: models.ChatTypePrivate},
				},
			},
		}}
	}
	e.fake.Inject(updates...) // all at once
	// 60 changed messages and 10 tickets.
	if _, ok := e.fake.Await(60*time.Second, 70, speaking...); !ok {
		t.Fatalf("the rush did not finish: %s", e.logs)
	}
	stop()

	checkRush(t, e, crowd, 10)
	if n := len(e.fake.Calls("answerCallbackQuery")); n != len(crowd) {
		t.Errorf("%d presses answered", n)
	}
}

// The messages of a rush take long to send. The answers don't wait for them, so
// everybody knows where they stand almost at once.
func TestARushHearsTheOutcomesLongBeforeTheMessages(t *testing.T) {
	// Not parallel: it is about time, and the other rushes would take its CPU.
	e := newEnv(t)
	event := e.event("Blitz night", 5, day)
	e.start()

	// Four seconds' worth of messages are waiting before the rush.
	const waiting = 100
	for range waiting {
		e.press(dana, "an old button")
	}
	e.answer(waiting)
	crowd := students(15)
	for _, s := range crowd {
		e.press(s, data(t, telegram.ActionRegister, event))
	}
	e.answer(waiting + len(crowd))

	told := map[string]int{}
	for _, a := range e.fake.Calls("answerCallbackQuery")[waiting:] {
		told[a.Text]++
	}
	for _, c := range e.fake.Calls(speaking...) {
		if c.ChatID != dana.ID {
			t.Fatalf("a message of the rush had already left: %q", c.Text)
		}
	}
	want := map[string]int{"You have a seat": 5}
	for place := 1; place <= len(crowd)-5; place++ {
		want["You're "+ordinal(place)+" in line"] = 1
	}
	if !maps.Equal(told, want) {
		t.Errorf("the answers were %v", told)
	}
}

func TestAStopInTheMiddleOfARushLosesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// Fewer in hand than there are presses, so that some are still at Telegram
	// when the bot stops.
	e.cfg.inHand = 6
	event := e.event("Blitz night", 10, day)
	e.setHook(func(c telegramtest.Call) *telegramtest.Reply {
		if c.Method == "editMessageText" {
			return &telegramtest.Reply{Delay: 150 * time.Millisecond}
		}
		return nil
	})
	stop := e.start()

	crowd := students(30)
	for _, s := range crowd {
		e.press(s, data(t, telegram.ActionRegister, event))
	}
	if _, ok := e.fake.Await(20*time.Second, 4, "editMessageText"); !ok {
		t.Fatal("the rush did not start")
	}
	stop()
	if n := e.number(`SELECT count(*) FROM registrations`); n >= len(crowd) {
		t.Fatalf("the bot had already done all %d: the stop was not in the middle", n)
	}

	stop = e.start()
	eventually(t, "everyone to hear their answer", func() bool {
		for _, s := range crowd {
			if len(e.saidTo(s.ID)) == 0 {
				return false
			}
		}
		return e.number(`SELECT count(*) FROM registrations`) == len(crowd) &&
			len(e.fake.Calls("sendPhoto")) >= 10
	})
	stop()
	// Some presses arrived twice, and that changed nothing.
	checkRush(t, e, crowd, 10)
}
