// Every word a student receives from the notifier is in this file. The text is
// in Telegram's HTML parse mode, so whatever comes from outside is escaped.
package notifier

import (
	"errors"
	"fmt"
	"strings"
	"time"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

const cantComeLabel = "I can't come"

// message is what one Telegram call will carry.
type message struct {
	text   string
	qr     []byte // the ticket as a PNG; the text is then the photo's caption
	button string // callback data for "I can't come", if the message has it
}

// compose writes the message as of now, which decides whether an event is
// still "tomorrow".
func compose(req *notifierv1.SendRequest, now time.Time, loc *time.Location) (message, error) {
	event := req.GetEvent()
	startsAt := event.GetStartsAt().AsTime()
	title := "<b>" + field(event.GetTitle(), 120) + "</b>"
	when := telegram.When(startsAt, loc)
	where := field(event.GetLocation(), 200)
	club := field(event.GetClubName(), 80)

	switch m := req.GetMessage().(type) {
	case *notifierv1.SendRequest_SeatPromoted:
		return withTicket(m.SeatPromoted.GetTicketCode(), event.GetId(), paragraphs(
			"A seat opened up and it's yours.",
			lines(title, when, where, club),
			"Show this code at the door.",
		))

	case *notifierv1.SendRequest_EventReminder:
		first := "Your event is on " + telegram.Day(startsAt, loc) + "."
		if telegram.Day(startsAt, loc) == telegram.Day(now.In(loc).AddDate(0, 0, 1), loc) {
			first = "Your event is tomorrow."
		}
		return withTicket(m.EventReminder.GetTicketCode(), event.GetId(), paragraphs(
			first,
			lines(title, when, where),
			"Show this code at the door. If you can't come, give your seat to the next person.",
		))

	case *notifierv1.SendRequest_EventChanged:
		return message{text: paragraphs(
			"The time or place changed.",
			lines(title, when, where, club),
		)}, nil

	case *notifierv1.SendRequest_EventCancelled:
		return message{text: paragraphs(
			"This event is off.",
			lines(title, "It would have been on "+when+"."),
		)}, nil
	}
	return message{}, errors.New("unknown kind of message")
}

func withTicket(ticketCode, eventID, text string) (message, error) {
	qr, err := telegram.QR(ticketCode)
	if err != nil {
		return message{}, err
	}
	button, err := telegram.ButtonData(telegram.ActionCancel, eventID)
	if err != nil {
		return message{}, fmt.Errorf("button: %w", err)
	}
	return message{text: text, qr: qr, button: button}, nil
}

// field prepares a value from outside. It is cut to the length the database
// allows, so that a caption can never pass Telegram's limit of 1024 characters.
func field(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit-1]) + "…"
	}
	return telegram.Escape(s)
}

func paragraphs(parts ...string) string { return strings.Join(parts, "\n\n") }

// lines joins the values that are there.
func lines(values ...string) string {
	var kept []string
	for _, v := range values {
		if v != "" {
			kept = append(kept, v)
		}
	}
	return strings.Join(kept, "\n")
}
