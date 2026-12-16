package spotify

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// tokenServer plays Spotify's token endpoint for the PKCE flow: it checks
// the code verifier against the challenge from the login URL and never
// expects a client secret.
func tokenServer(t *testing.T, challenge *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("client_id") != "my-app" || r.Form.Has("client_secret") {
			t.Errorf("client credentials: %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "the-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != *challenge {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprint(w, `{"access_token":"first","refresh_token":"refresh-me","token_type":"Bearer","expires_in":3600}`)
		case "refresh_token":
			_, _ = fmt.Fprint(w, `{"access_token":"refreshed","token_type":"Bearer","expires_in":3600}`)
		default:
			t.Errorf("grant_type: %s", r.Form.Get("grant_type"))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testConfig(t *testing.T, tokenURL string) (*oauth2.Config, net.Listener) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config("my-app", "http://"+ln.Addr().String()+"/callback")
	cfg.Endpoint.TokenURL = tokenURL
	return cfg, ln
}

// visit plays the listener's browser: Spotify sends it back to the redirect
// URI with a code and the given state.
func visit(t *testing.T, cfg *oauth2.Config, state string) int {
	t.Helper()
	resp, err := http.Get(cfg.RedirectURL + "?" + url.Values{"code": {"the-code"}, "state": {state}}.Encode())
	if err != nil {
		t.Error(err)
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestAuthorizeTradesTheCodeForAToken(t *testing.T) {
	var challenge string
	cfg, ln := testConfig(t, tokenServer(t, &challenge).URL)

	visited := make(chan int, 1)
	tok, err := authorize(context.Background(), cfg, ln, func(loginURL string) {
		u, _ := url.Parse(loginURL)
		q := u.Query()
		challenge = q.Get("code_challenge")
		if q.Get("code_challenge_method") != "S256" || q.Get("scope") == "" {
			t.Errorf("login URL: %s", loginURL)
		}
		go func() { visited <- visit(t, cfg, q.Get("state")) }()
	})
	if err != nil {
		t.Fatal(err)
	}
	if status := <-visited; status != http.StatusOK {
		t.Errorf("callback answered %d, want 200", status)
	}
	if tok.AccessToken != "first" || tok.RefreshToken != "refresh-me" {
		t.Fatalf("token: %+v", tok)
	}
}

func TestAuthorizeRejectsAForeignState(t *testing.T) {
	var challenge string
	cfg, ln := testConfig(t, tokenServer(t, &challenge).URL)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	var status int
	_, err := authorize(ctx, cfg, ln, func(string) {
		status = visit(t, cfg, "someone-elses-state")
	})
	if status != http.StatusBadRequest {
		t.Errorf("callback answered %d, want 400", status)
	}
	if err != context.DeadlineExceeded {
		t.Fatalf("err: %v, want to keep waiting for the real callback", err)
	}
}

func TestLoginReusesAndRefreshesTheSavedToken(t *testing.T) {
	var challenge string
	cfg, ln := testConfig(t, tokenServer(t, &challenge).URL)
	_ = ln.Close()
	path := filepath.Join(t.TempDir(), "music-ai-agent", "spotify-token.json")
	expired := &oauth2.Token{AccessToken: "old", RefreshToken: "refresh-me", Expiry: time.Now().Add(-time.Hour)}
	if err := saveToken(path, expired); err != nil {
		t.Fatal(err)
	}

	_, err := Login(context.Background(), cfg, path, func(string) {
		t.Error("asked to log in again despite a saved token")
	})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := loadToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.AccessToken != "refreshed" || saved.RefreshToken != "refresh-me" {
		t.Fatalf("saved token: %+v", saved)
	}
}
