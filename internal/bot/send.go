package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tg "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"golang.org/x/time/rate"
)

const (
	// Telegram takes about 30 messages a second from one bot, and edits count. At
	// 25, the 600 messages and edits that answer a rush of 500 presses for 100
	// seats go out in 24 seconds: within the time a handler has, and within the
	// time a stop allows. The notifier sends up to 25 a second with the same token,
	// and neither knows of the other. While both send flat out, Telegram refuses
	// some with 429 and says how long to wait. Both wait that long and try again:
	// the notifier's messages stay in its queue until they are delivered, while an
	// answer here is given up after callAttempts, and /my still has the seat.
	messagesPerSecond = 25

	// One call to Telegram. The handler's own deadline applies as well.
	callTimeout = 10 * time.Second
	// How often a call is made while Telegram answers that there is too much
	// traffic.
	callAttempts = 4
	// Telegram stops listening to the answer of a press soon anyway.
	answerTimeout = 5 * time.Second
	// How long a press of Register spins for its outcome before it is answered
	// without one.
	answerWait = 3 * time.Second
	// For what is still worth saying after a handler has run out of time. Long
	// enough to get through the queue of messages that a rush leaves.
	lastWordTimeout = 30 * time.Second
)

// errNotSent marks a message that Telegram didn't take, so that nobody tries to
// apologize for it with another one.
var errNotSent = errors.New("message not sent")

// message is one thing the bot says.
type message struct {
	text    string // Telegram's HTML
	buttons []models.InlineKeyboardButton
	photo   []byte // a PNG; the text is then its caption
}

// markup puts every button on a row of its own, where a phone has room for it.
func (m message) markup() models.ReplyMarkup {
	if len(m.buttons) == 0 {
		return nil // a nil pointer in the interface would be sent as "null"
	}
	rows := make([][]models.InlineKeyboardButton, len(m.buttons))
	for i, button := range m.buttons {
		rows[i] = []models.InlineKeyboardButton{button}
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// noPreview keeps a link in a description from adding a picture of its page.
func noPreview() *models.LinkPreviewOptions {
	return &models.LinkPreviewOptions{IsDisabled: tg.True()}
}

// call runs one call to Telegram and, when Telegram says there is too much
// traffic, waits as long as it asks and runs it again. pace is where messages
// and edits wait for their turn; nil is for calls that are neither.
func (b *Bot) call(ctx context.Context, pace *rate.Limiter, do func(context.Context) error) error {
	for attempt := 1; ; attempt++ {
		// Before the call's own deadline starts: the queue can be long.
		if pace != nil {
			if err := pace.Wait(ctx); err != nil {
				return err
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		err := do(callCtx)
		cancel()

		var tooMany *tg.TooManyRequestsError
		if !errors.As(err, &tooMany) || attempt == callAttempts {
			return err
		}
		wait := max(time.Duration(tooMany.RetryAfter)*time.Second, time.Second)
		// No use sleeping if the time runs out first.
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < wait {
			return err
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return err
		}
	}
}

// send delivers a new message to the chat.
func (b *Bot) send(ctx context.Context, chat int64, m message) error {
	err := b.call(ctx, b.pace, func(ctx context.Context) error {
		if m.photo != nil {
			_, err := b.api.SendPhoto(ctx, &tg.SendPhotoParams{
				ChatID: chat,
				// A new reader for every attempt: a retry uploads the picture again.
				Photo:       &models.InputFileUpload{Filename: "ticket.png", Data: bytes.NewReader(m.photo)},
				Caption:     m.text,
				ParseMode:   models.ParseModeHTML,
				ReplyMarkup: m.markup(),
			})
			return err
		}
		_, err := b.api.SendMessage(ctx, &tg.SendMessageParams{
			ChatID:             chat,
			Text:               m.text,
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        m.markup(),
			LinkPreviewOptions: noPreview(),
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("%w: %w", errNotSent, err)
	}
	return nil
}

// replace changes the text message under the pressed button. If Telegram can't
// change it, the new text is sent as a message of its own.
func (b *Bot) replace(ctx context.Context, v *visit, m message) error {
	if v.under == 0 {
		return b.send(ctx, v.chat, m)
	}
	err := b.call(ctx, b.pace, func(ctx context.Context) error {
		_, err := b.api.EditMessageText(ctx, &tg.EditMessageTextParams{
			ChatID:             v.chat,
			MessageID:          v.under,
			Text:               m.text,
			ParseMode:          models.ParseModeHTML,
			ReplyMarkup:        m.markup(), // without one the old buttons go away
			LinkPreviewOptions: noPreview(),
		})
		return err
	})
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, tg.ErrorBadRequest):
		return fmt.Errorf("%w: %w", errNotSent, err)
	// It already says this, for instance after a second press.
	case strings.Contains(err.Error(), "message is not modified"):
		return nil
	}
	// The message was deleted, or is too old to change.
	return b.send(ctx, v.chat, m)
}

// lastWord sends a short message that should arrive even when the handler's
// time is already up.
func (b *Bot) lastWord(ctx context.Context, chat int64, text string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastWordTimeout)
	defer cancel()
	return b.send(ctx, chat, message{text: text})
}

// pressAnswer is the one answer that a press gets. It stops the spinner on the
// button, and Telegram shows its words, if any, at the top of the chat.
type pressAnswer struct {
	words chan string
	over  chan struct{} // closed once the attempt to answer is over
	took  string        // what Telegram took; read it only after over
}

// answerPress answers with the first words that are said, or with none after
// answerWait. An answer is no message, and Telegram takes it only for a short
// time, so it doesn't queue behind the messages.
func (b *Bot) answerPress(ctx context.Context, callbackID string) *pressAnswer {
	a := &pressAnswer{words: make(chan string, 1), over: make(chan struct{})}
	go func() {
		defer close(a.over)
		var text string
		select {
		case text = <-a.words:
		case <-time.After(answerWait):
		}
		if b.answer(ctx, callbackID, text) {
			a.took = text
		}
	}()
	return a
}

// say gives the answer its words, or "" for none. Only the first call counts.
func (a *pressAnswer) say(text string) {
	select {
	case a.words <- text:
	default:
	}
}

// sent waits until the attempt is over and returns the words that Telegram took.
func (a *pressAnswer) sent() string {
	<-a.over
	return a.took
}

// answer reports whether Telegram took it. Failing is harmless: Telegram refuses
// a late answer, for instance to a press that arrives again after a restart.
func (b *Bot) answer(ctx context.Context, callbackID, text string) bool {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	err := b.call(ctx, nil, func(ctx context.Context) error {
		_, err := b.api.AnswerCallbackQuery(ctx, &tg.AnswerCallbackQueryParams{CallbackQueryID: callbackID, Text: text})
		return err
	})
	if err != nil {
		b.log.Debug("button not answered", "error", short(err))
	}
	return err == nil
}

// setCommands fills the menu next to the message field. The bot works without
// it, so a failure is only logged.
func (b *Bot) setCommands(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err := b.call(ctx, nil, func(ctx context.Context) error {
		_, err := b.api.SetMyCommands(ctx, &tg.SetMyCommandsParams{Commands: menu})
		return err
	})
	if err != nil {
		b.log.Warn("command menu not set", "error", short(err))
	}
}
