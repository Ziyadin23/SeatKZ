package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/types/known/timestamppb"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
	"github.com/Ziyadin23/SeatKZ/internal/notifier"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

func TestRegisterGivesASeatAndTheTicket(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	stop := e.start()

	e.say(dana, link(event))
	e.tap(dana, e.reply(dana), "Register")

	view := e.reply(dana)
	expect(t, view, "editMessageText", says("1 of 3 seats taken, 2 left\n<b>You have a seat</b>"),
		"Show my QR code", "Give up my seat", "Open on the website")
	if view.Fields["message_id"] != "500" {
		t.Errorf("edited message %s, not the one under the button", view.Fields["message_id"])
	}

	ticket := e.reply(dana)
	want := "You have a seat.\n\n<b>Blitz night</b>\n" + e.when(event) + "\nRoom 101\nChess Club\n\nShow this code at the door."
	if ticket.Text != want {
		t.Errorf("%q, want %q", ticket.Text, want)
	}
	expect(t, ticket, "sendPhoto", nil, "I can't come")
	if len(ticket.Buttons) == 1 && ticket.Buttons[0][0].CallbackData != data(t, telegram.ActionCancel, event) {
		t.Errorf("button data %q", ticket.Buttons[0][0].CallbackData)
	}
	if got := decodeQR(t, ticket.Photo); got != e.ticketCode(event, dana) {
		t.Errorf("the QR code says %q", got)
	}
	stop()
	e.nothingMore(dana)

	if len(e.fake.Calls("answerCallbackQuery")) != 1 {
		t.Error("the press was not answered")
	}
	if got := e.text(`SELECT channel FROM registrations`); got != "telegram" {
		t.Errorf("channel %q", got)
	}
}

func TestRegisterForAFullEventJoinsTheLine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 1, day)
	e.register(event, aru)
	stop := e.start()

	e.press(dana, data(t, telegram.ActionRegister, event))
	expect(t, e.reply(dana), "editMessageText",
		says("<b>You're 1st in line</b>\nIf a seat frees up for you, the bot tells you."),
		"Leave the line", "Open on the website")
	stop()
	e.nothingMore(dana)
	if e.status(event, dana) != "waitlisted" {
		t.Error("not in line")
	}
}

func TestThePressOfRegisterIsAnsweredWithTheOutcome(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 1, day)
	begun := e.event("Begun", 3, day)
	e.begin(begun, time.Hour)
	off := e.event("Called off", 3, day)
	e.callOff(off)
	// Registered on the website, and called off since. Register hands the
	// registration back, which is no longer the news.
	lost := e.event("Had a seat", 1, day)
	e.register(lost, dana)
	e.register(lost, aru)
	e.callOff(lost)
	stop := e.start()

	for i, press := range []struct {
		user  models.User
		event uuid.UUID
		want  string
	}{
		{dana, event, "You have a seat"},
		{aru, event, "You're 1st in line"},
		// Pressed again: how things stand.
		{dana, event, "You have a seat"},
		{aru, event, "You're 1st in line"},
		{dana, begun, "This event has started"},
		{dana, off, "This event was called off"},
		{dana, lost, "This event was called off"},
		{aru, lost, "This event was called off"},
		{dana, uuid.New(), ""}, // a message says it
	} {
		e.press(press.user, data(t, telegram.ActionRegister, press.event))
		if got := e.answer(i + 1).Text; got != press.want {
			t.Errorf("press %d was answered %q, want %q", i+1, got, press.want)
		}
	}
	stop()
}

// The organizer can call an event off between the seat being given and the bot
// reading it back.
func TestNoTicketForAnEventCalledOffRightAfterRegistering(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	// Deferred, so it runs as the registration commits.
	e.exec(`
		CREATE FUNCTION call_off() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN UPDATE events SET cancelled_at = now() WHERE id = NEW.event_id; RETURN NULL; END $$`)
	e.exec(`
		CREATE CONSTRAINT TRIGGER call_off AFTER INSERT ON registrations
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION call_off()`)
	stop := e.start()

	e.press(dana, data(t, telegram.ActionRegister, event))
	expect(t, e.reply(dana), "editMessageText", says("This event was called off."), "Open on the website")
	if got := e.answer(1).Text; got != "This event was called off" {
		t.Errorf("the press was answered %q", got)
	}
	stop()
	e.nothingMore(dana)
}

func TestPressingRegisterTwiceSendsOneTicket(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	stop := e.start()

	for range 2 {
		e.press(dana, data(t, telegram.ActionRegister, event))
	}
	eventually(t, "both presses", func() bool { return len(e.saidTo(dana.ID)) >= 3 })
	stop()

	if n := len(e.fake.Calls("sendPhoto")); n != 1 {
		t.Errorf("%d tickets", n)
	}
	if n := len(e.fake.Calls("answerCallbackQuery")); n != 2 {
		t.Errorf("%d presses answered", n)
	}
	if n := e.number(`SELECT count(*) FROM registrations`); n != 1 {
		t.Errorf("%d registrations", n)
	}
}

func TestAnOldRegisterButton(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	already := e.event("Already", 3, day)
	e.register(already, dana)
	started := e.event("Started", 3, day)
	e.begin(started, time.Minute)
	off := e.event("Off", 3, day)
	e.callOff(off)
	stop := e.start()

	e.press(dana, data(t, telegram.ActionRegister, already))
	expect(t, e.reply(dana), "editMessageText", says("<b>You have a seat</b>"),
		"Show my QR code", "Give up my seat", "Open on the website")

	e.press(dana, data(t, telegram.ActionRegister, started))
	expect(t, e.reply(dana), "editMessageText", says("Registration closed when the event started."),
		"Open on the website")

	e.press(dana, data(t, telegram.ActionRegister, off))
	expect(t, e.reply(dana), "editMessageText", says("This event was called off."), "Open on the website")

	e.press(dana, data(t, telegram.ActionRegister, uuid.New()))
	expect(t, e.reply(dana), "sendMessage", says(noEventText))

	stop()
	e.nothingMore(dana)
	if strings.Contains(e.logs.String(), `"level":"ERROR"`) {
		t.Errorf("an old button is not an error: %s", e.logs)
	}
}

func TestShowMyQRCode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	mine := e.event("Mine", 3, day)
	e.register(mine, dana)
	inLine := e.event("Waiting", 1, day)
	e.register(inLine, aru)
	e.register(inLine, dana)
	other := e.event("Not mine", 3, day)
	off := e.event("Off", 3, day)
	e.register(off, dana)
	e.callOff(off)
	running := e.event("Running", 3, day)
	e.register(running, dana)
	e.begin(running, time.Hour)
	over := e.event("Over", 3, day)
	e.register(over, dana)
	e.begin(over, 7*time.Hour)
	e.start()
	show := func(event uuid.UUID) { e.press(dana, data(t, telegram.ActionTicket, event)) }

	show(mine)
	ticket := e.reply(dana)
	expect(t, ticket, "sendPhoto", says("You have a seat."), "I can't come")
	if got := decodeQR(t, ticket.Photo); got != e.ticketCode(mine, dana) {
		t.Errorf("the QR code says %q", got)
	}
	show(running)
	expect(t, e.reply(dana), "sendPhoto", says("<b>Running</b>"))

	e.checkIn(mine, dana)
	show(mine)
	came := e.reply(dana)
	expect(t, came, "sendPhoto", says("You're checked in."))
	if strings.Contains(came.Text, atTheDoor) {
		t.Errorf("%q", came.Text)
	}

	for event, want := range map[uuid.UUID]string{
		inLine:     "You're 1st in line for <b>Waiting</b>, so there's no ticket yet.",
		other:      "You're not registered for <b>Not mine</b>.",
		off:        "<b>Off</b> was called off.",
		over:       "<b>Over</b> is over, so its ticket is no longer shown.",
		uuid.New(): noEventText,
	} {
		show(event)
		got := e.reply(dana)
		expect(t, got, "sendMessage", nil)
		if got.Text != want {
			t.Errorf("%q, want %q", got.Text, want)
		}
	}
}

func TestGivingUpASeatAsksFirstAndPassesItOn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 1, day)
	e.register(event, dana)
	e.register(event, aru)
	stop := e.start()

	e.say(dana, "/my")
	ticket := e.reply(dana)

	e.tap(dana, ticket, "I can't come")
	question := e.reply(dana)
	want := "<b>Give up your seat?</b>\n\n<b>Blitz night</b>\n" + e.when(event) +
		"\n\nThe seat goes to the next person in line at once.\nIf you register again you may have to wait in line."
	if question.Text != want {
		t.Errorf("%q, want %q", question.Text, want)
	}
	expect(t, question, "sendMessage", nil, "Give up my seat", "Keep my seat")
	if e.status(event, dana) != "confirmed" {
		t.Fatal("asking gave the seat up")
	}

	e.tap(dana, question, "Keep my seat")
	expect(t, e.reply(dana), "editMessageText", says("You still have your seat for <b>Blitz night</b>."))
	if e.status(event, dana) != "confirmed" || e.status(event, aru) != "waitlisted" {
		t.Fatal("keeping changed something")
	}

	e.tap(dana, ticket, "I can't come")
	e.tap(dana, e.reply(dana), "Give up my seat")
	done := e.reply(dana)
	expect(t, done, "editMessageText", nil)
	want = "You're not registered for <b>Blitz night</b> any more.\nThe QR code you had for it no longer works."
	if done.Text != want {
		t.Errorf("%q, want %q", done.Text, want)
	}
	if e.status(event, dana) != "" || e.status(event, aru) != "confirmed" {
		t.Errorf("Dana is %q and Aruzhan %q", e.status(event, dana), e.status(event, aru))
	}
	if n := e.number(`SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id
		WHERE n.kind = 'seat_promoted' AND u.telegram_id = $1`, aru.ID); n != 1 {
		t.Error("nobody will tell the next in line")
	}

	// The same yes arriving once more does no harm.
	e.press(dana, data(t, telegram.ActionGiveUp, event))
	expect(t, e.reply(dana), "editMessageText", says("You're not registered for <b>Blitz night</b>."))
	stop()
	e.nothingMore(dana)
}

func TestGivingUpWhenNobodyWaits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	e.register(event, dana)
	e.start()

	e.say(dana, link(event))
	e.tap(dana, e.reply(dana), "Give up my seat")
	question := e.reply(dana)
	expect(t, question, "sendMessage", says("The seat goes to the next person who registers."),
		"Give up my seat", "Keep my seat")
	e.tap(dana, question, "Give up my seat")
	expect(t, e.reply(dana), "editMessageText", says("any more."))
	if e.status(event, dana) != "" {
		t.Error("still registered")
	}
}

func TestLeavingTheLine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 1, day)
	e.register(event, aru)
	e.register(event, dana)
	e.start()

	e.say(dana, "/my")
	e.tap(dana, e.reply(dana), "Leave the line")
	question := e.reply(dana)
	expect(t, question, "sendMessage",
		says("<b>Leave the line?</b>", "If you register again you start at the back of the line."),
		"Leave the line", "Stay in line")

	e.tap(dana, question, "Stay in line")
	expect(t, e.reply(dana), "editMessageText", says("You're still in line for <b>Blitz night</b>."))
	if e.status(event, dana) != "waitlisted" {
		t.Fatal("staying changed something")
	}

	e.tap(dana, question, "Leave the line")
	got := e.reply(dana)
	if want := "You left the line. You're not registered for <b>Blitz night</b> any more."; got.Text != want {
		t.Errorf("%q, want %q", got.Text, want)
	}
	if e.status(event, dana) != "" || e.status(event, aru) != "confirmed" {
		t.Error("wrong one left")
	}
}

// The bot looks before it cancels, and the two can disagree.
func TestSomethingThatChangesWhileGivingUp(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ change, want string }{
		"checked in": {
			`UPDATE registrations SET checked_in_at = now() WHERE event_id = $1`,
			"You're already checked in, so the seat stays yours.",
		},
		"started": {
			`UPDATE events SET starts_at = now() - interval '1 minute' WHERE id = $1`,
			"<b>Blitz night</b> has started, so it's too late to give up your seat.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			event := e.event("Blitz night", 3, day)
			e.register(event, dana)
			e.start()

			// Holds the cancel back after the bot has looked, and changes things.
			tx, err := e.pool.Begin(e.ctx)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = tx.Rollback(e.ctx) })
			if _, err := tx.Exec(e.ctx, `SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, event); err != nil {
				t.Fatal(err)
			}
			e.press(dana, data(t, telegram.ActionGiveUp, event))
			eventually(t, "the cancel to wait", func() bool { return e.waiting() == 1 })
			if _, err := tx.Exec(e.ctx, c.change, event); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(e.ctx); err != nil {
				t.Fatal(err)
			}

			if got := e.reply(dana).Text; got != c.want {
				t.Errorf("%q, want %q", got, c.want)
			}
			if e.status(event, dana) != "confirmed" {
				t.Error("the seat is gone")
			}
		})
	}
}

// "Leave the line" must not throw away a seat that came up after the question.
func TestASeatThatCameUpMeanwhileIsNotGivenAwayByAnOldAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 1, day)
	e.register(event, aru)
	e.register(event, dana)
	e.start()

	e.press(dana, data(t, telegram.ActionCancel, event))
	question := e.reply(dana)
	if err := e.booking.CancelRegistration(e.ctx, event, e.user(aru)); err != nil {
		t.Fatal(err)
	}

	e.tap(dana, question, "Leave the line")
	expect(t, e.reply(dana), "editMessageText", says("<b>Give up your seat?</b>"),
		"Give up my seat", "Keep my seat")
	if e.status(event, dana) != "confirmed" {
		t.Error("the seat is gone")
	}
}

func TestOldGiveUpButtonsGetAClearAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := e.event("Not mine", 3, day)
	started := e.event("Started", 3, day)
	e.register(started, dana)
	e.begin(started, time.Minute)
	startedInLine := e.event("Started waiting", 1, day)
	e.register(startedInLine, aru)
	e.register(startedInLine, dana)
	e.begin(startedInLine, time.Minute)
	off := e.event("Off", 3, day)
	e.register(off, dana)
	e.callOff(off)
	came := e.event("Came", 3, day)
	e.register(came, dana)
	e.checkIn(came, dana)
	stop := e.start()
	before := e.number(`SELECT count(*) FROM registrations WHERE status = 'cancelled'`)

	for event, want := range map[uuid.UUID]string{
		other:         "You're not registered for <b>Not mine</b>.",
		started:       "<b>Started</b> has started, so it's too late to give up your seat.",
		startedInLine: "<b>Started waiting</b> has started, so the line is closed.",
		off:           "<b>Off</b> was called off.",
		came:          "You're already checked in, so the seat stays yours.",
		uuid.New():    noEventText,
	} {
		for _, action := range []telegram.Action{
			telegram.ActionCancel, telegram.ActionGiveUp, telegram.ActionLeave, telegram.ActionKeep,
		} {
			e.press(dana, data(t, action, event))
			if got := e.reply(dana).Text; got != want {
				t.Errorf("%s: %q, want %q", action, got, want)
			}
		}
	}
	stop()
	if after := e.number(`SELECT count(*) FROM registrations WHERE status = 'cancelled'`); after != before {
		t.Error("an old button cancelled something")
	}
	if strings.Contains(e.logs.String(), `"level":"ERROR"`) {
		t.Errorf("an old button is not an error: %s", e.logs)
	}
}

func TestButtonDataThatIsNotOurs(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.start()

	for _, forged := range []string{"", "register", "register:1", "delete:" + strings.Repeat("0", 32)} {
		e.press(dana, forged)
		if got := e.reply(dana).Text; got != oldButtonText {
			t.Errorf("%q: %q", forged, got)
		}
	}
}

// Telegram may no longer show the bot the message a button is under. It can't be
// changed then, so the answer is a new message.
func TestAButtonUnderAMessageTelegramNoLongerShows(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 3, day)
	e.register(event, dana)
	e.start()

	e.fake.Inject(&models.Update{CallbackQuery: &models.CallbackQuery{
		ID: "old", From: dana, Data: data(t, telegram.ActionKeep, event),
		Message: models.MaybeInaccessibleMessage{
			Type: models.MaybeInaccessibleMessageTypeInaccessibleMessage,
			InaccessibleMessage: &models.InaccessibleMessage{
				Chat: models.Chat{ID: dana.ID, Type: models.ChatTypePrivate}, MessageID: 7,
			},
		},
	}})
	expect(t, e.reply(dana), "sendMessage", says("You still have your seat"))
}

// The notifier's own message, delivered by the notifier itself.
func TestTheNotifiersICantComeButton(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event("Blitz night", 1, day)
	e.register(event, dana)
	e.register(event, aru)
	e.start()

	// A Redis database that no other package's tests use.
	const redisDB = 8
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6381", DB: redisDB})
	t.Cleanup(func() { _ = rdb.Close() })
	flush := func() {
		if err := rdb.FlushDB(context.Background()).Err(); err != nil {
			t.Errorf("Redis: %v", err)
		}
	}
	flush()
	t.Cleanup(flush)

	client, err := telegram.NewBot(testToken, e.fake.URL)
	if err != nil {
		t.Fatal(err)
	}
	cfg := notifier.Config{
		RedisAddr: "127.0.0.1:6381", RedisDB: redisDB, Bot: client, Location: e.cfg.Location,
		Logger: e.cfg.Logger, PollInterval: 10 * time.Millisecond,
	}
	queue := notifier.NewQueue(cfg)
	t.Cleanup(func() { _ = queue.Close() })
	worker := notifier.NewWorker(cfg)
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(worker.Stop)

	startsAt := time.Now().Add(day)
	if _, err := queue.Add(e.ctx, &notifierv1.SendRequest{
		Id: "a-reminder", ChatId: dana.ID, ExpiresAt: timestamppb.New(startsAt),
		Event: &notifierv1.Event{
			Id: event.String(), Title: "Blitz night", Location: "Room 101", ClubName: "Chess Club",
			StartsAt: timestamppb.New(startsAt),
		},
		Message: &notifierv1.SendRequest_EventReminder{
			EventReminder: &notifierv1.EventReminder{TicketCode: e.ticketCode(event, dana)},
		},
	}); err != nil {
		t.Fatal(err)
	}

	reminder := e.reply(dana)
	expect(t, reminder, "sendPhoto", says("Your event is"), "I can't come")
	e.tap(dana, reminder, "I can't come")
	question := e.reply(dana)
	expect(t, question, "sendMessage", says("<b>Give up your seat?</b>"), "Give up my seat", "Keep my seat")
	e.tap(dana, question, "Give up my seat")
	expect(t, e.reply(dana), "editMessageText", says("any more."))
	if e.status(event, dana) != "" || e.status(event, aru) != "confirmed" {
		t.Error("the seat did not move to the next in line")
	}
}
