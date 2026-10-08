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
//     token file, so a mis-scoped or wrong-account token fails loudly at
//     provisioning time.
//
// The operator supplies a client credentials JSON (the "installed" or "web"
// form from the Google Cloud console) and an output path. The token file it
// writes is what the server's runtime token source loads.
//
// This command performs no network I/O beyond the OAuth token endpoint and the
// Calendar API the token it just obtained is authorized for. The Google OAuth
// endpoint is defined locally to avoid the heavy golang.org/x/oauth2/google
// package and its cloud metadata dependency.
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

	"edisplay/internal/calendar"
)

// googleEndpoint is the Google OAuth2 authorization and token endpoint. It is
// defined locally to avoid the heavy golang.org/x/oauth2/google package and its
// cloud metadata dependency.
var googleEndpoint = oauth2.Endpoint{
	AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
	TokenURL:  "https://oauth2.googleapis.com/token",
	AuthStyle: oauth2.AuthStyleInParams,
}

// requiredScopes is the minimum scope set for the approved calendar features:
// manage events on owned calendars, read the calendar list and its roles,
// create/use the app's own Focus Log calendar, and read events on shared
// calendars the account can see (calendar.events.readonly, so reader-only shared
// calendars are readable). It mirrors the runtime's RequiredCalendarScopes.
//
// These are the ONLY scopes the helper ever requests. Account verification uses
// the calendarList primary entry (see calendar.Client.AccountIdentity) rather
// than an identity/userinfo endpoint, so no identity/email/openid scope is
// needed or added.
var requiredScopes = []string{
	"https://www.googleapis.com/auth/calendar.events.owned",
	"https://www.googleapis.com/auth/calendar.calendarlist.readonly",
	"https://www.googleapis.com/auth/calendar.app.created",
	"https://www.googleapis.com/auth/calendar.events.readonly",
}

// tokenFile is the credential the helper persists for the server runtime.
type tokenFile struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type,omitempty"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry,omitempty"`
	Scopes       []string  `json:"scopes"`
	Account      string    `json:"account"`
}

// verifySeam is the injectable boundary the helper's verification logic runs
// through. Tests supply a fake so the complete flow - consent code exchange,
// granted-scope verification, account identity, credential write - can be
// exercised end to end without any real consent, token, or network call.
type verifySeam interface {
	// Exchange turns an authorization code into a token.
	Exchange(ctx context.Context, code string) (*oauth2.Token, error)
	// Identity returns the authenticated account identity for tok, using only
	// the Calendar-authorized seam.
	Identity(ctx context.Context, tok *oauth2.Token) (string, error)
}

// prodSeam is the real seam: the OAuth config's Exchange plus a Calendar client
// built from the exchanged token.
type prodSeam struct{ cfg *oauth2.Config }

func (p prodSeam) Exchange(ctx context.Context, code string) (*oauth2.Token, error) {
	return p.cfg.Exchange(ctx, code)
}

func (p prodSeam) Identity(ctx context.Context, tok *oauth2.Token) (string, error) {
	c, err := calendar.New(p.cfg.Client(ctx, tok))
	if err != nil {
		return "", err
	}
	return c.AccountIdentity(ctx)
}

func main() {
	if err := run(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "calendar-auth:", err)
		os.Exit(1)
	}
}

// provision performs the post-consent half of the flow: it exchanges the code,
// verifies the granted scopes fail-closed, verifies the account identity via the
// Calendar seam, and returns the verified credential. It is separated from
// consent and persistence so a fake seam can drive the whole
// verification-and-write path in tests.
func provision(ctx context.Context, seam verifySeam, code, expectedAccount string) (tokenFile, error) {
	var tf tokenFile
	tok, err := seam.Exchange(ctx, code)
	if err != nil {
		return tf, fmt.Errorf("token exchange: %w", err)
	}
	if tok.RefreshToken == "" {
		return tf, errors.New("no refresh token returned; revoke the app's access and retry with prompt=consent")
	}

	// M2: granted scopes must be present in the token response. We never infer
	// granted scopes from what we requested, so a token that omits its scope
	// string fails closed rather than being treated as fully verified.
	granted, err := splitScopes(tok)
	if err != nil {
		return tf, err
	}
	if err := verifyScopes(granted); err != nil {
		return tf, err
	}

	// M1: account identity comes from the Calendar-authorized seam, not from an
	// identity endpoint the Calendar-only scopes cannot call.
	identity, err := seam.Identity(ctx, tok)
	if err != nil {
		return tf, fmt.Errorf("verify account: %w", err)
	}
	if expectedAccount != "" && !strings.EqualFold(identity, expectedAccount) {
		return tf, fmt.Errorf("token belongs to %s, expected %s", identity, expectedAccount)
	}

	tf = tokenFile{
		AccessToken:  tok.AccessToken,
		TokenType:    tok.TokenType,
		RefreshToken: tok.RefreshToken,
		Expiry:       tok.Expiry,
		Scopes:       granted,
		Account:      identity,
	}
	return tf, nil
}

func run(out io.Writer) error {
	credsPath := flag.String("credentials", "", "path to the Google OAuth client credentials JSON (installed or web)")
	fileOut := flag.String("out", "", "path to write the token file (created 0600)")
	port := flag.Int("port", 8790, "local port for the loopback redirect")
	account := flag.String("account", "", "expected account email; provisioning fails on mismatch")
	noBrowserHint := flag.Bool("print-url-only", false, "only print the consent URL and exit; do not listen for the callback")
	flag.Parse()

	if *credsPath == "" || *fileOut == "" {
		return errors.New("-credentials and -out are required")
	}
	if _, err := os.Stat(*fileOut); err == nil {
		return fmt.Errorf("refusing to overwrite existing token file %s", *fileOut)
	}

	cfg, err := loadConfig(*credsPath, *port)
	if err != nil {
		return err
	}

	state := randomState()
	authURL := cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"))
	fmt.Fprintln(out, "Open this URL in a browser signed in as the expected account and approve the Calendar scopes:")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "  "+authURL)
	fmt.Fprintln(out)
	if *noBrowserHint {
		return nil
	}

	code, err := waitForCode(cfg, state, *port)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tf, err := provision(ctx, prodSeam{cfg: cfg}, code, *account)
	if err != nil {
		return err
	}

	fmt.Fprintln(out, "Verified account:", tf.Account)
	fmt.Fprintln(out, "Granted scopes:")
	for _, s := range tf.Scopes {
		fmt.Fprintln(out, "  ", s)
	}

	// The credential is written only after every verification above passed, so
	// no usable token file exists on any failure path.
	return writeToken(*fileOut, tf)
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

// splitScopes reads the granted scope string from the token response. Google
// returns granted scopes space-separated in the raw token response.
//
// It never substitutes the requested scopes: an absent or empty scope string
// means the grant could not be verified and is a hard error, so verifyScopes
// cannot be satisfied by inference.
func splitScopes(tok *oauth2.Token) ([]string, error) {
	raw, ok := tok.Extra("scope").(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, errors.New("token response carries no granted scope; cannot verify authorization (refusing to infer from requested scopes)")
	}
	return strings.Fields(raw), nil
}

// writeToken writes the credential with O_CREATE|O_EXCL at 0600 so the write
// itself refuses to touch an existing path or a symlink, rather than relying on
// the caller's earlier stat. An existing file's contents and mode are never
// changed. On a write error, only a file this call actually created is removed
// (verified by inode identity), so a pre-existing user file is never deleted
// and the original error is never masked.
func writeToken(path string, tf tokenFile) error {
	b, err := json.MarshalIndent(tf, "", "  ")
	if err != nil {
		return err
	}
	// O_EXCL: fail if the path exists (including a symlink), so an existing
	// credential is never truncated or re-chmodded.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, werr := f.Write(b); werr != nil {
		// Remove only the file we just created, so a raced pre-existing file is
		// not deleted. Verify identity via os.SameFile before removing. The
		// original write error is always what we return.
		created, statErr := f.Stat()
		_ = f.Close()
		if statErr == nil {
			if cur, curErr := os.Stat(path); curErr == nil && os.SameFile(created, cur) {
				_ = os.Remove(path)
			}
		}
		return werr
	}
	// 0600 is applied by O_CREATE on creation; the mode is already correct.
	return f.Close()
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
