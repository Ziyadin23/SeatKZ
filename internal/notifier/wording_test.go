package notifier

import (
	"html"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"google.golang.org/protobuf/types/known/timestamppb"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
)

func TestEveryKindIsDeliveredAsWritten(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.start()

	tomorrow := timestamppb.New(time.Now().Add(24 * time.Hour))
	soon := reminder("reminder-tomorrow", 3)
	soon.Event.StartsAt, soon.ExpiresAt = tomorrow, tomorrow

	// Another event, or whatever is still waiting about the first one would be dropped.
	off := cancelled("cancelled", 5)
	off.Event.Id = "0d9b7a55-3c14-4a8e-b0c2-6e1f8d2a4b90"

	const details = "<b>Chess night</b>\nThursday 26 December, 18:00\nRoom 101"
	ticketEnding := "Show this code at the door. If you can't come, give your seat to the next person."
	cases := []struct {
		req    *notifierv1.SendRequest
		method string
		text   string
		ticket bool
	}{
		{promoted("promoted", 1), "sendPhoto",
			"A seat opened up and it's yours.\n\n" + details + "\nChess Club\n\nShow this code at the door.", true},
		{reminder("reminder", 2), "sendPhoto",
			"Your event is on Thursday 26 December.\n\n" + details + "\n\n" + ticketEnding, true},
		{soon, "sendPhoto",
			"Your event is tomorrow.\n\n<b>Chess night</b>\n" +
				tomorrow.AsTime().In(almaty(t)).Format("Monday 2 January, 15:04") + "\nRoom 101\n\n" + ticketEnding, true},
		{changed("changed", 4), "sendMessage",
			"The time or place changed.\n\n" + details + "\nChess Club", false},
		{off, "sendMessage",
			"This event is off.\n\n<b>Chess night</b>\nIt would have been on Thursday 26 December, 18:00.", false},
	}
	for _, c := range cases {
		e.add(c.req)
	}
	e.waitIdle()

	sent := map[int64]int{}
	calls := e.fake.Sent()
	for i, call := range calls {
		sent[call.ChatID] = i
	}
	if len(calls) != len(cases) || len(sent) != len(cases) {
		t.Fatalf("%d messages to %d chats, want %d", len(calls), len(sent), len(cases))
	}
	for _, c := range cases {
		call := calls[sent[c.req.ChatId]]
		t.Run(c.req.Id, func(t *testing.T) {
			if call.Method != c.method || call.ParseMode != "HTML" {
				t.Errorf("%s with parse mode %q", call.Method, call.ParseMode)
			}
			if call.Text != c.text {
				t.Errorf("text:\n%s\nwant:\n%s", call.Text, c.text)
			}
			if !c.ticket {
				if len(call.Buttons) != 0 || call.Photo != nil {
					t.Errorf("unexpected button or photo: %v", call.Buttons)
				}
				return
			}
			if len(call.Buttons) != 1 || len(call.Buttons[0]) != 1 ||
				call.Buttons[0][0].Text != "I can't come" || call.Buttons[0][0].CallbackData != cancelBtn {
				t.Errorf("buttons: %+v", call.Buttons)
			}
			if got := decodeQR(t, call.Photo); got != ticket {
				t.Errorf("the QR code holds %q, want %q", got, ticket)
			}
		})
	}
}

func compositions(t *testing.T, edit func(*notifierv1.SendRequest), now time.Time) []message {
	t.Helper()
	var out []message
	for _, req := range []*notifierv1.SendRequest{
		promoted("a", 1), reminder("b", 1), changed("c", 1), cancelled("d", 1),
	} {
		edit(req)
		msg, err := compose(req, now, almaty(t))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, msg)
	}
	return out
}

func TestTextFromOutsideIsEscaped(t *testing.T) {
	const nasty = `<b>Chess & "Go"</b>`
	msgs := compositions(t, func(req *notifierv1.SendRequest) {
		req.Event.Title, req.Event.Location, req.Event.ClubName = nasty, "Room <1>", "A & B"
	}, time.Now())
	for _, msg := range msgs {
		if !strings.Contains(msg.text, "<b>&lt;b&gt;Chess &amp; &quot;Go&quot;&lt;/b&gt;</b>") {
			t.Errorf("title not escaped:\n%s", msg.text)
		}
		// Our own pair of tags is the only markup left.
		if strings.Count(msg.text, "<") != 2 || strings.Contains(msg.text, "A & B") {
			t.Errorf("markup from outside got through:\n%s", msg.text)
		}
	}
}

// Telegram counts a caption's length after reading the markup, in UTF-16 units.
func visibleLength(s string) int {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "<b>", ""), "</b>", "")
	return len(utf16.Encode([]rune(html.UnescapeString(s))))
}

func TestCaptionsFitTelegramsLimit(t *testing.T) {
	// Characters that take two units each are the worst case, and every field is
	// given more than the database would allow.
	long := strings.Repeat("\U00020000", 5000)
	msgs := compositions(t, func(req *notifierv1.SendRequest) {
		// The longest date there is.
		req.Event.StartsAt = timestamppb.New(time.Date(2026, 9, 30, 17, 59, 0, 0, time.UTC))
		req.Event.Title, req.Event.Location, req.Event.ClubName = long, long, long
	}, time.Now())
	for _, msg := range msgs {
		if n := visibleLength(msg.text); n > 1024 {
			t.Errorf("%d characters:\n%.200s", n, msg.text)
		}
	}
	// The longest title and location the database accepts are not cut.
	full := strings.Repeat("t", 120)
	where := strings.Repeat("w", 200)
	for _, msg := range compositions(t, func(req *notifierv1.SendRequest) {
		req.Event.Title, req.Event.Location = full, where
	}, time.Now()) {
		if !strings.Contains(msg.text, full) || strings.Contains(msg.text, "…") {
			t.Errorf("a value within the limits was cut:\n%s", msg.text)
		}
	}
}

func TestTomorrowIsJudgedInTheDisplayZone(t *testing.T) {
	// The event is on Thursday 26 December at 18:00 in Almaty, five hours ahead of UTC.
	for now, want := range map[time.Time]string{
		// Wednesday 25th, just after midnight in Almaty; still the 24th in UTC.
		time.Date(2030, 12, 24, 19, 30, 0, 0, time.UTC): "Your event is tomorrow.",
		time.Date(2030, 12, 25, 18, 30, 0, 0, time.UTC): "Your event is tomorrow.",
		// Already the 26th there, though the 25th in UTC.
		time.Date(2030, 12, 25, 19, 30, 0, 0, time.UTC): "Your event is on Thursday 26 December.",
		time.Date(2030, 12, 24, 18, 30, 0, 0, time.UTC): "Your event is on Thursday 26 December.",
	} {
		msg, err := compose(reminder("a", 1), now, almaty(t))
		if err != nil {
			t.Fatal(err)
		}
		if first, _, _ := strings.Cut(msg.text, "\n"); first != want {
			t.Errorf("at %v: %q, want %q", now.In(almaty(t)), first, want)
		}
	}
}

func TestNoClubNameLeavesNoEmptyLine(t *testing.T) {
	req := promoted("a", 1)
	req.Event.ClubName = ""
	msg, err := compose(req, time.Now(), almaty(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg.text, "Room 101\n\nShow this code") {
		t.Errorf("text:\n%s", msg.text)
	}
}
