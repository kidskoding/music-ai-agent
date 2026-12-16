package spotify

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

var endpoint = oauth2.Endpoint{
	AuthURL:   "https://accounts.spotify.com/authorize",
	TokenURL:  "https://accounts.spotify.com/api/token",
	AuthStyle: oauth2.AuthStyleInParams,
}

var scopes = []string{
	"user-read-currently-playing",
	"user-read-playback-state",
	"user-modify-playback-state",
	"user-top-read",
}

// Config is the OAuth setup for a Spotify app. It uses the PKCE flow, which
// is the one Spotify recommends for apps that run on the listener's own
// machine, so no client secret is needed.
func Config(clientID, redirectURL string) *oauth2.Config {
	return &oauth2.Config{ClientID: clientID, Endpoint: endpoint, RedirectURL: redirectURL, Scopes: scopes}
}

// Login returns an HTTP client signed in to Spotify. It reuses the token
// saved at tokenPath, refreshing it as needed, and only asks the listener to
// log in through the browser when there is no usable token. show is given
// the login URL to present.
func Login(ctx context.Context, cfg *oauth2.Config, tokenPath string, show func(loginURL string)) (*http.Client, error) {
	tok, err := loadToken(tokenPath)
	if err == nil {
		tok, err = cfg.TokenSource(ctx, tok).Token()
	}
	if err != nil {
		redirect, err := url.Parse(cfg.RedirectURL)
		if err != nil {
			return nil, fmt.Errorf("redirect URI %q: %w", cfg.RedirectURL, err)
		}
		ln, err := net.Listen("tcp", redirect.Host)
		if err != nil {
			return nil, fmt.Errorf("listening for the Spotify login on %s: %w", redirect.Host, err)
		}
		if tok, err = authorize(ctx, cfg, ln, show); err != nil {
			return nil, err
		}
	}
	if err := saveToken(tokenPath, tok); err != nil {
		return nil, err
	}

	src := &savingSource{src: cfg.TokenSource(ctx, tok), path: tokenPath, last: tok.AccessToken}
	return oauth2.NewClient(ctx, oauth2.ReuseTokenSource(tok, src)), nil
}

// authorize runs the browser login: it serves the redirect URI on ln until
// Spotify sends the listener back with a code, then trades it for a token.
func authorize(ctx context.Context, cfg *oauth2.Config, ln net.Listener, show func(string)) (*oauth2.Token, error) {
	redirect, err := url.Parse(cfg.RedirectURL)
	if err != nil {
		return nil, err
	}
	state := rand.Text()
	verifier := oauth2.GenerateVerifier()

	type result struct {
		tok *oauth2.Token
		err error
	}
	done := make(chan result, 1)
	var once sync.Once
	finish := func(r result) { once.Do(func() { done <- r }) }

	mux := http.NewServeMux()
	mux.HandleFunc(redirect.Path, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "This login link is out of date. Start music-ai-agent again.", http.StatusBadRequest)
			return
		}
		if reason := q.Get("error"); reason != "" {
			http.Error(w, "Spotify login failed: "+reason, http.StatusForbidden)
			finish(result{err: fmt.Errorf("spotify login failed: %s", reason)})
			return
		}
		tok, err := cfg.Exchange(r.Context(), q.Get("code"), oauth2.VerifierOption(verifier))
		if err != nil {
			http.Error(w, "Spotify login failed. See the terminal for details.", http.StatusBadGateway)
			finish(result{err: fmt.Errorf("spotify login: %w", err)})
			return
		}
		_, _ = fmt.Fprintln(w, "Logged in to Spotify. You can close this tab.")
		finish(result{tok: tok})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		// Shutdown rather than Close, so the browser still gets its "Logged in" page.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	show(cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)))

	select {
	case r := <-done:
		return r.tok, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// savingSource writes each new token to disk, so a refresh survives restarts.
type savingSource struct {
	src  oauth2.TokenSource
	path string

	mu   sync.Mutex
	last string
}

func (s *savingSource) Token() (*oauth2.Token, error) {
	tok, err := s.src.Token()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if tok.AccessToken != s.last {
		if err := saveToken(s.path, tok); err != nil {
			return nil, err
		}
		s.last = tok.AccessToken
	}
	return tok, nil
}

func loadToken(path string) (*oauth2.Token, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var tok oauth2.Token
	if err := json.Unmarshal(data, &tok); err != nil {
		return nil, err
	}
	if tok.RefreshToken == "" {
		return nil, errors.New("saved token has no refresh token")
	}
	return &tok, nil
}

func saveToken(path string, tok *oauth2.Token) error {
	data, err := json.Marshal(tok)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
