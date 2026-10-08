package scribe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"edisplay/internal/calendar"
)

// RequiredCalendarScopes is the exact scope set the runtime calendar credential
// must carry. It mirrors the operator helper (calendar-auth): manage events on
// owned calendars, read the calendar list and roles, create/use the app's own
// Focus Log calendar, and read events on shared calendars the account can see
// (calendar.events.readonly). A token that is missing any of these is refused at
// load time rather than failing on a later request. The set stays Calendar-only:
// no gmail, drive, userinfo or openid scope is ever required.
var RequiredCalendarScopes = []string{
	"https://www.googleapis.com/auth/calendar.events.owned",
	"https://www.googleapis.com/auth/calendar.calendarlist.readonly",
	"https://www.googleapis.com/auth/calendar.app.created",
	"https://www.googleapis.com/auth/calendar.events.readonly",
}

// tokenFile is the operator-written Calendar-only credential the runtime loads.
// It is byte-compatible with the file calendar-auth writes. The struct never
// marshals a token anywhere in this package.
type tokenFile struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type,omitempty"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry,omitempty"`
	Scopes       []string  `json:"scopes"`
	Account      string    `json:"account"`
}

// googleTokenEndpoint is the OAuth2 token endpoint for refresh. It is defined
// locally to avoid the heavy golang.org/x/oauth2/google package and its cloud
// metadata dependency, matching calendar-auth.
var googleTokenEndpoint = oauth2.Endpoint{
	AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
	TokenURL:  "https://oauth2.googleapis.com/token",
	AuthStyle: oauth2.AuthStyleInParams,
}

// CredentialOptions configures loading a runtime calendar credential.
type CredentialOptions struct {
	// Path is the operator-written token file. It is read once at startup.
	Path string
	// ClientID and ClientSecret are the OAuth client for refresh. They are the
	// server's own client, not the device's.
	ClientID     string
	ClientSecret string
	// BaseURL overrides the Calendar API root (tests point it at a fake).
	BaseURL string
	// ExpectedAccount, when set, must match the token file's account.
	ExpectedAccount string
	// HTTPClient optionally injects the transport (tests). When nil, the
	// standard client is used; the token source still refreshes on demand.
	HTTPClient *http.Client
}

// LoadCalendarCredentials reads a Calendar-only token file, validates its
// account and granted scopes fail-closed, and returns a calendar.Client whose
// transport refreshes the access token on demand.
//
// It never logs, returns or otherwise exposes the token or refresh token. A
// file that is world- or group-readable is refused so an operator-owned secret
// cannot be silently exposed to other local users.
func LoadCalendarCredentials(ctx context.Context, opt CredentialOptions) (*calendar.Client, error) {
	if opt.Path == "" {
		return nil, errors.New("scribe: calendar credential path is required")
	}
	if err := checkTokenFileMode(opt.Path); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(opt.Path)
	if err != nil {
		return nil, fmt.Errorf("scribe: read calendar credential: %w", err)
	}
	var tf tokenFile
	if err := json.Unmarshal(b, &tf); err != nil {
		return nil, fmt.Errorf("scribe: parse calendar credential: %w", err)
	}
	if strings.TrimSpace(tf.RefreshToken) == "" && strings.TrimSpace(tf.AccessToken) == "" {
		return nil, errors.New("scribe: calendar credential has no access or refresh token")
	}
	if err := verifyGrantedScopes(tf.Scopes); err != nil {
		return nil, err
	}
	if opt.ExpectedAccount != "" && !strings.EqualFold(strings.TrimSpace(tf.Account), strings.TrimSpace(opt.ExpectedAccount)) {
		return nil, fmt.Errorf("scribe: calendar credential belongs to %q, expected %q", tf.Account, opt.ExpectedAccount)
	}

	tok := &oauth2.Token{
		AccessToken:  tf.AccessToken,
		TokenType:    defaultTokenType(tf.TokenType),
		RefreshToken: tf.RefreshToken,
		Expiry:       tf.Expiry,
	}
	if len(tf.Scopes) > 0 {
		tok = tok.WithExtra(map[string]any{"scope": strings.Join(tf.Scopes, " ")})
	}
	base := opt.HTTPClient
	if base == nil {
		base = http.DefaultClient
	}
	var src oauth2.TokenSource
	if opt.ClientID != "" && opt.ClientSecret != "" && tf.RefreshToken != "" {
		cfg := &oauth2.Config{ClientID: opt.ClientID, ClientSecret: opt.ClientSecret, Endpoint: googleTokenEndpoint}
		// Refresh outlives startup validation; wireScribe cancels its load context.
		refreshClient := *base
		if refreshClient.Timeout == 0 {
			refreshClient.Timeout = 15 * time.Second
		}
		src = cfg.TokenSource(context.WithValue(context.WithoutCancel(ctx), oauth2.HTTPClient, &refreshClient), tok)
	} else {
		// No refresh client configured: the loaded access token is used as-is
		// until it expires. This still fails closed at request time.
		src = oauth2.StaticTokenSource(tok)
	}
	hc := &http.Client{Transport: &oauth2.Transport{Source: oauth2.ReuseTokenSource(tok, src), Base: base.Transport}}
	if opt.BaseURL != "" {
		return calendar.NewWithBase(opt.BaseURL, hc)
	}
	return calendar.New(hc)
}

// VerifyAccount confirms the credential's Calendar identity by calling the
// Calendar seam's authoritative primary-calendar identity, using only the
// calendarList read scope. It returns the verified account.
func VerifyAccount(ctx context.Context, c *calendar.Client) (string, error) {
	if c == nil {
		return "", errors.New("scribe: no calendar client to verify")
	}
	return c.AccountIdentity(ctx)
}

// checkTokenFileMode refuses a token file readable by group or other. A missing
// mode bit for the owner is also refused.
func checkTokenFileMode(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("scribe: stat calendar credential: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("scribe: calendar credential %s is readable beyond the owner (mode %o)", path, info.Mode().Perm())
	}
	return nil
}

// verifyGrantedScopes fails closed when any required scope is absent.
func verifyGrantedScopes(granted []string) error {
	have := map[string]bool{}
	for _, s := range granted {
		have[s] = true
	}
	var missing []string
	for _, s := range RequiredCalendarScopes {
		if !have[s] {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("scribe: calendar credential is missing required scopes: %s", strings.Join(missing, ", "))
	}
	return nil
}

func defaultTokenType(t string) string {
	if strings.TrimSpace(t) == "" {
		return "Bearer"
	}
	return t
}
