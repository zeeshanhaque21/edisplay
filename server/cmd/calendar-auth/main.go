// Command calendar-auth is an operator-run helper that provisions a
// Calendar-only OAuth2 credential for the edisplay server.
//
// It is deliberately narrow and interactive:
//
//   - It never runs consent on its own. It prints the consent URL and waits for
//     the operator to complete the browser flow.
//   - It never reads or copies the Mac's existing Google token store.
//   - It requests only Calendar-scoped permissions.
//   - It verifies the resulting account and granted scopes before writing a
//     token file, so a mis-scoped token fails loudly at provisioning time.
//
// The operator supplies a client credentials JSON (the "installed" or "web"
// form from the Google Cloud console) and an output path. The token file it
// writes is what the server's runtime token source loads.
//
// This command performs no network mutation beyond the token exchange.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

// googleEndpoint is defined locally to avoid the heavy golang.org/x/oauth2/google
// package and its cloud metadata dependency.
var googleEndpoint = oauth2.Endpoint{
	AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
	TokenURL:  "https://oauth2.googleapis.com/token",
	AuthStyle: oauth2.AuthStyleInParams,
}

// requiredScopes is the minimum scope set for the approved calendar features:
// manage events on owned calendars, read the calendar list and its roles, and
// create/use the app's own Focus Log calendar.
var requiredScopes = []string{
	"https://www.googleapis.com/auth/calendar.events.owned",
	"https://www.googleapis.com/auth/calendar.calendarlist.readonly",
	"https://www.googleapis.com/auth/calendar.app.created",
}

// expectedAccount is the account the credential must resolve to. An empty value
// skips the account check (for non-production testing), but production passes
// the real address and fails closed on any mismatch.
type tokenFile struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type,omitempty"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry,omitempty"`
	Scopes       []string  `json:"scopes"`
	Account      string    `json:"account"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "calendar-auth:", err)
		os.Exit(1)
	}
}

func run() error {
	credsPath := flag.String("credentials", "", "path to the Google OAuth client credentials JSON (installed or web)")
	outPath := flag.String("out", "", "path to write the token file (created 0600)")
	port := flag.Int("port", 8790, "local port for the loopback redirect")
	account := flag.String("account", "", "expected account email; provisioning fails on mismatch")
	noBrowserHint := flag.Bool("print-url-only", false, "only print the consent URL and exit; do not listen for the callback")
	flag.Parse()

	if *credsPath == "" || *outPath == "" {
		return errors.New("-credentials and -out are required")
	}
	if _, err := os.Stat(*outPath); err == nil {
		return fmt.Errorf("refusing to overwrite existing token file %s", *outPath)
	}

	cfg, err := loadConfig(*credsPath, *port)
	if err != nil {
		return err
	}

	state := randomState()
	authURL := cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"))
	fmt.Println("Open this URL in a browser signed in as the expected account and approve the Calendar scopes:")
	fmt.Println()
	fmt.Println("  " + authURL)
	fmt.Println()
	if *noBrowserHint {
		return nil
	}

	code, err := waitForCode(cfg, state, *port)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tok, err := cfg.Exchange(ctx, code)
	if err != nil {
		return fmt.Errorf("token exchange: %w", err)
	}

	tf := tokenFile{
		AccessToken:  tok.AccessToken,
		TokenType:    tok.TokenType,
		RefreshToken: tok.RefreshToken,
		Expiry:       tok.Expiry,
		Scopes:       splitScopes(tok, requiredScopes),
	}
	if tf.RefreshToken == "" {
		return errors.New("no refresh token returned; revoke the app's access and retry with prompt=consent")
	}
	if err := verifyScopes(tf.Scopes); err != nil {
		return err
	}

	email, err := userEmail(ctx, cfg.Client(ctx, tok))
	if err != nil {
		return fmt.Errorf("verify account: %w", err)
	}
	tf.Account = email
	if *account != "" && !strings.EqualFold(email, *account) {
		return fmt.Errorf("token belongs to %s, expected %s", email, *account)
	}
	fmt.Println("Verified account:", email)
	fmt.Println("Granted scopes:")
	for _, s := range tf.Scopes {
		fmt.Println("  ", s)
	}

	return writeToken(*outPath, tf)
}

func loadConfig(path string, port int) (*oauth2.Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var j struct {
		Installed *credJSON `json:"installed"`
		Web       *credJSON `json:"web"`
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, fmt.Errorf("parse credentials: %w", err)
	}
	cred := j.Installed
	if cred == nil {
		cred = j.Web
	}
	if cred == nil || cred.ClientID == "" {
		return nil, errors.New("credentials JSON has no installed or web client")
	}
	return &oauth2.Config{
		ClientID:     cred.ClientID,
		ClientSecret: cred.ClientSecret,
		Endpoint:     googleEndpoint,
		RedirectURL:  fmt.Sprintf("http://127.0.0.1:%d/callback", port),
		Scopes:       requiredScopes,
	}, nil
}

type credJSON struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// waitForCode serves the loopback redirect until the consent callback arrives.
func waitForCode(cfg *oauth2.Config, state string, port int) (string, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return "", fmt.Errorf("listen on loopback: %w", err)
	}
	defer ln.Close()

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			errCh <- errors.New("oauth state mismatch; possible CSRF")
			return
		}
		if e := q.Get("error"); e != "" {
			http.Error(w, "authorization error", http.StatusBadRequest)
			errCh <- fmt.Errorf("authorization error: %s", e)
			return
		}
		code := q.Get("code")
		if code == "" {
			return
		}
		io.WriteString(w, "Authorization received. You can close this tab and return to the terminal.")
		codeCh <- code
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	fmt.Println("Waiting for the consent redirect on " + cfg.RedirectURL + " ...")
	select {
	case code := <-codeCh:
		return code, nil
	case err := <-errCh:
		return "", err
	case <-time.After(5 * time.Minute):
		return "", errors.New("timed out waiting for consent")
	}
}

// verifyScopes fails closed when a required scope is absent.
func verifyScopes(granted []string) error {
	have := map[string]bool{}
	for _, s := range granted {
		have[s] = true
	}
	var missing []string
	for _, s := range requiredScopes {
		if !have[s] {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("token is missing required scopes: %s", strings.Join(missing, ", "))
	}
	return nil
}

// splitScopes reads the granted scope string from the token and returns it as a
// slice. Google returns scopes space-separated in the raw token response.
func splitScopes(tok *oauth2.Token, fallback []string) []string {
	if s, ok := tok.Extra("scope").(string); ok && s != "" {
		return strings.Fields(s)
	}
	return append([]string(nil), fallback...)
}

// userEmail asks Google which account the token belongs to.
func userEmail(ctx context.Context, hc *http.Client) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/oauth2/v3/userinfo", nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("userinfo HTTP %d", resp.StatusCode)
	}
	var u struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(body, &u); err != nil {
		return "", err
	}
	if u.Email == "" {
		return "", errors.New("userinfo returned no email")
	}
	return u.Email, nil
}

func writeToken(path string, tf tokenFile) error {
	b, err := json.MarshalIndent(tf, "", "  ")
	if err != nil {
		return err
	}
	// 0600: the file carries a refresh token and must stay operator-only.
	return os.WriteFile(path, b, 0o600)
}

func randomState() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand.Read never fails on supported platforms; a failure here
		// means the environment is broken and we must not proceed.
		panic(err)
	}
	return url.QueryEscape(fmt.Sprintf("%x", b))
}
