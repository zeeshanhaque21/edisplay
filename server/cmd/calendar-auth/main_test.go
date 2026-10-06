package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// fakeSeam is an injectable verifySeam. It returns a canned token or error and a
// canned identity or error, so provision()'s verification and persistence logic
// runs end to end with no consent, network, or real credential.
type fakeSeam struct {
	tok      *oauth2.Token
	tokErr   error
	identity string
	idErr    error
	// idCalled records that the identity seam (Calendar path) was invoked.
	idCalled bool
}

func (f *fakeSeam) Exchange(ctx context.Context, code string) (*oauth2.Token, error) {
	if f.tokErr != nil {
		return nil, f.tokErr
	}
	return f.tok, nil
}

func (f *fakeSeam) Identity(ctx context.Context, tok *oauth2.Token) (string, error) {
	f.idCalled = true
	if f.idErr != nil {
		return "", f.idErr
	}
	return f.identity, nil
}

// tokWithScopes builds an oauth2.Token whose raw response carries a scope
// string, matching how Google returns granted scopes.
func tokWithScopes(scope string) *oauth2.Token {
	t := &oauth2.Token{
		AccessToken:  "ya29.fake-access",
		TokenType:    "Bearer",
		RefreshToken: "1//fake-refresh",
		Expiry:       time.Now().Add(time.Hour),
	}
	if scope != "" {
		return t.WithExtra(map[string]any{"scope": scope})
	}
	return t
}

const allScopes = "https://www.googleapis.com/auth/calendar.events.owned " +
	"https://www.googleapis.com/auth/calendar.calendarlist.readonly " +
	"https://www.googleapis.com/auth/calendar.app.created"

func TestProvisionWritesVerifiedCalendarOnlyCredential(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "token.json")
	seam := &fakeSeam{tok: tokWithScopes(allScopes), identity: "zhaque.mail@gmail.com"}

	tf, err := provision(context.Background(), seam, "auth-code", "zhaque.mail@gmail.com")
	if err != nil {
		t.Fatal(err)
	}
	if !seam.idCalled {
		t.Fatal("identity seam was not used for account verification")
	}
	if tf.Account != "zhaque.mail@gmail.com" {
		t.Fatalf("account = %q", tf.Account)
	}
	if len(tf.Scopes) != 3 {
		t.Fatalf("scopes = %v", tf.Scopes)
	}
	// The caller persists only after verification; assert the file shape and mode
	// through writeToken, the write path run() uses.
	if err := writeToken(out, tf); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode = %o, want 0600", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(out)
	var got tokenFile
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.RefreshToken == "" || got.Account != "zhaque.mail@gmail.com" {
		t.Fatalf("persisted credential malformed: %+v", got)
	}
}

// M1: the identity must come from the Calendar-authorized seam. A fake that
// fails the identity seam must make provisioning fail closed and write nothing.
func TestProvisionFailsClosedWhenIdentityUnavailable(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "token.json")
	seam := &fakeSeam{tok: tokWithScopes(allScopes), idErr: errors.New("no primary calendar")}

	if _, err := provision(context.Background(), seam, "code", "zhaque.mail@gmail.com"); err == nil {
		t.Fatal("expected failure when identity seam errors")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("no token file may exist after a failed identity check")
	}
}

// M1: a token that resolves to the wrong account must fail closed.
func TestProvisionRejectsWrongAccount(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "token.json")
	seam := &fakeSeam{tok: tokWithScopes(allScopes), identity: "[[PSR2:pL9GxKuTIy]]"}

	_, err := provision(context.Background(), seam, "code", "zhaque.mail@gmail.com")
	if err == nil {
		t.Fatal("expected wrong-account rejection")
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("no token file may exist after a wrong-account failure")
	}
}

// M2: a token response without a scope string must fail closed, never infer the
// grant from the requested scopes.
func TestProvisionRejectsMissingGrantedScopes(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "token.json")
	seam := &fakeSeam{tok: tokWithScopes(""), identity: "zhaque.mail@gmail.com"}

	_, err := provision(context.Background(), seam, "code", "zhaque.mail@gmail.com")
	if err == nil {
		t.Fatal("expected failure when granted scopes are absent")
	}
	if seam.idCalled {
		t.Fatal("identity must not be consulted when scopes are unverifiable")
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("no token file may exist when scopes are unverifiable")
	}
}

func TestProvisionRejectsInsufficientScopes(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "token.json")
	// Only one of the three required scopes granted.
	seam := &fakeSeam{tok: tokWithScopes("https://www.googleapis.com/auth/calendar.events.owned"), identity: "zhaque.mail@gmail.com"}

	if _, err := provision(context.Background(), seam, "code", "zhaque.mail@gmail.com"); err == nil {
		t.Fatal("expected insufficient-scope rejection")
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("no token file may exist on insufficient scopes")
	}
}

func TestProvisionRejectsMalformedScopes(t *testing.T) {
	// A non-string scope extra means we cannot parse grants; fail closed.
	tok := tokWithScopes("x")
	tok = tok.WithExtra(map[string]any{"scope": 12345})
	seam := &fakeSeam{tok: tok, identity: "zhaque.mail@gmail.com"}
	if _, err := provision(context.Background(), seam, "code", "zhaque.mail@gmail.com"); err == nil {
		t.Fatal("expected malformed-scope rejection")
	}
}

func TestProvisionRejectsMissingRefreshToken(t *testing.T) {
	tok := tokWithScopes(allScopes)
	tok.RefreshToken = ""
	seam := &fakeSeam{tok: tok, identity: "zhaque.mail@gmail.com"}
	if _, err := provision(context.Background(), seam, "code", "zhaque.mail@gmail.com"); err == nil {
		t.Fatal("expected missing-refresh-token rejection")
	}
}

// The declared requested scopes must stay Calendar-only: no identity/email/
// openid/userinfo scope may be added by this repair.
func TestRequiredScopesAreCalendarOnly(t *testing.T) {
	for _, s := range requiredScopes {
		for _, banned := range []string{"userinfo", "openid", "email", "/userinfo.email", "plus.me", "userinfo.profile"} {
			if strings.Contains(s, banned) {
				t.Fatalf("scope %q contains banned identity scope %q", s, banned)
			}
		}
		if !strings.HasPrefix(s, "https://www.googleapis.com/auth/calendar") {
			t.Fatalf("scope %q is not a Calendar scope", s)
		}
	}
}

// The helper must not call the identity endpoint that the Calendar-only scopes
// cannot authorize. This is a source-level guard against regression.
func TestHelperHasNoUserinfoEndpoint(t *testing.T) {
	raw, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"/oauth2/v3/userinfo", "/oauth2/v2/userinfo", "oauth2/v1/userinfo"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("main.go still calls the identity endpoint %q", banned)
		}
	}
}
