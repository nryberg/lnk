//go:build server

package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*LinkForwarder, http.Handler) {
	t.Helper()
	t.Setenv("DATA_DIR", t.TempDir())
	return openTestServer(t)
}

// openTestServer opens whatever database DATA_DIR currently points at.
func openTestServer(t *testing.T) (*LinkForwarder, http.Handler) {
	t.Helper()
	lf, err := NewLinkForwarder()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lf.Close() })
	return lf, lf.newRouter()
}

func request(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func mustRequest(t *testing.T, h http.Handler, method, path, body string) {
	t.Helper()
	if w := request(h, method, path, body); w.Code != http.StatusOK {
		t.Fatalf("%s %s: got %d %s", method, path, w.Code, w.Body)
	}
}

type listedLink struct {
	Shortcode string
	URL       string
	Hidden    bool
}

func list(t *testing.T, h http.Handler, query string) []listedLink {
	t.Helper()
	w := request(h, "GET", "/api/links?q="+url.QueryEscape(query), "")
	var resp struct{ Data []listedLink }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Data
}

func slugs(links []listedLink) string {
	var out []string
	for _, l := range links {
		out = append(out, l.Shortcode)
	}
	return strings.Join(out, ",")
}

func expectRedirect(t *testing.T, h http.Handler, slug, want string) {
	t.Helper()
	if got := request(h, "GET", "/"+slug, "").Header().Get("Location"); got != want {
		t.Errorf("/%s redirects to %q, want %q", slug, got, want)
	}
}

func TestDefaultListOmitsHiddenLinks(t *testing.T) {
	_, h := newTestServer(t)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"news","url":"news.com"}`)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"mail1","url":"mail.com/x","hidden":true}`)
	if got := slugs(list(t, h, "")); got != "news" {
		t.Errorf("listed %q, want only news", got)
	}
	expectRedirect(t, h, "mail1", "https://mail.com/x")
}

func TestSearch(t *testing.T) {
	_, h := newTestServer(t)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"news","url":"news.com"}`)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"Invoice","url":"mail.com/a_b?c=50%25","hidden":true}`)
	for query, want := range map[string]string{
		"invoice":  "Invoice",
		"MAIL.com": "Invoice",
		"new":      "news",
		"a_b":      "Invoice",
		"%":        "Invoice", // literal, not a wildcard
		"_":        "Invoice",
		"zzz":      "",
		"  ":       "news", // blank behaves like no search
	} {
		if got := slugs(list(t, h, query)); got != want {
			t.Errorf("search %q: got %q, want %q", query, got, want)
		}
	}
	if got := list(t, h, "invoice"); len(got) != 1 || !got[0].Hidden {
		t.Errorf("hidden link not marked hidden: %+v", got)
	}
}

func TestCreateRejectsTakenSlug(t *testing.T) {
	_, h := newTestServer(t)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"trip","url":"old.com","hidden":true}`)
	w := request(h, "POST", "/api/links", `{"shortcode":"trip","url":"new.com"}`)
	if w.Code != http.StatusConflict {
		t.Errorf("got %d, want 409", w.Code)
	}
	if !strings.Contains(w.Body.String(), "https://old.com") {
		t.Errorf("message does not name the existing URL: %s", w.Body)
	}
	expectRedirect(t, h, "trip", "https://old.com")
}

func TestUpdateChangesURLAndVisibility(t *testing.T) {
	_, h := newTestServer(t)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"trip","url":"old.com"}`)
	mustRequest(t, h, "PUT", "/api/links/trip", `{"shortcode":"trip","url":"new.com","hidden":true}`)
	expectRedirect(t, h, "trip", "https://new.com")
	if got := slugs(list(t, h, "")); got != "" {
		t.Errorf("listed %q after hiding", got)
	}
	mustRequest(t, h, "PUT", "/api/links/trip", `{"shortcode":"trip","url":"new.com","hidden":false}`)
	if got := slugs(list(t, h, "")); got != "trip" {
		t.Errorf("listed %q after unhiding, want trip", got)
	}
}

func TestUpdateRenamesSlug(t *testing.T) {
	_, h := newTestServer(t)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"old","url":"a.com"}`)
	mustRequest(t, h, "PUT", "/api/links/old", `{"shortcode":"new","url":"a.com"}`)
	if got := slugs(list(t, h, "")); got != "new" {
		t.Errorf("listed %q, want only new", got)
	}
}

func TestUpdateRejectsRenameOntoTakenSlug(t *testing.T) {
	_, h := newTestServer(t)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"a","url":"a.com"}`)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"b","url":"b.com"}`)
	if w := request(h, "PUT", "/api/links/a", `{"shortcode":"b","url":"a.com"}`); w.Code != http.StatusConflict {
		t.Errorf("got %d, want 409", w.Code)
	}
	expectRedirect(t, h, "a", "https://a.com")
	expectRedirect(t, h, "b", "https://b.com")
}

func TestUpdateMissingLink(t *testing.T) {
	_, h := newTestServer(t)
	w := request(h, "PUT", "/api/links/nope", `{"shortcode":"nope","url":"a.com"}`)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "shortcode not found") {
		t.Errorf("got %d %s, want 404 shortcode not found", w.Code, w.Body)
	}
}

func TestMigratesExistingDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	db, err := sql.Open("sqlite", filepath.Join(dir, "links.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE links (shortcode TEXT PRIMARY KEY, url TEXT NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
		INSERT INTO links (shortcode, url) VALUES ('old', 'https://old.com')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	openTestServer(t)
	_, h := openTestServer(t) // a second start must not migrate again
	if got := slugs(list(t, h, "")); got != "old" {
		t.Errorf("listed %q, want old", got)
	}
	mustRequest(t, h, "PUT", "/api/links/old", `{"shortcode":"old","url":"old.com","hidden":true}`)
	if got := slugs(list(t, h, "")); got != "" {
		t.Errorf("listed %q after hiding", got)
	}
}

func TestSeedDefaultsKeepsCustomizedLinks(t *testing.T) {
	lf, h := newTestServer(t)
	lf.seedDefaults()
	expectRedirect(t, h, "google", "https://www.google.com")
	mustRequest(t, h, "PUT", "/api/links/google", `{"shortcode":"google","url":"mine.com","hidden":true}`)
	lf.seedDefaults()
	expectRedirect(t, h, "google", "https://mine.com")
	if got := slugs(list(t, h, "")); got != "github" {
		t.Errorf("listed %q, want github", got)
	}
}

func TestCreateTurnsSpacesIntoDashes(t *testing.T) {
	_, h := newTestServer(t)
	w := request(h, "POST", "/api/links", `{"shortcode":" Vineland Tyler  Email ","url":"mail.com"}`)
	if !strings.Contains(w.Body.String(), `"shortcode":"Vineland-Tyler-Email"`) {
		t.Errorf("reply does not give the saved slug: %s", w.Body)
	}
	expectRedirect(t, h, "Vineland-Tyler-Email", "https://mail.com")
}

func TestCreateRejectsBlankSlug(t *testing.T) {
	_, h := newTestServer(t)
	if w := request(h, "POST", "/api/links", `{"shortcode":"  ","url":"mail.com"}`); w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400", w.Code)
	}
}

func TestSearchWithSpacesFindsDashedSlug(t *testing.T) {
	_, h := newTestServer(t)
	mustRequest(t, h, "POST", "/api/links", `{"shortcode":"Vineland-Tyler-Email","url":"mail.com","hidden":true}`)
	if got := slugs(list(t, h, "vineland tyler")); got != "Vineland-Tyler-Email" {
		t.Errorf("found %q", got)
	}
}

// Links saved before spaces became dashes keep working until they are edited.
func TestOlderSlugWithSpaces(t *testing.T) {
	lf, h := newTestServer(t)
	if err := lf.createLink(Link{Shortcode: "My Mail", URL: "mail.com"}); err != nil {
		t.Fatal(err)
	}
	expectRedirect(t, h, "My%20Mail", "https://mail.com")
	if got := slugs(list(t, h, "my mail")); got != "My Mail" {
		t.Errorf("found %q", got)
	}
	mustRequest(t, h, "PUT", "/api/links/My%20Mail", `{"shortcode":"My Mail","url":"mail.com"}`)
	if got := slugs(list(t, h, "")); got != "My-Mail" {
		t.Errorf("after editing, listed %q, want My-Mail", got)
	}
}
