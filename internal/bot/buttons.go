package bot

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

// press handles a button. The message it sits under may be weeks old, so what
// it offers may no longer be true.
func (b *Bot) press(ctx context.Context, v *visit, q *models.CallbackQuery) error {
	chat, under := pressedOn(q.Message)
	if chat.Type != models.ChatTypePrivate {
		return nil
	}
	v.chat, v.under = chat.ID, under

	// Button data comes from the person's app and can be anything.
	action, id, parseErr := telegram.ParseButtonData(q.Data)
	v.kind = "button:" + string(action)
	if parseErr != nil {
		v.kind = "button:unknown"
	}
	var eventID uuid.UUID
	if parseErr == nil {
		eventID, parseErr = uuid.Parse(id)
	}
	// Only Register has an outcome to wait for.
	if parseErr != nil || action != telegram.ActionRegister {
		v.say("")
	}
	if err := b.identify(ctx, v, &q.From); err != nil {
		return err
	}
	if parseErr != nil {
		v.outcome = "unknown_button"
		return b.send(ctx, v.chat, message{text: oldButtonText})
	}
	v.event = eventID

	var err error
	switch action {
	case telegram.ActionOpen:
		err = b.open(ctx, v, eventID)
	case telegram.ActionRegister:
		err = b.register(ctx, v, eventID)
	case telegram.ActionTicket:
		err = b.ticket(ctx, v, eventID)
	case telegram.ActionCancel:
		err = b.ask(ctx, v, eventID)
	case telegram.ActionGiveUp, telegram.ActionLeave:
		err = b.giveUp(ctx, v, eventID, action)
	case telegram.ActionKeep:
		err = b.keep(ctx, v, eventID)
	}
	if errors.Is(err, booking.ErrEventNotFound) {
		v.outcome = "unknown_event"
		return b.send(ctx, v.chat, message{text: noEventText})
	}
	return err
}

// pressedOn says where the pressed button was. under is 0 if Telegram no longer
// lets the bot see the message, and so not change it either.
func pressedOn(m models.MaybeInaccessibleMessage) (chat models.Chat, under int) {
	switch {
	case m.Message != nil:
		return m.Message.Chat, m.Message.ID
	case m.InaccessibleMessage != nil:
		return m.InaccessibleMessage.Chat, 0
	}
	return models.Chat{}, 0
}

func (b *Bot) open(ctx context.Context, v *visit, eventID uuid.UUID) error {
	e, err := b.event(ctx, v, eventID)
	if err != nil {
		return err
	}
	return b.sendEvent(ctx, v, e)
}

// register takes a seat or a place in line, says which in the answer to the
// press and shows it under the button. Whoever gets a seat also gets the ticket.
func (b *Bot) register(ctx context.Context, v *visit, eventID uuid.UUID) error {
	var reg booking.Registration
	var created bool
	err := b.whileBusy(ctx, func() (err error) {
		reg, created, err = b.cfg.Booking.Register(ctx, eventID, v.user.ID, booking.ChannelTelegram)
		return err
	})
	var told string // for the answer, where reg doesn't say it
	switch {
	case errors.Is(err, booking.ErrBusy):
		// The message and its button stay, to be pressed again. The answer to the
		// press has long gone by now.
		v.outcome = "busy"
		return b.lastWord(ctx, v.chat, busyRegisterText)
	case errors.Is(err, booking.ErrEventStarted):
		v.outcome, told = "started", startedAnswer
	case errors.Is(err, booking.ErrEventCancelled):
		v.outcome, told = "called_off", calledOffAnswer
	case err != nil:
		return err
	case !created:
		v.outcome = "already_registered"
	case reg.Status == booking.StatusWaitlisted:
		v.outcome = "waitlisted"
	default:
		v.outcome = "registered"
	}
	if told == "" {
		told = standing(reg)
	}

	// Whatever happened, the message now shows how things stand.
	e, err := b.event(ctx, v, eventID)
	// Register hands back what a student already has, also for an event that has
	// since been called off. Then that is the news.
	calledOff := err == nil && e.Status == booking.EventCancelled
	if calledOff {
		told = calledOffAnswer
	}
	v.say(told)

	var m message
	if err == nil {
		m, err = b.eventMessage(ctx, e)
	}
	if err != nil {
		// Not wrapped: the registration may have been made, so the student must
		// not hear that nothing changed, as they would for a busy database.
		return fmt.Errorf("read back the registration: %v", err)
	}
	shown := b.replace(ctx, v, m)

	// Only the press that made the registration sends the ticket, so two quick
	// presses, or one that arrives again, don't send two.
	if !created || reg.Status != booking.StatusConfirmed || calledOff ||
		e.Registration == nil || e.Registration.Status != booking.StatusConfirmed {
		return shown
	}
	ticket, err := b.ticketMessage(e)
	if err != nil {
		return errors.Join(shown, err)
	}
	// Sent even if the message above couldn't be changed: the ticket matters more.
	return errors.Join(shown, b.send(ctx, v.chat, ticket))
}

// ticket answers "Show my QR code".
func (b *Bot) ticket(ctx context.Context, v *visit, eventID uuid.UUID) error {
	e, err := b.event(ctx, v, eventID)
	if err != nil {
		return err
	}
	var no string
	switch {
	case e.Status == booking.EventCancelled:
		v.outcome, no = "called_off", calledOff(e)
	case e.Registration == nil:
		v.outcome, no = "not_registered", notRegistered(e)
	case e.Registration.Status == booking.StatusWaitlisted:
		v.outcome, no = "waitlisted", noTicketInLine(e)
	default:
		shown, err := b.ticketShown(ctx, e)
		if err != nil {
			return err
		}
		if !shown {
			v.outcome, no = "over", ticketOver(e)
		}
	}
	if no != "" {
		return b.send(ctx, v.chat, message{text: no})
	}
	m, err := b.ticketMessage(e)
	if err != nil {
		return err
	}
	return b.send(ctx, v.chat, m)
}

// ask answers "Give up my seat", "Leave the line" and "I can't come" with the
// question the website asks. It is a message of its own: the button may sit under
// a ticket, which has to stay as it is.
func (b *Bot) ask(ctx context.Context, v *visit, eventID uuid.UUID) error {
	e, err := b.event(ctx, v, eventID)
	if err != nil {
		return err
	}
	if outcome, why := cantGiveUp(e); why != "" {
		v.outcome = outcome
		return b.send(ctx, v.chat, message{text: why})
	}
	m, err := b.question(e)
	if err != nil {
		return err
	}
	v.outcome = "asked"
	return b.send(ctx, v.chat, m)
}

// giveUp is the yes to the question.
func (b *Bot) giveUp(ctx context.Context, v *visit, eventID uuid.UUID, action telegram.Action) error {
	e, err := b.event(ctx, v, eventID)
	if err != nil {
		return err
	}
	if outcome, why := cantGiveUp(e); why != "" {
		v.outcome = outcome
		return b.replace(ctx, v, message{text: why})
	}
	// The question was about a place in line and a seat has come up since, or the
	// other way round. Ask about what they have now.
	inLine := e.Registration.Status == booking.StatusWaitlisted
	if inLine != (action == telegram.ActionLeave) {
		return b.askAgain(ctx, v, e)
	}

	err = b.whileBusy(ctx, func() error {
		return b.cfg.Booking.CancelRegistration(ctx, eventID, v.user.ID)
	})
	switch {
	case err == nil:
		v.outcome = "cancelled"
		return b.replace(ctx, v, message{text: gaveUp(e, inLine)})
	case errors.Is(err, booking.ErrBusy):
		v.outcome = "busy"
		return b.lastWord(ctx, v.chat, busyText)
	case errors.Is(err, booking.ErrNotRegistered), errors.Is(err, booking.ErrEventStarted),
		errors.Is(err, booking.ErrEventCancelled), errors.Is(err, booking.ErrAlreadyCheckedIn):
		// Something changed between the look above and the attempt.
		if e, err = b.event(ctx, v, eventID); err != nil {
			return err
		}
		outcome, why := cantGiveUp(e)
		if why == "" {
			return b.askAgain(ctx, v, e)
		}
		v.outcome = outcome
		return b.replace(ctx, v, message{text: why})
	}
	return err
}

func (b *Bot) askAgain(ctx context.Context, v *visit, e booking.Event) error {
	m, err := b.question(e)
	if err != nil {
		return err
	}
	v.outcome = "asked_again"
	return b.replace(ctx, v, m)
}

// keep is the no to the question.
func (b *Bot) keep(ctx context.Context, v *visit, eventID uuid.UUID) error {
	e, err := b.event(ctx, v, eventID)
	if err != nil {
		return err
	}
	if outcome, why := cantGiveUp(e); why != "" {
		v.outcome = outcome
		return b.replace(ctx, v, message{text: why})
	}
	v.outcome = "kept"
	return b.replace(ctx, v, message{text: kept(e)})
}

// event reads an event as the student sees it.
func (b *Bot) event(ctx context.Context, v *visit, eventID uuid.UUID) (e booking.Event, err error) {
	err = b.whileBusy(ctx, func() (err error) {
		e, err = b.cfg.Booking.Event(ctx, eventID, v.user.ID)
		return err
	})
	return e, err
}

func (b *Bot) sendEvent(ctx context.Context, v *visit, e booking.Event) error {
	m, err := b.eventMessage(ctx, e)
	if err != nil {
		return err
	}
	return b.send(ctx, v.chat, m)
}

// ticketShown says whether the door is still open for the event's ticket.
func (b *Bot) ticketShown(ctx context.Context, e booking.Event) (bool, error) {
	if e.Status != booking.EventStarted {
		return e.Status == booking.EventUpcoming, nil
	}
	cutoff, err := b.ticketCutoff(ctx)
	return err == nil && e.StartsAt.After(cutoff), err
}

// How often a busy database is tried before the student is asked to press again.
const busyAttempts = 4

// whileBusy repeats do while booking says it gave up waiting, which promises
// that nothing changed. The random part spreads out a crowd that was turned
// away together.
func (b *Bot) whileBusy(ctx context.Context, do func() error) error {
	pause := b.cfg.BusyPause
	for attempt := 1; ; attempt++ {
		err := do()
		if !errors.Is(err, booking.ErrBusy) || attempt == busyAttempts || ctx.Err() != nil {
			return err
		}
		b.log.Debug("database busy, trying again", "attempt", attempt)
		select {
		case <-time.After(pause/2 + rand.N(pause)):
		case <-ctx.Done():
			return err
		}
		pause *= 2
	}
}
