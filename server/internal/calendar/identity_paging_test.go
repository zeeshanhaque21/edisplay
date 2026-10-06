package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// pagingGoogle serves a paginated /users/me/calendarList: page 1 has only
// non-primary entries plus a nextPageToken, page 2 carries the primary entry
// with the real account id.
func pagingGoogle(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/users/me/calendarList", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		token := q.Get("pageToken")
		var resp wireCalendarList
		switch token {
		case "":
			for i := 0; i < 3; i++ {
				resp.Items = append(resp.Items, wireCalendarListEntry{
					ID: fmt.Sprintf("shared-%d", i), Summary: "Shared", AccessRole: "writer",
				})
			}
			resp.NextPageToken = "page-2"
		case "page-2":
			resp.Items = append(resp.Items,
				wireCalendarListEntry{ID: "zhaque.mail@gmail.com", Summary: "Me", AccessRole: "owner", Primary: true},
			)
		default:
			http.Error(w, `{"error":{"code":400}}`, http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(resp)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestAccountIdentityFindsPrimaryOnLaterPage reproduces the Low finding: the
// primary entry beyond page 1 must still resolve the identity.
func TestAccountIdentityFindsPrimaryOnLaterPage(t *testing.T) {
	srv := pagingGoogle(t)
	c, err := NewWithBase(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.AccountIdentity(context.Background())
	if err != nil {
		t.Fatalf("expected identity from page 2, got error: %v", err)
	}
	if got != "zhaque.mail@gmail.com" {
		t.Fatalf("identity = %q, want account id", got)
	}
}

// TestAccountIdentityRejectsAmbiguityAcrossPages proves two primaries spread
// across pages are still an error, not "first wins".
func TestAccountIdentityRejectsAmbiguityAcrossPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var resp wireCalendarList
		if r.URL.Query().Get("pageToken") == "" {
			resp.Items = []wireCalendarListEntry{{ID: "me@example.com", Primary: true, AccessRole: "owner"}}
			resp.NextPageToken = "p2"
		} else {
			resp.Items = []wireCalendarListEntry{{ID: "b@example.com", Primary: true, AccessRole: "owner"}}
		}
		json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	c, _ := NewWithBase(srv.URL, srv.Client())
	if _, err := c.AccountIdentity(context.Background()); err == nil {
		t.Fatal("expected ambiguity error across pages")
	}
}

// TestAccountIdentityPropagatesLaterPageFailure proves a failure on a later page
// is returned, never masked into a false no-primary success.
func TestAccountIdentityPropagatesLaterPageFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("pageToken") == "" {
			json.NewEncoder(w).Encode(wireCalendarList{NextPageToken: "p2", Items: []wireCalendarListEntry{{ID: "shared", AccessRole: "writer"}}})
			return
		}
		http.Error(w, `{"error":{"code":500}}`, http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c, _ := NewWithBase(srv.URL, srv.Client())
	if _, err := c.AccountIdentity(context.Background()); err == nil {
		t.Fatal("expected later-page failure to propagate")
	}
}

// TestAccountIdentityPageLimitIsBounded proves a server that never terminates
// pagination cannot make AccountIdentity loop forever; the bounded limit is an
// error, not a silent truncation.
func TestAccountIdentityPageLimitIsBounded(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(wireCalendarList{
			Items:         []wireCalendarListEntry{{ID: "shared", AccessRole: "writer"}},
			NextPageToken: "always-more",
		})
	}))
	t.Cleanup(srv.Close)
	c, _ := NewWithBase(srv.URL, srv.Client())
	if _, err := c.AccountIdentity(context.Background()); err == nil {
		t.Fatal("expected page-limit error for non-terminating pagination")
	}
	if calls > maxPages {
		t.Fatalf("paging exceeded maxPages: %d calls", calls)
	}
}
