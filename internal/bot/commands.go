package bot

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

const (
	// How many upcoming events one message lists.
	listed = 10
	// How many of a student's registrations /my sends.
	maxTickets = 5
)

// start answers /start. The payload is what follows it in a link that a club
// shared.
func (b *Bot) start(ctx context.Context, v *visit, payload string) error {
	if payload == "" {
		return b.list(ctx, v, introText)
	}
	if id, ok := linkedEvent(payload); ok {
		v.event = id
		e, err := b.event(ctx, v, id)
		if err == nil {
			return b.sendEvent(ctx, v, e)
		}
		if !errors.Is(err, booking.ErrEventNotFound) {
			return err
		}
	}
	v.outcome = "bad_link"
	return b.list(ctx, v, badLinkText)
}

// linkedEvent reads the "e_<32 hex digits>" of a shared link.
func linkedEvent(payload string) (uuid.UUID, bool) {
	digits, ok := strings.CutPrefix(payload, "e_")
	if !ok || len(digits) != 32 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(digits)
	return id, err == nil
}

// list sends the next upcoming events, under intro if there is one.
func (b *Bot) list(ctx context.Context, v *visit, intro string) error {
	var events []booking.Event
	var next *booking.Position
	err := b.whileBusy(ctx, func() (err error) {
		events, next, err = b.cfg.Booking.UpcomingEvents(ctx, v.user.ID, booking.Position{}, listed)
		return err
	})
	if err != nil {
		return err
	}
	return b.send(ctx, v.chat, b.listMessage(intro, events, next != nil))
}

// mine sends the student's tickets and places in line.
func (b *Bot) mine(ctx context.Context, v *visit) error {
	var events []booking.Event
	err := b.whileBusy(ctx, func() (err error) {
		events, err = b.cfg.Booking.MyEvents(ctx, v.user.ID)
		return err
	})
	if err != nil {
		return err
	}
	cutoff, err := b.ticketCutoff(ctx)
	if err != nil {
		return err
	}
	events = slices.DeleteFunc(events, func(e booking.Event) bool { return !e.StartsAt.After(cutoff) })
	// MyEvents puts what has started after what hasn't; here the time decides.
	slices.SortStableFunc(events, func(a, c booking.Event) int { return a.StartsAt.Compare(c.StartsAt) })

	if len(events) == 0 {
		return b.send(ctx, v.chat, message{text: noTicketsText})
	}
	if len(events) > maxTickets {
		if err := b.send(ctx, v.chat, b.moreTicketsMessage(len(events))); err != nil {
			return err
		}
		events = events[:maxTickets]
	}
	// The soonest goes last, so that it is at the bottom of the chat, where
	// people look when they are at the door.
	for _, e := range slices.Backward(events) {
		m, err := b.myMessage(e)
		if err != nil {
			return err
		}
		if err := b.send(ctx, v.chat, m); err != nil {
			return err
		}
	}
	return nil
}

// name shows or changes the name that organizers see.
func (b *Bot) name(ctx context.Context, v *visit, name string) error {
	if name == "" {
		return b.send(ctx, v.chat, message{text: currentName(v.user.Name)})
	}
	user, err := b.cfg.Accounts.Rename(ctx, v.user.ID, name)
	if errors.Is(err, accounts.ErrInvalidName) {
		v.outcome = "invalid_name"
		return b.send(ctx, v.chat, message{text: badNameText})
	}
	if err != nil {
		return err
	}
	return b.send(ctx, v.chat, message{text: newName(user.Name)})
}

// ticketCutoff is the earliest start whose ticket is still shown. Events have no
// end and people arrive late, so, as on the website, a ticket stays for six
// hours after the start. The database's clock decides, as everywhere.
func (b *Bot) ticketCutoff(ctx context.Context) (time.Time, error) {
	var cutoff time.Time
	err := b.cfg.Pool.QueryRow(ctx, `SELECT now() - interval '6 hours'`).Scan(&cutoff)
	return cutoff, err
}
