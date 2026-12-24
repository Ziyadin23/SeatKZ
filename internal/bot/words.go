// Every word the bot says is in this file. Where the website has a name for
// something, it is the same here. Messages are in Telegram's HTML parse mode, so
// whatever comes from outside is escaped.
package bot

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/go-telegram/bot/models"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

const (
	introText   = "University clubs publish their events here. Register, and your QR code gets you in at the door."
	badLinkText = "That link doesn't lead to an event. Here is what's coming up."
	helpText    = "I understand /events, /my and /name."

	noEventsText  = "No events are coming up. New ones appear here as soon as a club publishes them."
	noTicketsText = "You're not registered for any upcoming event. /events shows what's on."
	noEventText   = "This event no longer exists."
	oldButtonText = "That button doesn't work any more. /events shows what's coming up."

	busyText         = "The server is too busy, so nothing changed. Try again."
	busyRegisterText = "Too many people are registering at once, so nothing changed. Press Register again."
	failedText       = "Something went wrong on our side. Try again in a minute."

	badNameText = "A name needs something that can be seen and at most 100 characters, so nothing changed."

	// Under a ticket, as in the notifier's messages.
	cantComeLabel = "I can't come"
	atTheDoor     = "Show this code at the door."
	botTellsYou   = "If a seat frees up for you, the bot tells you."
	lineClosed    = "The event has started, so the line is closed."
)

// The commands in Telegram's menu.
var menu = []models.BotCommand{
	{Command: "events", Description: "Upcoming events"},
	{Command: "my", Description: "My tickets"},
	{Command: "name", Description: "The name organizers see"},
}

// What Telegram accepts, counted after it has read the tags and escapes.
const maxMessage = 4096

// listMessage lists upcoming events, each with a button that opens it.
func (b *Bot) listMessage(intro string, events []booking.Event, more bool) message {
	var m message
	parts := []string{intro}
	if len(events) == 0 {
		parts = append(parts, noEventsText)
	} else {
		parts = append(parts, "<b>Upcoming events</b>")
	}
	for i, e := range events {
		number := strconv.Itoa(i+1) + ". "
		// Titles and places are cut so that ten of the longest still fit in one
		// message. The event's own message has them in full.
		parts = append(parts, lines(
			number+bold(cut(e.Title, 100)),
			telegram.When(e.StartsAt, b.cfg.Location),
			telegram.Escape(cut(e.Location, 100)),
			seatsLeft(e),
			mineInShort(e),
		))
		m.buttons = appendButton(m.buttons, number+cut(e.Title, 60), telegram.ActionOpen, e)
	}
	if more {
		parts = append(parts, "There are more on the website.")
		m.buttons = b.appendLink(m.buttons, "All upcoming events")
	}
	m.text = paragraphs(parts...)
	return m
}

// seatsLeft is the event in a few words, as in the website's list.
func seatsLeft(e booking.Event) string {
	switch left := e.Capacity - e.ConfirmedCount; {
	case left > 0:
		return plural(left, "seat") + " left"
	case e.WaitlistCount > 0:
		return "Full, " + count(e.WaitlistCount) + " in line"
	}
	return "Full"
}

// mineInShort is what the student has there, or "".
func mineInShort(e booking.Event) string {
	if e.Registration == nil {
		return ""
	}
	return "<b>" + standing(*e.Registration) + "</b>"
}

// outcomeText answers a press of Register with how things stand. Telegram shows it
// as plain text, at most 200 characters.
func outcomeText(e booking.Event) string {
	switch {
	case e.Status == booking.EventCancelled:
		return "This event was called off"
	case e.Registration != nil:
		return standing(*e.Registration)
	case e.Status == booking.EventStarted:
		return "This event has started"
	}
	return "" // they gave it up in the meantime, on another device
}

// standing is what a registration gives, in a few words of plain text.
func standing(r booking.Registration) string {
	switch {
	case r.CheckedInAt != nil:
		return "You're checked in"
	case r.Status == booking.StatusConfirmed:
		return "You have a seat"
	}
	return inLine(r.WaitlistPosition)
}

// eventMessage is one opened event, with the buttons that make sense now.
func (b *Bot) eventMessage(ctx context.Context, e booking.Event) (message, error) {
	ticket, err := b.ticketShown(ctx, e)
	if err != nil {
		return message{}, err
	}
	var m message
	r := e.Registration
	upcoming := e.Status == booking.EventUpcoming

	seats := ""
	if e.Status != booking.EventCancelled {
		seats = seatsSentence(e)
	}
	var state string
	switch {
	case e.Status == booking.EventCancelled:
		state = "<b>This event was called off.</b>"
	case r != nil && (r.CheckedInAt != nil || r.Status == booking.StatusConfirmed):
		state = mineInShort(e)
	case r != nil && upcoming:
		state = lines(mineInShort(e), botTellsYou)
	case r != nil:
		state = lines(mineInShort(e), lineClosed)
	case !upcoming:
		state = "Registration closed when the event started."
	case e.ConfirmedCount >= e.Capacity:
		state = "Registering puts you in line."
	}

	m.text = paragraphs(
		lines(
			bold(e.Title),
			telegram.Escape(e.ClubName),
			telegram.When(e.StartsAt, b.cfg.Location),
			telegram.Escape(e.Location),
		),
		lines(seats, state),
	)
	if e.Description != "" {
		room := maxMessage - length(visible(m.text)) - len("\n\n")
		m.text = paragraphs(m.text, telegram.Escape(cut(e.Description, room)))
	}

	if r == nil && upcoming {
		m.buttons = appendButton(m.buttons, "Register", telegram.ActionRegister, e)
	}
	if r != nil && r.Status == booking.StatusConfirmed && ticket {
		m.buttons = appendButton(m.buttons, "Show my QR code", telegram.ActionTicket, e)
	}
	if r != nil && upcoming && r.CheckedInAt == nil {
		label := "Give up my seat"
		if r.Status == booking.StatusWaitlisted {
			label = "Leave the line"
		}
		m.buttons = appendButton(m.buttons, label, telegram.ActionCancel, e)
	}
	m.buttons = b.appendLink(m.buttons, "Open on the website", "events", e.ID.String())
	return m, nil
}

// ticketMessage is the QR code of a seat, in the shape of the notifier's.
func (b *Bot) ticketMessage(e booking.Event) (message, error) {
	qr, err := telegram.QR(e.Registration.TicketCode.String())
	if err != nil {
		return message{}, err
	}
	m := message{photo: qr}
	first, last := "You have a seat.", atTheDoor
	if e.Registration.CheckedInAt != nil {
		first, last = "You're checked in.", ""
	}
	m.text = paragraphs(first, b.facts(e), last)
	if e.Status == booking.EventUpcoming && e.Registration.CheckedInAt == nil {
		m.buttons = appendButton(m.buttons, cantComeLabel, telegram.ActionCancel, e)
	}
	return m, nil
}

// facts are the lines that say which event a message is about.
func (b *Bot) facts(e booking.Event) string {
	return lines(
		bold(e.Title),
		telegram.When(e.StartsAt, b.cfg.Location),
		telegram.Escape(e.Location),
		telegram.Escape(e.ClubName),
	)
}

// myMessage is one registration in /my.
func (b *Bot) myMessage(e booking.Event) (message, error) {
	switch {
	case e.Status == booking.EventCancelled:
		return message{text: paragraphs(
			"This event was called off.",
			lines(bold(e.Title), "It would have been on "+telegram.When(e.StartsAt, b.cfg.Location)+"."),
		)}, nil

	case e.Registration.Status == booking.StatusConfirmed:
		return b.ticketMessage(e)
	}
	var m message
	then := botTellsYou
	if e.Status == booking.EventStarted {
		then = lineClosed
	} else {
		m.buttons = appendButton(m.buttons, "Leave the line", telegram.ActionCancel, e)
	}
	m.text = paragraphs(inLine(e.Registration.WaitlistPosition)+".", b.facts(e), then)
	return m, nil
}

func (b *Bot) moreTicketsMessage(all int) message {
	return message{
		text: fmt.Sprintf("You have %s registrations. Here are the %d soonest; the website has the rest.",
			count(all), maxTickets),
		buttons: b.appendLink(nil, "My tickets", "tickets"),
	}
}

// cantGiveUp says why there is nothing to give up, or "" if there is.
func cantGiveUp(e booking.Event) (outcome, why string) {
	title := bold(e.Title)
	switch r := e.Registration; {
	case e.Status == booking.EventCancelled:
		return "called_off", calledOff(e)
	case r == nil:
		return "not_registered", notRegistered(e)
	case e.Status == booking.EventStarted && r.Status == booking.StatusWaitlisted:
		return "started", title + " has started, so the line is closed."
	case e.Status == booking.EventStarted:
		return "started", title + " has started, so it's too late to give up your seat."
	case r.CheckedInAt != nil:
		return "checked_in", "You're already checked in, so the seat stays yours."
	}
	return "", ""
}

// question asks what the website's dialog asks, with the same two answers.
func (b *Bot) question(e booking.Event) (message, error) {
	heading, yes, no, action := "Give up your seat?", "Give up my seat", "Keep my seat", telegram.ActionGiveUp
	then := "The seat goes to the next person who registers."
	if e.WaitlistCount > 0 {
		then = "The seat goes to the next person in line at once."
	}
	then = lines(then, "If you register again you may have to wait in line.")
	if e.Registration.Status == booking.StatusWaitlisted {
		heading, yes, no, action = "Leave the line?", "Leave the line", "Stay in line", telegram.ActionLeave
		then = "If you register again you start at the back of the line."
	}
	m := message{text: paragraphs(
		"<b>"+heading+"</b>",
		lines(bold(e.Title), telegram.When(e.StartsAt, b.cfg.Location)),
		then,
	)}
	m.buttons = appendButton(m.buttons, yes, action, e)
	m.buttons = appendButton(m.buttons, no, telegram.ActionKeep, e)
	return m, nil
}

func calledOff(e booking.Event) string { return bold(e.Title) + " was called off." }

func notRegistered(e booking.Event) string {
	return "You're not registered for " + bold(e.Title) + "."
}

func noTicketInLine(e booking.Event) string {
	return inLine(e.Registration.WaitlistPosition) + " for " + bold(e.Title) + ", so there's no ticket yet."
}

func ticketOver(e booking.Event) string {
	return bold(e.Title) + " is over, so its ticket is no longer shown."
}

func gaveUp(e booking.Event, wasInLine bool) string {
	if wasInLine {
		return "You left the line. You're not registered for " + bold(e.Title) + " any more."
	}
	return lines(
		"You're not registered for "+bold(e.Title)+" any more.",
		"The QR code you had for it no longer works.",
	)
}

func kept(e booking.Event) string {
	if e.Registration.Status == booking.StatusWaitlisted {
		return "You're still in line for " + bold(e.Title) + "."
	}
	return "You still have your seat for " + bold(e.Title) + "."
}

func currentName(name string) string {
	return paragraphs(
		"Organizers see you as <b>"+telegram.Escape(name)+"</b>.",
		"To change it, send /name and the new name, for example:\n/name Aidana Serik",
	)
}

func newName(name string) string {
	return "Organizers now see you as <b>" + telegram.Escape(name) + "</b>."
}

// seatsSentence is the line under the website's drawing of the room.
func seatsSentence(e booking.Event) string {
	left := "none"
	if n := e.Capacity - e.ConfirmedCount; n > 0 {
		left = count(n)
	}
	s := fmt.Sprintf("%s of %s taken, %s left", count(e.ConfirmedCount), plural(e.Capacity, "seat"), left)
	if e.WaitlistCount > 0 {
		s += ", " + count(e.WaitlistCount) + " in line"
	}
	return s
}

func inLine(position int) string { return "You're " + ordinal(position) + " in line" }

// count writes a number as the website does: 5,000.
func count(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return count(n) + " " + one + "s"
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return count(n) + suffix
}

// appendButton adds a button about the event. ButtonData only fails for an
// action or id that isn't one, and these are ours.
func appendButton(buttons []models.InlineKeyboardButton, label string, action telegram.Action, e booking.Event) []models.InlineKeyboardButton {
	data, err := telegram.ButtonData(action, e.ID.String())
	if err != nil {
		panic(err)
	}
	return append(buttons, models.InlineKeyboardButton{Text: label, CallbackData: data})
}

// appendLink adds a button that opens a page of the website. Telegram refuses
// the whole message over a link to something like http://localhost, so there is
// one only for an https site.
func (b *Bot) appendLink(buttons []models.InlineKeyboardButton, label string, path ...string) []models.InlineKeyboardButton {
	if b.cfg.PublicURL.Scheme != "https" {
		return buttons
	}
	return append(buttons, models.InlineKeyboardButton{Text: label, URL: b.cfg.PublicURL.JoinPath(path...).String()})
}

func bold(s string) string { return "<b>" + telegram.Escape(s) + "</b>" }

// visible is a message as the student reads it. Text from outside is escaped,
// so the only tags in it are the ones written here.
func visible(s string) string {
	return html.UnescapeString(strings.NewReplacer("<b>", "", "</b>", "").Replace(s))
}

// length counts as Telegram may: an emoji is two characters.
func length(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// cut shortens s to at most limit characters. It is used before escaping, so
// that an escape is never cut in half.
func cut(s string, limit int) string {
	if length(s) <= limit {
		return s
	}
	n := 0
	for i, r := range s {
		n += utf16.RuneLen(r)
		if n > limit-1 { // one is for the ellipsis
			return strings.TrimRightFunc(s[:i], unicode.IsSpace) + "…"
		}
	}
	return s
}

func paragraphs(parts ...string) string { return join("\n\n", parts) }

func lines(parts ...string) string { return join("\n", parts) }

// join puts together the parts that are there.
func join(sep string, parts []string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}
