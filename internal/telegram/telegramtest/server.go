// Package telegramtest is a fake Telegram Bot API for tests and local runs. It
// records what a bot sends, answers as told and hands out injected updates.
package telegramtest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot/models"
)

// Call is one request the fake received.
type Call struct {
	Method string
	Token  string
	At     time.Time
	// Every form field as it was sent. The ones below are picked out of it.
	Fields    map[string]string
	ChatID    int64
	Text      string // the text of a message, or the caption of a photo
	ParseMode string
	Buttons   [][]models.InlineKeyboardButton
	Photo     []byte // the uploaded image
	Status    int    // what the fake answered, 200 for success
}

// Reply tells the fake to answer a call with something other than success.
type Reply struct {
	Status      int    // HTTP status and error_code; 0 or 200 is success
	Description string // a likely one is filled in if empty
	RetryAfter  int    // seconds, sent with status 429
	Delay       time.Duration
	Body        string // sent as is instead of JSON, like a proxy's error page
}

// Server is a running fake. Its methods are safe to use from several goroutines.
type Server struct {
	// URL is what to give the bot as its server URL.
	URL string

	http *httptest.Server
	done chan struct{}

	mu        sync.Mutex
	changed   chan struct{} // closed and replaced when a call or update arrives
	calls     []Call
	queued    map[string][]Reply
	answer    func(Call) *Reply
	updates   []*models.Update
	updateID  int64
	messageID int
}

// NewServer starts a fake on a free local port. Close it when done.
func NewServer() *Server {
	s := &Server{
		done:    make(chan struct{}),
		changed: make(chan struct{}),
		queued:  map[string][]Reply{},
	}
	s.http = httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = s.http.URL
	return s
}

// Close releases waiting long polls and stops the server.
func (s *Server) Close() {
	close(s.done)
	s.http.Close()
}

// Answer queues replies for a method. Each call takes the next one; when none
// are left, calls succeed again.
func (s *Server) Answer(method string, replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queued[method] = append(s.queued[method], replies...)
}

// AnswerFunc decides about each call as it arrives. Returning nil leaves the
// call to the replies queued with Answer. f must not call the Server.
func (s *Server) AnswerFunc(f func(Call) *Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = f
}

// Calls returns what has arrived so far, only of the given methods if any.
func (s *Server) Calls(methods ...string) []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callsLocked(methods)
}

// Sent returns the sendMessage and sendPhoto calls that were answered with success.
func (s *Server) Sent() []Call {
	return slices.DeleteFunc(s.Calls("sendMessage", "sendPhoto"), func(c Call) bool {
		return c.Status != http.StatusOK
	})
}

// Await waits until at least n calls of the given methods have arrived (of any
// method if none are given). It returns them, and false if the time ran out.
func (s *Server) Await(timeout time.Duration, n int, methods ...string) ([]Call, bool) {
	deadline := time.After(timeout)
	for {
		s.mu.Lock()
		calls, changed := s.callsLocked(methods), s.changed
		s.mu.Unlock()
		if len(calls) >= n {
			return calls, true
		}
		select {
		case <-changed:
		case <-deadline:
			return calls, false
		}
	}
}

func (s *Server) callsLocked(methods []string) []Call {
	var out []Call
	for _, c := range s.calls {
		if len(methods) == 0 || slices.Contains(methods, c.Method) {
			out = append(out, c)
		}
	}
	return out
}

// Inject queues updates for getUpdates and numbers them in order.
func (s *Server) Inject(updates ...*models.Update) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range updates {
		s.updateID++
		u.ID = s.updateID
		s.updates = append(s.updates, u)
	}
	s.notifyLocked()
}

// InjectMessage is a user writing to the bot in their private chat. A leading
// /command is marked as one, which the bot library needs to match it.
func (s *Server) InjectMessage(from models.User, text string) {
	msg := &models.Message{
		ID:   s.nextMessageID(),
		Date: int(time.Now().Unix()),
		From: &from,
		Chat: models.Chat{ID: from.ID, Type: models.ChatTypePrivate},
		Text: text,
	}
	if strings.HasPrefix(text, "/") {
		command, _, _ := strings.Cut(text, " ")
		msg.Entities = []models.MessageEntity{
			{Type: models.MessageEntityTypeBotCommand, Length: len(command)},
		}
	}
	s.Inject(&models.Update{Message: msg})
}

// InjectCallback is a user pressing a button under the bot's message messageID.
func (s *Server) InjectCallback(from models.User, messageID int, data string) {
	id := s.nextMessageID()
	s.Inject(&models.Update{CallbackQuery: &models.CallbackQuery{
		ID:   "callback-" + strconv.Itoa(id),
		From: from,
		Data: data,
		Message: models.MaybeInaccessibleMessage{
			Type: models.MaybeInaccessibleMessageTypeMessage,
			Message: &models.Message{
				ID:   messageID,
				Date: int(time.Now().Unix()),
				Chat: models.Chat{ID: from.ID, Type: models.ChatTypePrivate},
			},
		},
	}})
}

func (s *Server) nextMessageID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messageID++
	return s.messageID
}

func (s *Server) notifyLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	path, ok := strings.CutPrefix(r.URL.Path, "/bot")
	token, method, ok2 := strings.Cut(path, "/")
	if !ok || !ok2 {
		http.NotFound(w, r)
		return
	}
	call, err := readCall(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	call.Method, call.Token, call.At = method, token, time.Now()

	s.mu.Lock()
	reply := s.replyLocked(call)
	call.Status = reply.Status
	s.calls = append(s.calls, call)
	s.notifyLocked()
	s.mu.Unlock()

	if reply.Delay > 0 {
		select {
		case <-time.After(reply.Delay):
		case <-s.done:
			return
		}
	}
	if reply.Body != "" {
		w.WriteHeader(reply.Status)
		_, _ = io.WriteString(w, reply.Body)
		return
	}
	if reply.Status != http.StatusOK {
		answer := map[string]any{"ok": false, "error_code": reply.Status, "description": reply.Description}
		if reply.RetryAfter > 0 {
			answer["parameters"] = map[string]any{"retry_after": reply.RetryAfter}
		}
		writeJSON(w, reply.Status, answer)
		return
	}
	result, ok := s.result(r, call)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error_code": 404, "description": "Not Found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": result})
}

func (s *Server) replyLocked(call Call) Reply {
	var reply Reply
	var chosen *Reply
	if s.answer != nil {
		chosen = s.answer(call)
	}
	if chosen != nil {
		reply = *chosen
	} else if queue := s.queued[call.Method]; len(queue) > 0 {
		reply, s.queued[call.Method] = queue[0], queue[1:]
	}
	if reply.Status == 0 {
		reply.Status = http.StatusOK
	}
	if reply.Description == "" {
		switch reply.Status {
		case http.StatusBadRequest:
			reply.Description = "Bad Request: chat not found"
		case http.StatusForbidden:
			reply.Description = "Forbidden: bot was blocked by the user"
		case http.StatusTooManyRequests:
			reply.Description = "Too Many Requests: retry after " + strconv.Itoa(reply.RetryAfter)
		default:
			reply.Description = http.StatusText(reply.Status)
		}
	}
	return reply
}

// result is the "result" of a successful call, and false for an unknown method.
func (s *Server) result(r *http.Request, call Call) (any, bool) {
	switch call.Method {
	case "getMe":
		id, _, _ := strings.Cut(call.Token, ":")
		n, _ := strconv.ParseInt(id, 10, 64)
		return models.User{ID: n, IsBot: true, FirstName: "SeatKZ", Username: "seatkz_test_bot"}, true
	case "getUpdates":
		return s.poll(r, call), true
	case "sendMessage", "sendPhoto", "editMessageText", "editMessageReplyMarkup":
		id, _ := strconv.Atoi(call.Fields["message_id"])
		if id == 0 {
			id = s.nextMessageID()
		}
		msg := models.Message{
			ID:   id,
			Date: int(time.Now().Unix()),
			Chat: models.Chat{ID: call.ChatID, Type: models.ChatTypePrivate},
		}
		if call.Method == "sendPhoto" {
			msg.Caption = call.Text
		} else {
			msg.Text = call.Text
		}
		return msg, true
	case "answerCallbackQuery", "setMyCommands", "deleteWebhook":
		return true, true
	}
	return nil, false
}

// poll waits, like Telegram, until there is an update at or after the offset or
// the requested timeout runs out. A higher offset confirms the older updates.
func (s *Server) poll(r *http.Request, call Call) []*models.Update {
	offset, _ := strconv.ParseInt(call.Fields["offset"], 10, 64)
	seconds, _ := strconv.Atoi(call.Fields["timeout"])
	timeout := time.After(time.Duration(seconds) * time.Second)
	for {
		s.mu.Lock()
		s.updates = slices.DeleteFunc(s.updates, func(u *models.Update) bool { return u.ID < offset })
		updates, changed := slices.Clone(s.updates), s.changed
		s.mu.Unlock()
		if len(updates) > 0 {
			// As many as Telegram hands out at once when no limit is asked for.
			return updates[:min(len(updates), 100)]
		}
		select {
		case <-changed:
		case <-timeout:
			return []*models.Update{}
		case <-r.Context().Done():
			return []*models.Update{}
		case <-s.done:
			return []*models.Update{}
		}
	}
}

func readCall(r *http.Request) (Call, error) {
	call := Call{Fields: map[string]string{}}
	// Methods without parameters come with no body at all.
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		return call, nil
	}
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return call, err
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	for name, values := range r.MultipartForm.Value {
		call.Fields[name] = values[0]
	}
	if files := r.MultipartForm.File["photo"]; len(files) > 0 {
		f, err := files[0].Open()
		if err != nil {
			return call, err
		}
		defer func() { _ = f.Close() }()
		if call.Photo, err = io.ReadAll(f); err != nil {
			return call, err
		}
	}
	call.ChatID, _ = strconv.ParseInt(call.Fields["chat_id"], 10, 64)
	call.Text = call.Fields["text"] + call.Fields["caption"]
	call.ParseMode = call.Fields["parse_mode"]
	if markup := call.Fields["reply_markup"]; markup != "" {
		var keyboard models.InlineKeyboardMarkup
		if err := json.Unmarshal([]byte(markup), &keyboard); err != nil {
			return call, err
		}
		call.Buttons = keyboard.InlineKeyboard
	}
	return call, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
