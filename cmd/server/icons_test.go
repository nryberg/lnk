//go:build server

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const pngBytes = "\x89PNG\r\n\x1a\nfake"

// fakeSite serves pages by path (404 for others) and records what was asked for.
type fakeSite struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
}

func newFakeSite(t *testing.T, pages map[string]string) *fakeSite {
	t.Helper()
	s := &fakeSite{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.URL.RequestURI())
		s.mu.Unlock()
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(s.Close)
	return s
}

func addLink(t *testing.T, h http.Handler, slug, url string) {
	t.Helper()
	mustRequest(t, h, "POST", "/api/links", fmt.Sprintf(`{"shortcode":%q,"url":%q}`, slug, url))
}

func TestIconDeclaredInPage(t *testing.T) {
	site := newFakeSite(t, map[string]string{
		"/":            `<html><head><link rel="mask-icon" href="/mask.svg"><LINK href='img/i.png?a=1&amp;b=2' rel='shortcut icon'></head>`,
		"/img/i.png":   pngBytes + "declared",
		"/favicon.ico": pngBytes + "default",
	})
	_, h := newTestServer(t)
	addLink(t, h, "site", site.URL)
	w := request(h, "GET", "/api/icons/site", "")
	if w.Code != 200 || w.Body.String() != pngBytes+"declared" {
		t.Errorf("got %d %q", w.Code, w.Body)
	}
	if got := w.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("content type %q", got)
	}
	if !strings.Contains(strings.Join(site.requests, " "), "/img/i.png?a=1&b=2") {
		t.Errorf("requested %q", site.requests)
	}
}

func TestIconPrefersLargerTouchIcon(t *testing.T) {
	site := newFakeSite(t, map[string]string{
		"/":          `<link rel=icon href=/small.png><link rel=apple-touch-icon href=/large.png>`,
		"/small.png": pngBytes + "small",
		"/large.png": pngBytes + "large",
	})
	_, h := newTestServer(t)
	addLink(t, h, "site", site.URL)
	if got := request(h, "GET", "/api/icons/site", "").Body.String(); got != pngBytes+"large" {
		t.Errorf("got %q", got)
	}
}

func TestIconFallsBackToFaviconICO(t *testing.T) {
	site := newFakeSite(t, map[string]string{
		"/":            `<link rel="icon" href="/missing.png">`,
		"/favicon.ico": pngBytes,
	})
	_, h := newTestServer(t)
	addLink(t, h, "site", site.URL)
	if w := request(h, "GET", "/api/icons/site", ""); w.Code != 200 || w.Body.String() != pngBytes {
		t.Errorf("got %d %q", w.Code, w.Body)
	}
}

func TestIconRejectsNonImages(t *testing.T) {
	site := newFakeSite(t, map[string]string{
		"/":            "<html>hello",
		"/favicon.ico": "<html>not an icon",
	})
	_, h := newTestServer(t)
	addLink(t, h, "site", site.URL)
	if w := request(h, "GET", "/api/icons/site", ""); w.Code != 404 {
		t.Errorf("got %d %q, want 404", w.Code, w.Body)
	}
}

func TestIconUnknownSlug(t *testing.T) {
	_, h := newTestServer(t)
	if w := request(h, "GET", "/api/icons/nope", ""); w.Code != 404 {
		t.Errorf("got %d, want 404", w.Code)
	}
}

// Opening a saved link can have side effects, such as using up a one-time
// email link, so finding its icon must not.
func TestIconNeverRequestsTheLinkItself(t *testing.T) {
	site := newFakeSite(t, map[string]string{"/favicon.ico": pngBytes})
	_, h := newTestServer(t)
	addLink(t, h, "site", site.URL+"/unsubscribe?token=secret")
	mustRequest(t, h, "GET", "/api/icons/site", "")
	if got := strings.Join(site.requests, " "); got != "/ /favicon.ico" {
		t.Errorf("requested %q", got)
	}
}

func TestIconCachedPerSite(t *testing.T) {
	site := newFakeSite(t, map[string]string{"/favicon.ico": pngBytes})
	_, h := newTestServer(t)
	addLink(t, h, "a", site.URL+"/a")
	addLink(t, h, "b", site.URL+"/b")
	for _, slug := range []string{"a", "b", "a"} {
		mustRequest(t, h, "GET", "/api/icons/"+slug, "")
	}
	if len(site.requests) != 2 {
		t.Errorf("made %d requests: %q, want 2", len(site.requests), site.requests)
	}
}

// Pi-hole, for one, declares its icons on the error page at its root.
func TestIconDeclaredInErrorPage(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/icon.png" {
			fmt.Fprint(w, pngBytes)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `<link rel="icon" href="/admin/icon.png">`)
	}))
	defer site.Close()
	_, h := newTestServer(t)
	addLink(t, h, "site", site.URL)
	if w := request(h, "GET", "/api/icons/site", ""); w.Code != 200 {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}
