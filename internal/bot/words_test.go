package bot

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

func newEvent(title string, capacity int, description string) booking.NewEvent {
	return booking.NewEvent{
		Title: title, Capacity: capacity, Description: description, StartsAt: time.Now().Add(day),
	}
}

// longest is exactly n characters, among them ones that need escaping, take two
// places in Telegram's count, or are Kazakh.
func longest(prefix string, n int) string {
	s := []rune(prefix + strings.Repeat(`<&">Әғқ🎉`, n))
	return string(s[:n])
}

// The harness refuses every message that is too long or has a broken escape, so
// what is left to check is what got cut.
func TestTheLongestFieldsStillFit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	club := e.newClub(longest("Club ", 80))
	place := longest("Place ", 200)
	publish := func(i int) booking.NewEvent {
		return booking.NewEvent{
			ClubID: club, Title: longest(fmt.Sprintf("%d ", i), 120), Location: place,
			Description: longest("D", 4000), Capacity: 1,
			StartsAt: time.Now().Add(time.Duration(i) * day),
		}
	}
	event := e.publish(publish(1))
	e.register(event, aru)
	for i := 2; i <= 11; i++ {
		e.register(e.publish(publish(i)), aru)
	}
	full := telegram.Escape(longest("1 ", 120))
	e.start()

	e.say(dana, "/events")
	list := e.reply(dana)
	if !strings.Contains(list.Text, "10. <b>") || !strings.Contains(list.Text, "…</b>") {
		t.Errorf("the list did not cut the titles: %q", list.Text)
	}

	e.say(dana, link(event))
	view := e.reply(dana)
	expect(t, view, "sendMessage", says("<b>"+full+"</b>", telegram.Escape(place)),
		"Register", "Open on the website")
	// As much of the description as there is room for.
	if n := length(visible(view.Text)); !strings.HasSuffix(view.Text, "…") || n < 4000 {
		t.Errorf("%d characters: %q", n, view.Text)
	}

	// The line, then the seat.
	e.tap(dana, view, "Register")
	e.reply(dana)
	e.say(dana, "/my")
	line := e.reply(dana)
	expect(t, line, "sendMessage", says("<b>"+full+"</b>"), "Leave the line")
	e.tap(dana, line, "Leave the line")
	expect(t, e.reply(dana), "sendMessage", says("<b>"+full+"</b>"), "Leave the line", "Stay in line")

	if err := e.booking.CancelRegistration(e.ctx, event, e.user(aru)); err != nil {
		t.Fatal(err)
	}
	e.say(dana, "/my")
	expect(t, e.reply(dana), "sendPhoto",
		says("<b>"+full+"</b>", telegram.Escape(place), telegram.Escape(longest("Club ", 80))),
		"I can't come")
}

func TestCut(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in    string
		limit int
		want  string
	}{
		{"abc", 3, "abc"},
		{"abcd", 3, "ab…"},
		{"Әғқңө", 4, "Әғқ…"},
		{"🎉🎉🎉", 6, "🎉🎉🎉"},
		{"🎉🎉🎉", 5, "🎉🎉…"},
		{"🎉🎉🎉", 4, "🎉…"},
		{"one two", 5, "one…"},
	} {
		got := cut(c.in, c.limit)
		if got != c.want || length(got) > c.limit {
			t.Errorf("cut(%q, %d) = %q, want %q", c.in, c.limit, got, c.want)
		}
	}
}

func TestNumbersAsOnTheWebsite(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{
		1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th",
		21: "21st", 102: "102nd", 111: "111th", 1001: "1,001st", 10000: "10,000th",
	} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
	e := booking.Event{Capacity: 10000, ConfirmedCount: 9999}
	if got, want := seatsSentence(e), "9,999 of 10,000 seats taken, 1 left"; got != want {
		t.Errorf("%q", got)
	}
}
