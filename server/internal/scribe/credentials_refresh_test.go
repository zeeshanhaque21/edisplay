package scribe

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCalendarRefreshSurvivesCancelledStartupContext(t *testing.T) {
	refreshes := 0
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/token" {
			refreshes++
			w.Write([]byte(`{"access_token":"FAKE_REFRESHED","token_type":"Bearer","expires_in":3600}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer FAKE_REFRESHED" {
			t.Error("calendar call did not use refreshed credential")
		}
		w.Write([]byte(`{"items":[]}`))
	}))
	defer fake.Close()
	old := googleTokenEndpoint
	googleTokenEndpoint.TokenURL = fake.URL + "/token"
	defer func() { googleTokenEndpoint = old }()
	path := filepath.Join(t.TempDir(), "fake.json")
	body, _ := json.Marshal(tokenFile{AccessToken: "FAKE_EXPIRED", RefreshToken: "FAKE_REFRESH", Expiry: time.Now().Add(-time.Hour), Scopes: RequiredCalendarScopes})
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	client, err := LoadCalendarCredentials(ctx, CredentialOptions{Path: path, ClientID: "FAKE_CLIENT", ClientSecret: "FAKE_SECRET", BaseURL: fake.URL})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListCalendars(context.Background()); err != nil || refreshes != 1 {
		t.Fatalf("refresh after startup cancellation: err=%v calls=%d", err, refreshes)
	}
}
