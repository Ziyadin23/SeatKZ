package bot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/telegram"
	"github.com/Ziyadin23/SeatKZ/internal/telegram/telegramtest"
)

const day = 24 * time.Hour

func TestStartSaysWhatTheBotDoesAndLists(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.start()

	e.say(dana, "/start")
	if got, want := e.reply(dana).Text, introText+"\n\n"+noEventsText; got != want {
		t.Errorf("with no events: %q, want %q", got, want)
	}

	event := e.event("Blitz night", 2, day)
	e.say(dana, "/start")
	want := introText + "\n\n<b>Upcoming events</b>\n\n1. <b>Blitz night</b>\n" + e.when(event) + "\nRoom 101\n2 seats left"
	got := e.reply(dana)
	if got.Text != want {
		t.Errorf("%q, want %q", got.Text, want)
	}
	expect(t, got, "sendMessage", nil, "1. Blitz night")

	if n := e.number(`SELECT count(*) FROM users WHERE telegram_id = $1 AND name = 'Dana Seitkali'
		AND telegram_username = 'dana_s'`, dana.ID); n != 1 {
		t.Error("the person was not created from their Telegram profile")
	}
}

func TestEventsSaysSeatsLineAndWhetherImIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	free := e.event("Free one", 3, 1*day)
	e.register(free, aru)
	full := e.event("Full one", 1, 2*day)
	e.register(full, aru)
	lined := e.event("Lined one", 1, 3*day)
	e.register(lined, aru)
	e.register(lined, models.User{ID: 300, FirstName: "Timur"})
	mine := e.event("Mine", 5, 4*day)
	e.register(mine, dana)
	inLine := e.event("Waiting", 1, 5*day)
	e.register(inLine, aru)
	e.register(inLine, dana)
	came := e.event("Early door", 5, 6*day)
	e.register(came, dana)
	e.checkIn(came, dana)
	e.callOff(e.event("Called off", 3, 7*day))
	e.begin(e.event("Under way", 3, 8*day), time.Minute)
	e.start()

	e.say(dana, "/events")
	got := e.reply(dana)
	block := func(n int, title string, event uuid.UUID, rest string) string {
		return fmt.Sprintf("%d. <b>%s</b>\n%s\nRoom 101\n%s", n, title, e.when(event), rest)
	}
	want := strings.Join([]string{
		"<b>Upcoming events</b>",
		block(1, "Free one", free, "2 seats left"),
		block(2, "Full one", full, "Full"),
		block(3, "Lined one", lined, "Full, 1 in line"),
		block(4, "Mine", mine, "4 seats left\n<b>You have a seat</b>"),
		block(5, "Waiting", inLine, "Full, 1 in line\n<b>You're 1st in line</b>"),
		block(6, "Early door", came, "4 seats left\n<b>You're checked in</b>"),
	}, "\n\n")
	if got.Text != want {
		t.Errorf("got:\n%s\nwant:\n%s", got.Text, want)
	}
	expect(t, got, "sendMessage", nil,
		"1. Free one", "2. Full one", "3. Lined one", "4. Mine", "5. Waiting", "6. Early door")
}

func TestMoreThanTenEventsLinkToTheWebsite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := 1; i <= 11; i++ {
		e.event(fmt.Sprintf("Event %d", i), 3, time.Duration(i)*day)
	}
	stop := e.start()

	e.say(dana, "/events")
	got := e.reply(dana)
	if !strings.Contains(got.Text, "10. <b>Event 10</b>") || strings.Contains(got.Text, "Event 11") ||
		!strings.HasSuffix(got.Text, "There are more on the website.") {
		t.Errorf("%q", got.Text)
	}
	if n := len(got.Buttons); n != 11 || got.Buttons[10][0].URL != "https://seatkz.example/" {
		t.Errorf("want ten events and a link, got %q", labels(got))
	}
	stop()

	// Telegram would refuse the whole message over a link to a local address.
	e.cfg.PublicURL = &url.URL{Scheme: "http", Host: "localhost:5173"}
	e.start()
	e.say(dana, "/events")
	got = e.reply(dana)
	if len(got.Buttons) != 10 || !strings.HasSuffix(got.Text, "There are more on the website.") {
		t.Errorf("%q with %q", got.Text, labels(got))
	}
	e.tap(dana, got, "1. Event 1")
	expect(t, e.reply(dana), "sendMessage", says("<b>Event 1</b>"), "Register")
}

func TestASharedLinkOpensItsEvent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := models.User{ID: 300, FirstName: "Timur"}

	free := e.publish(newEvent("Free one", 3, "Bring a board.\nSnacks & <drinks>."))
	full := e.event("Full one", 1, day)
	e.register(full, aru)
	lined := e.event("Long line", 1, day)
	e.register(lined, aru)
	e.register(lined, other)
	mine := e.event("Mine", 2, day)
	e.register(mine, dana)
	inLine := e.event("Waiting", 1, day)
	e.register(inLine, aru)
	e.register(inLine, dana)
	came := e.event("Early door", 5, day)
	e.register(came, dana)
	e.checkIn(came, dana)

	started := e.event("Started", 3, day)
	e.begin(started, time.Hour)
	startedMine := e.event("Started mine", 3, day)
	e.register(startedMine, dana)
	e.begin(startedMine, 5*time.Hour)
	startedInLine := e.event("Started waiting", 1, day)
	e.register(startedInLine, aru)
	e.register(startedInLine, dana)
	e.begin(startedInLine, time.Hour)
	over := e.event("Long over", 3, day)
	e.register(over, dana)
	e.begin(over, 7*time.Hour)
	off := e.event("Called off", 3, day)
	e.register(off, dana)
	e.callOff(off)
	e.start()

	const web = "Open on the website"
	for _, c := range []struct {
		event   uuid.UUID
		says    []string
		buttons []string
	}{
		{free, says("<b>Free one</b>\nChess Club\n", "\nRoom 101\n\n0 of 3 seats taken, 3 left\n\n",
			"Bring a board.\nSnacks &amp; &lt;drinks&gt;."), []string{"Register", web}},
		{full, says("1 of 1 seat taken, none left\nRegistering puts you in line."), []string{"Register", web}},
		{lined, says("1 of 1 seat taken, none left, 1 in line\nRegistering puts you in line."), []string{"Register", web}},
		{mine, says("1 of 2 seats taken, 1 left\n<b>You have a seat</b>"),
			[]string{"Show my QR code", "Give up my seat", web}},
		{inLine, says("<b>You're 1st in line</b>\n" + botTellsYou), []string{"Leave the line", web}},
		{came, says("<b>You're checked in</b>"), []string{"Show my QR code", web}},
		{started, says("0 of 3 seats taken, 3 left\nRegistration closed when the event started."), []string{web}},
		{startedMine, says("<b>You have a seat</b>"), []string{"Show my QR code", web}},
		{startedInLine, says("<b>You're 1st in line</b>\n" + lineClosed), []string{web}},
		{over, says("<b>You have a seat</b>"), []string{web}},
		{off, says("\n\n<b>This event was called off.</b>"), []string{web}},
	} {
		e.say(dana, link(c.event))
		got := e.reply(dana)
		expect(t, got, "sendMessage", c.says, c.buttons...)
		if c.event == off && strings.Contains(got.Text, "seats taken") {
			t.Errorf("a called off event shows seats: %q", got.Text)
		}
		if len(got.Buttons) == 0 {
			continue
		}
		last := got.Buttons[len(got.Buttons)-1][0]
		if want := "https://seatkz.example/events/" + c.event.String(); last.URL != want {
			t.Errorf("website button goes to %q, want %q", last.URL, want)
		}
	}

	hex := strings.ReplaceAll(free.String(), "-", "")
	for _, payload := range []string{
		"e_" + strings.Repeat("0", 32), "e_", "e_nonsense", "e_" + hex[:31], "e_" + hex + "0",
		"e_" + free.String(), "e_" + strings.Repeat("g", 32), "promo",
	} {
		e.say(dana, "/start "+payload)
		got := e.reply(dana)
		if !strings.HasPrefix(got.Text, badLinkText+"\n\n<b>Upcoming events</b>") {
			t.Errorf("/start %s: %q", payload, got.Text)
		}
	}
}

func TestMyShowsTicketsAndPlacesWithTheSoonestLast(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	seat := e.event("Tomorrow", 3, 1*day)
	e.register(seat, dana)
	line := e.event("Later", 1, 2*day)
	e.register(line, aru)
	e.register(line, dana)
	off := e.event("Off", 3, 3*day)
	e.register(off, dana)
	e.callOff(off)
	running := e.event("Running", 3, day)
	e.register(running, dana)
	e.begin(running, 5*time.Hour)
	over := e.event("Over", 3, day)
	e.register(over, dana)
	e.begin(over, 7*time.Hour)
	closed := e.event("Closed", 1, day)
	e.register(closed, aru)
	e.register(closed, dana)
	e.begin(closed, time.Hour)
	e.start()

	e.say(dana, "/my")

	expect(t, e.reply(dana), "sendMessage",
		says("This event was called off.\n\n<b>Off</b>\nIt would have been on "+e.when(off)+"."))

	waiting := e.reply(dana)
	want := "You're 1st in line.\n\n<b>Later</b>\n" + e.when(line) + "\nRoom 101\nChess Club\n\n" + botTellsYou
	if waiting.Text != want {
		t.Errorf("%q, want %q", waiting.Text, want)
	}
	expect(t, waiting, "sendMessage", nil, "Leave the line")

	tomorrow := e.reply(dana)
	want = "You have a seat.\n\n<b>Tomorrow</b>\n" + e.when(seat) + "\nRoom 101\nChess Club\n\nShow this code at the door."
	if tomorrow.Text != want {
		t.Errorf("%q, want %q", tomorrow.Text, want)
	}
	expect(t, tomorrow, "sendPhoto", nil, "I can't come")
	if got := decodeQR(t, tomorrow.Photo); got != e.ticketCode(seat, dana) {
		t.Errorf("the QR code says %q", got)
	}

	missed := e.reply(dana)
	expect(t, missed, "sendMessage", says("You're 1st in line.\n\n<b>Closed</b>", lineClosed))

	// The door is open: the ticket is shown, but the seat can't be given up.
	now := e.reply(dana)
	expect(t, now, "sendPhoto", says("<b>Running</b>"))
	if got := decodeQR(t, now.Photo); got != e.ticketCode(running, dana) {
		t.Errorf("the QR code says %q", got)
	}

	e.say(dana, "/name")
	expect(t, e.reply(dana), "sendMessage", says("Organizers see you as"))
	e.nothingMore(dana)
}

func TestMyWithNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	over := e.event("Over", 3, day)
	e.register(over, dana)
	e.begin(over, 7*time.Hour)
	e.start()

	e.say(dana, "/my")
	if got := e.reply(dana).Text; got != noTicketsText {
		t.Errorf("%q", got)
	}
}

func TestMySendsAtMostFiveAndSaysSo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := 1; i <= 7; i++ {
		e.register(e.event(fmt.Sprintf("Event %d", i), 3, time.Duration(i)*day), dana)
	}
	stop := e.start()

	e.say(dana, "/my")
	note := e.reply(dana)
	expect(t, note, "sendMessage",
		says("You have 7 registrations. Here are the 5 soonest; the website has the rest."), "My tickets")
	if len(note.Buttons) == 1 && note.Buttons[0][0].URL != "https://seatkz.example/tickets" {
		t.Errorf("link to %q", note.Buttons[0][0].URL)
	}
	for i := 5; i >= 1; i-- {
		expect(t, e.reply(dana), "sendPhoto", says(fmt.Sprintf("<b>Event %d</b>", i)), "I can't come")
	}
	stop()
	e.nothingMore(dana)
}

func TestName(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.start()
	name := func() string { return e.text(`SELECT name FROM users WHERE telegram_id = $1`, dana.ID) }

	e.say(dana, "/name")
	want := "Organizers see you as <b>Dana Seitkali</b>.\n\nTo change it, send /name and the new name, for example:\n/name Aidana Serik"
	if got := e.reply(dana).Text; got != want {
		t.Errorf("%q, want %q", got, want)
	}

	e.say(dana, "/name@seatkz_test_bot   Әлия\n  <Қ> & Co ")
	if got, want := e.reply(dana).Text, "Organizers now see you as <b>Әлия &lt;Қ&gt; &amp; Co</b>."; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if name() != "Әлия <Қ> & Co" {
		t.Errorf("stored %q", name())
	}

	e.say(dana, "/name "+strings.Repeat("ң", 101))
	if got := e.reply(dana).Text; got != badNameText {
		t.Errorf("%q", got)
	}
	// A zero-width space: a name nobody at the door could read.
	e.say(dana, "/name \u200b")
	want = "A name needs something that can be seen and at most 100 characters, so nothing changed."
	if got := e.reply(dana).Text; got != want {
		t.Errorf("%q", got)
	}
	// Dana's Telegram profile does not undo the chosen name.
	e.say(dana, "/name")
	expect(t, e.reply(dana), "sendMessage", says("<b>Әлия &lt;Қ&gt; &amp; Co</b>"))
}

func TestAnythingElseGetsOneLine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.start()

	// The empty one stands for a sticker or a photo.
	for _, text := range []string{"hello", "/help", "/", "when is the next event?", ""} {
		e.say(dana, text)
		if got := e.reply(dana).Text; got != helpText {
			t.Errorf("%q: %q", text, got)
		}
	}
}

func TestGroupsAreIgnored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.cfg.inHand = 1 // so that updates are handled in order
	event := e.event("Blitz night", 3, day)
	stop := e.start()

	group := models.Chat{ID: -500, Type: models.ChatTypeSupergroup}
	stranger := models.User{ID: 900, FirstName: "Stranger"}
	e.fake.Inject(
		&models.Update{Message: &models.Message{ID: 1, Date: 1, From: &stranger, Chat: group, Text: "/start"}},
		&models.Update{Message: &models.Message{ID: 2, Date: 1, From: &stranger, Chat: group, Text: "hello"}},
		&models.Update{CallbackQuery: &models.CallbackQuery{
			ID: "from-a-group", From: stranger, Data: data(t, telegram.ActionRegister, event),
			Message: models.MaybeInaccessibleMessage{
				Type:    models.MaybeInaccessibleMessageTypeMessage,
				Message: &models.Message{ID: 3, Date: 1, Chat: group},
			},
		}},
	)
	e.say(dana, "/name")
	e.reply(dana)
	stop()

	if got := e.saidTo(group.ID); len(got) != 0 {
		t.Errorf("the bot spoke in a group: %q", got[0].Text)
	}
	if e.number(`SELECT count(*) FROM registrations`) != 0 ||
		e.number(`SELECT count(*) FROM users WHERE telegram_id = $1`, stranger.ID) != 0 {
		t.Error("a group changed something")
	}
}

// After a login on the website Telegram notes in the chat that the bot may now
// write. Answering that with "I understand..." would be odd.
func TestTelegramsOwnNotesAreIgnored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.cfg.inHand = 1
	stop := e.start()

	private := models.Chat{ID: dana.ID, Type: models.ChatTypePrivate}
	e.fake.Inject(&models.Update{Message: &models.Message{
		ID: 1, Date: 1, From: &dana, Chat: private, WriteAccessAllowed: &models.WriteAccessAllowed{},
	}})
	e.say(dana, "/name")
	expect(t, e.reply(dana), "sendMessage", says("Organizers see you as"))
	stop()
	e.nothingMore(dana)
}

func TestAPersonFromTheWebsiteIsTheSamePerson(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	web, err := e.accounts.UpsertTelegramUser(e.ctx, dana.ID, "an_old_username", "Dana")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.accounts.Rename(e.ctx, web.ID, "Aidana Serik"); err != nil {
		t.Fatal(err)
	}
	event := e.event("Blitz night", 3, day)
	e.register(event, models.User{ID: dana.ID, FirstName: "Aidana", LastName: "Serik"})
	e.start()

	e.say(dana, "/name")
	expect(t, e.reply(dana), "sendMessage", says("<b>Aidana Serik</b>"))
	e.say(dana, "/my")
	ticket := e.reply(dana)
	if got := decodeQR(t, ticket.Photo); got != e.ticketCode(event, dana) {
		t.Errorf("the QR code says %q", got)
	}
	if n := e.number(`SELECT count(*) FROM users WHERE telegram_id = $1`, dana.ID); n != 1 {
		t.Errorf("%d accounts", n)
	}
	if got := e.text(`SELECT telegram_username FROM users WHERE id = $1`, web.ID); got != "dana_s" {
		t.Errorf("username %q", got)
	}
}

func TestTheCommandMenu(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.start()

	calls, ok := e.fake.Await(10*time.Second, 1, "setMyCommands")
	if !ok {
		t.Fatal("no menu was set")
	}
	var commands []models.BotCommand
	if err := json.Unmarshal([]byte(calls[0].Fields["commands"]), &commands); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range commands {
		names = append(names, c.Command)
	}
	if strings.Join(names, " ") != "events my name" {
		t.Errorf("menu %q", names)
	}
}

func TestTheBotWorksWithoutTheMenu(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.fake.Answer("setMyCommands", telegramtest.Reply{Status: http.StatusInternalServerError})
	e.start()

	e.say(dana, "/name")
	e.reply(dana)
	if !strings.Contains(e.logs.String(), "command menu not set") {
		t.Error("the failure was not logged")
	}
}
