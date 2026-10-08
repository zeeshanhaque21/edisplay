package calendar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestAccountIdentityUsesPrimaryCalendarID proves the identity seam reads the
// calendarList entry flagged primary (whose id is the account identity) and
// does not rely on the request-time "primary" keyword alias.
func TestAccountIdentityUsesPrimaryCalendarID(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("me@example.com", "Me", "owner", "")
	f.calendars["me@example.com"].primary = true
	// A writable shared calendar that is NOT primary must not be chosen.
	f.addCalendar("shared@group.calendar.google.com", "Shared", "writer", "")

	c := newTestClient(t, f)
	got, err := c.AccountIdentity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "me@example.com" {
		t.Fatalf("identity = %q, want me@example.com", got)
	}
}

func TestAccountIdentityFailsClosedWithoutPrimary(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("a@example.com", "A", "owner", "")
	f.addCalendar("b@example.com", "B", "writer", "")

	c := newTestClient(t, f)
	if _, err := c.AccountIdentity(context.Background()); err == nil {
		t.Fatal("expected error when no primary calendar is present")
	}
}

func TestAccountIdentityFailsClosedOnAmbiguousPrimary(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("a@example.com", "A", "owner", "")
	f.calendars["a@example.com"].primary = true
	f.addCalendar("b@example.com", "B", "owner", "")
	f.calendars["b@example.com"].primary = true

	c := newTestClient(t, f)
	if _, err := c.AccountIdentity(context.Background()); err == nil {
		t.Fatal("expected error when more than one primary calendar is returned")
	}
}

func TestAccountIdentityPropagatesReadError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"code":403}}`, http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	c, err := NewWithBase(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AccountIdentity(context.Background()); err == nil {
		t.Fatal("expected error on forbidden calendarList read; must not fall back")
	}
}
