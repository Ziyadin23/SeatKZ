// Package telegram is what the bot and the notifier share: the API client, the
// way a time is written, the ticket's QR code and the data behind buttons.
package telegram

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"golang.org/x/time/rate"
)

// DefaultServerURL is Telegram's own Bot API server.
const DefaultServerURL = "https://api.telegram.org"

var (
	ErrToken     = errors.New("telegram: the bot token is empty or has characters a token never has")
	ErrServerURL = errors.New("telegram: the server URL must be an http or https address")
)

const (
	pollTimeout = time.Minute
	// Longer than a long poll. Calls that must be quicker pass a context with
	// their own deadline.
	clientTimeout = pollTimeout + 10*time.Second
	// With Telegram unreachable, or the token refused, the library asks for
	// updates again every few seconds for as long as that lasts, and reports
	// each failure. One line a minute says as much without filling the log.
	failedPollEvery = time.Minute
)

// CheckToken says whether token could be a bot's token. It does not ask Telegram.
func CheckToken(token string) error {
	if !tokenPattern.MatchString(token) {
		return ErrToken
	}
	return nil
}

// CheckServerURL says whether serverURL can be the address of a Bot API server.
func CheckServerURL(serverURL string) error {
	u, err := url.Parse(serverURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.RawQuery != "" || u.Fragment != "" {
		return ErrServerURL
	}
	return nil
}

// A token becomes part of the URL path, so anything outside this set would be
// rewritten there and slip past the redaction below.
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9:_-]+$`)

// NewBot returns a client for the Bot API at serverURL; "" means Telegram
// itself. It does not call Telegram, so a program can start while Telegram is
// unreachable.
//
// The token is part of every request URL, and Go puts the URL into HTTP errors.
// The client built here removes it from every error and response before the
// library or the caller sees them. For that reason opts can't replace the HTTP
// client or the server URL.
func NewBot(token, serverURL string, opts ...bot.Option) (*bot.Bot, error) {
	if err := CheckToken(token); err != nil {
		return nil, err
	}
	if serverURL == "" {
		serverURL = DefaultServerURL
	}
	if err := CheckServerURL(serverURL); err != nil {
		return nil, err
	}

	client := newSafeClient(token)

	failedPolls := rate.Sometimes{Interval: failedPollEvery}
	all := []bot.Option{bot.WithErrorsHandler(func(err error) {
		msg := err.Error()
		// The library quotes an update it can't read, with the sender's name and
		// words in it. Neither belongs in a log.
		if strings.HasPrefix(msg, "error decode update") {
			msg = "error decode update, skipped"
		}
		report := func() { slog.Error("telegram client", "error", client.redact(msg)) }
		if strings.HasPrefix(msg, "error get updates") {
			failedPolls.Do(report)
			return
		}
		report()
	})}
	all = append(all, opts...)
	all = append(all,
		bot.WithServerURL(strings.TrimRight(serverURL, "/")),
		bot.WithHTTPClient(pollTimeout, client),
		bot.WithSkipGetMe(),
	)
	b, err := bot.New(token, all...)
	if err != nil {
		return nil, fmt.Errorf("telegram: %s", client.redact(err.Error()))
	}
	return b, nil
}

// safeClient is an HTTP client whose errors and responses never contain the token.
type safeClient struct {
	http    *http.Client
	secrets *strings.Replacer
}

func newSafeClient(token string) *safeClient {
	// A proxy's error page may echo the path with the colon encoded, so the
	// part after the colon is hidden on its own as well.
	pairs := []string{token, "***"}
	if _, secret, ok := strings.Cut(token, ":"); ok && len(secret) >= 8 {
		pairs = append(pairs, secret, "***")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// The default keeps 2 idle connections, fewer than the notifier's workers.
	transport.MaxIdleConnsPerHost = 20
	return &safeClient{
		http:    &http.Client{Transport: transport, Timeout: clientTimeout},
		secrets: strings.NewReplacer(pairs...),
	}
}

func (c *safeClient) redact(s string) string { return c.secrets.Replace(s) }

func (c *safeClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.safeError(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, c.safeError(err)
	}
	// The library quotes a body it can't decode in its error, and a proxy's
	// error page can echo the request. Say only what the status was. The
	// error_code is left out so that such a page never counts as Telegram
	// refusing the message for good.
	if !json.Valid(body) {
		body = fmt.Appendf(nil, `{"ok":false,"description":"HTTP %d, not an answer from Telegram"}`, resp.StatusCode)
	}
	if clean := c.redact(string(body)); clean != string(body) {
		body = []byte(clean)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

func (c *safeClient) safeError(err error) error {
	// url.Error is the wrapper that carries the URL. Keep only what is inside.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	clean := c.redact(err.Error())
	out := &requestError{msg: "request failed: " + clean}
	// Unwrapping lets callers test for context.Canceled and the like. Not if
	// the cause itself shows the token.
	if clean == err.Error() {
		out.cause = err
	}
	return out
}

type requestError struct {
	msg   string
	cause error
}

func (e *requestError) Error() string { return e.msg }
func (e *requestError) Unwrap() error { return e.cause }
