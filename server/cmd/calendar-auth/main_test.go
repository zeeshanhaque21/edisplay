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
	"https://www.googleapis.com/auth/calendar.app.created " +
	"https://www.googleapis.com/auth/calendar.events.readonly"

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
	if len(tf.Scopes) != 4 {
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
	// Only one of the four required scopes granted.
	seam := &fakeSeam{tok: tokWithScopes("https://www.googleapis.com/auth/calendar.events.owned"), identity: "zhaque.mail@gmail.com"}

	if _, err := provision(context.Background(), seam, "code", "zhaque.mail@gmail.com"); err == nil {
		t.Fatal("expected insufficient-scope rejection")
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("no token file may exist on insufficient scopes")
	}
}

// TestProvisionRejectsLegacyThreeGrant proves the pre-repair three-scope grant
// (the set the operator helper requested before calendar.events.readonly was
// added) is now refused fail-closed, so an old credential cannot silently serve
// shared calendars it cannot read.
func TestProvisionRejectsLegacyThreeGrant(t *testing.T) {
	legacy := "https://www.googleapis.com/auth/calendar.events.owned " +
		"https://www.googleapis.com/auth/calendar.calendarlist.readonly " +
		"https://www.googleapis.com/auth/calendar.app.created"
	seam := &fakeSeam{tok: tokWithScopes(legacy), identity: "zhaque.mail@gmail.com"}
	if _, err := provision(context.Background(), seam, "code", "zhaque.mail@gmail.com"); err == nil {
		t.Fatal("expected rejection of the legacy three-scope grant")
	}
}

// TestRequiredScopesExactSet locks the requested scope set to the four
// Calendar-only grants: events on owned calendars, calendar list read, app
// created calendar, and read events on shared calendars. A drift in either
// direction (added or dropped scope) fails this test.
func TestRequiredScopesExactSet(t *testing.T) {
	want := []string{
		"https://www.googleapis.com/auth/calendar.events.owned",
		"https://www.googleapis.com/auth/calendar.calendarlist.readonly",
		"https://www.googleapis.com/auth/calendar.app.created",
		"https://www.googleapis.com/auth/calendar.events.readonly",
	}
	if len(requiredScopes) != len(want) {
		t.Fatalf("requiredScopes = %v, want exactly %v", requiredScopes, want)
	}
	got := map[string]bool{}
	for _, s := range requiredScopes {
		got[s] = true
	}
	for _, s := range want {
		if !got[s] {
			t.Fatalf("requiredScopes missing %q; have %v", s, requiredScopes)
		}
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

// TestWriteTokenRefusesExistingFile proves the write itself, not just the
// caller's stat, refuses to overwrite an existing credential. The pre-existing
// file's contents and mode must be untouched.
func TestWriteTokenRefusesExistingFile(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "token.json")
	sentinel := []byte("SENTINEL-EXISTING-CREDENTIAL\n")
	if err := os.WriteFile(out, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}
	tf := tokenFile{AccessToken: "a", RefreshToken: "r", Scopes: []string{"s"}, Account: "zhaque.mail@gmail.com"}
	if err := writeToken(out, tf); err == nil {
		t.Fatal("expected refusal to overwrite an existing token file")
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(sentinel) {
		t.Fatalf("existing file was modified: %q", got)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("existing mode changed: %o", info.Mode().Perm())
	}
}

// TestWriteTokenRefusesSymlink proves a symlink at the output path is not
// followed into (and truncated as) its target.
func TestWriteTokenRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("TARGET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	tf := tokenFile{RefreshToken: "r"}
	if err := writeToken(link, tf); err == nil {
		t.Fatal("expected refusal to write through a symlink")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "TARGET\n" {
		t.Fatalf("symlink target was modified: %q", got)
	}
}

// TestWriteTokenCreatesNewFile0600 proves the happy path still creates a fresh
// credential at 0600.
func TestWriteTokenCreatesNewFile0600(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "token.json")
	tf := tokenFile{AccessToken: "a", RefreshToken: "r", Scopes: []string{"s"}, Account: "zhaque.mail@gmail.com"}
	if err := writeToken(out, tf); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode = %o, want 0600", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(out)
	var got tokenFile
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.RefreshToken != "r" {
		t.Fatalf("credential not written: %+v", got)
	}
}
