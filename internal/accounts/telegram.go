package accounts

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Logging in with Telegram is OpenID Connect: the authorization code flow with PKCE.
// Telegram's side of it is described at https://core.telegram.org/bots/telegram-login.

const (
	// How long one call to Telegram may take.
	telegramTimeout = 10 * time.Second
	// How long all the calls of one login may take together. It is shorter than the
	// server's write timeout, so the browser still gets an answer.
	identifyTimeout = 15 * time.Second
)

// The last scope is what lets the bot write to someone who only used the website.
var telegramScopes = []string{oidc.ScopeOpenID, "profile", "telegram:bot_access"}

// TelegramConfig is what BotFather gives out, and where the login server is.
type TelegramConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Logger       *slog.Logger
	// Timeout bounds one call to Telegram. Zero means 10 seconds.
	Timeout time.Duration
}

// TelegramLogin asks Telegram who somebody is. It is safe for concurrent use.
type TelegramLogin struct {
	config TelegramConfig
	client *http.Client
	// What discovery found, or nil until it has worked once.
	provider atomic.Pointer[oidc.Provider]
	noNonce  sync.Once
}

// NewTelegramLogin doesn't call Telegram, so the API can start while Telegram is
// unreachable.
func NewTelegramLogin(config TelegramConfig) *TelegramLogin {
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	if config.Timeout == 0 {
		config.Timeout = telegramTimeout
	}
	return &TelegramLogin{config: config, client: &http.Client{Timeout: config.Timeout}}
}

// LoginAttempt is what must be remembered while somebody is away at Telegram. Only
// their own browser may hold it.
type LoginAttempt struct {
	// State ties the answer to the browser that asked.
	State string
	// Nonce ties the ID token to this attempt.
	Nonce string
	// Verifier is the PKCE secret: without it the code is useless to whoever saw it.
	Verifier string
}

// NewLoginAttempt makes the three secrets of a new attempt.
func NewLoginAttempt() LoginAttempt {
	return LoginAttempt{State: rand.Text(), Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier()}
}

// TelegramIdentity is who Telegram says has logged in.
type TelegramIdentity struct {
	// ID is the Telegram user id, which the bot uses as the chat to write to.
	ID       int64
	Username string
	Name     string
}

// AuthURL is where to send the browser. redirectURL is where Telegram sends it back
// to, and has to be registered with BotFather.
func (t *TelegramLogin) AuthURL(ctx context.Context, redirectURL string, attempt LoginAttempt) (string, error) {
	provider, err := t.discover(ctx)
	if err != nil {
		return "", err
	}
	return t.oauth(provider, redirectURL).AuthCodeURL(attempt.State,
		oidc.Nonce(attempt.Nonce), oauth2.S256ChallengeOption(attempt.Verifier)), nil
}

// Identify trades the code that came back for an ID token, and returns who the token
// is about once every check has passed. The caller has already compared the state.
// The errors are safe to log: they quote no code, token or secret.
func (t *TelegramLogin) Identify(ctx context.Context, redirectURL, code string, attempt LoginAttempt) (TelegramIdentity, error) {
	ctx, cancel := context.WithTimeout(ctx, identifyTimeout)
	defer cancel()
	none := TelegramIdentity{}

	provider, err := t.discover(ctx)
	if err != nil {
		return none, err
	}
	// Telegram's documented request names the client in the body as well as in the
	// Authorization header.
	token, err := t.oauth(provider, redirectURL).Exchange(oidc.ClientContext(ctx, t.client), code,
		oauth2.VerifierOption(attempt.Verifier), oauth2.SetAuthURLParam("client_id", t.config.ClientID))
	if err != nil {
		return none, fmt.Errorf("exchange the code: %w", withoutAnswer(err))
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return none, errors.New("the token answer has no ID token")
	}
	// Telegram signs with RS256, or ES256 if that was chosen in BotFather.
	verifier := provider.Verifier(&oidc.Config{
		ClientID:             t.config.ClientID,
		SupportedSigningAlgs: []string{oidc.RS256, oidc.ES256},
	})
	idToken, err := verifier.Verify(ctx, raw)
	if err != nil {
		return none, fmt.Errorf("verify the ID token: %w", err)
	}

	// Telegram doesn't list the nonce among the claims it supports, so a token
	// without one is accepted: PKCE and the state already tie it to this browser.
	switch {
	case idToken.Nonce == "":
		t.noNonce.Do(func() {
			t.config.Logger.Info("Telegram's ID token carries no nonce, relying on PKCE and state")
		})
	case subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(attempt.Nonce)) != 1:
		return none, errors.New("the ID token belongs to another login attempt (wrong nonce)")
	}

	// The subject is not the Telegram user id; the id claim is.
	var claims struct {
		ID                int64  `json:"id"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return none, fmt.Errorf("read the ID token: %w", err)
	}
	// Negative ids belong to the development login.
	if claims.ID <= 0 {
		return none, errors.New("the ID token has no usable Telegram id")
	}
	return TelegramIdentity{ID: claims.ID, Username: claims.PreferredUsername, Name: claims.Name}, nil
}

// discover reads the login server's addresses and keys' location the first time it
// is needed. A success is kept; after a failure the next login tries again. Logins
// that arrive together may each try, so that a slow one doesn't queue up the rest.
func (t *TelegramLogin) discover(ctx context.Context) (*oidc.Provider, error) {
	if provider := t.provider.Load(); provider != nil {
		return provider, nil
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, t.client), t.config.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discover the login server: %w", err)
	}
	// The first one in stays, so that all logins share one cache of signing keys.
	t.provider.CompareAndSwap(nil, provider)
	return t.provider.Load(), nil
}

func (t *TelegramLogin) oauth(provider *oidc.Provider, redirectURL string) *oauth2.Config {
	endpoint := provider.Endpoint()
	// client_secret_basic. Left to guess, the library would send a refused code a
	// second time with the secret in the body.
	endpoint.AuthStyle = oauth2.AuthStyleInHeader
	return &oauth2.Config{
		ClientID:     t.config.ClientID,
		ClientSecret: t.config.ClientSecret,
		Endpoint:     endpoint,
		RedirectURL:  redirectURL,
		Scopes:       telegramScopes,
	}
}

// withoutAnswer keeps the status and error code of a refused token request and drops
// the rest: the server's answer may quote the code or the secret back.
func withoutAnswer(err error) error {
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) {
		return fmt.Errorf("the token endpoint answered %d %q", refused.Response.StatusCode, refused.ErrorCode)
	}
	return err
}
