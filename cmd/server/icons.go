//go:build server

package main

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/mux"
)

const (
	iconFoundTTL   = 24 * time.Hour
	iconMissingTTL = 10 * time.Minute
	maxIconBytes   = 256 << 10
	maxPageBytes   = 512 << 10
	maxCachedSites = 500
)

type icon struct {
	contentType string
	data        []byte
}

// iconFinder finds and caches websites' icons.
type iconFinder struct {
	client *http.Client
	mu     sync.Mutex
	sites  map[string]*siteIcon
}

type siteIcon struct {
	mu      sync.Mutex // held while looking the icon up
	icon    *icon      // nil if the site has none
	expires time.Time
}

func newIconFinder() *iconFinder {
	return &iconFinder{
		client: &http.Client{Timeout: 4 * time.Second},
		sites:  map[string]*siteIcon{},
	}
}

// find returns the icon of the site linkURL is on, or nil if there is none. It
// requests only the site's root page and icons, never linkURL itself: opening
// a link can have side effects, such as using up a one-time email link.
func (f *iconFinder) find(linkURL string) *icon {
	u, err := url.Parse(linkURL)
	if err != nil || u.Host == "" {
		return nil
	}
	root := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}

	f.mu.Lock()
	site := f.sites[root.String()]
	if site == nil {
		if len(f.sites) >= maxCachedSites {
			f.sites = map[string]*siteIcon{}
		}
		site = &siteIcon{}
		f.sites[root.String()] = site
	}
	f.mu.Unlock()

	site.mu.Lock()
	defer site.mu.Unlock()
	if time.Now().After(site.expires) {
		site.icon = f.lookUp(root)
		ttl := iconFoundTTL
		if site.icon == nil {
			ttl = iconMissingTTL
		}
		site.expires = time.Now().Add(ttl)
	}
	return site.icon
}

func (f *iconFinder) lookUp(root *url.URL) *icon {
	// Error pages count too: they often declare the site's icon.
	page, err := f.get(root, maxPageBytes)
	if err != nil {
		return nil // unreachable, so don't wait for it again
	}
	candidates := append(declaredIcons(page.url, string(page.data)), root.ResolveReference(&url.URL{Path: "/favicon.ico"}))

	for _, candidate := range candidates {
		found, err := f.get(candidate, maxIconBytes+1)
		if err == nil && found.status == http.StatusOK && len(found.data) <= maxIconBytes &&
			strings.HasPrefix(found.contentType, "image/") {
			return &icon{found.contentType, found.data}
		}
	}
	return nil
}

type response struct {
	url         *url.URL // where any redirects led
	status      int
	contentType string
	data        []byte
}

// get fetches up to limit bytes of u.
func (f *iconFinder) get(u *url.URL, limit int64) (*response, error) {
	req, err := http.NewRequest("GET", u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; lnk)")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, err
	}
	contentType := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "image/") {
		contentType = http.DetectContentType(data) // some servers mislabel .ico files
	}
	return &response{resp.Request.URL, resp.StatusCode, contentType, data}, nil
}

var (
	linkTag  = regexp.MustCompile(`(?is)<link\s[^>]*>`)
	linkAttr = regexp.MustCompile(`(?is)\s(rel|href)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

// declaredIcons returns the icons a page declares, with Apple touch icons first
// because they are the largest.
func declaredIcons(base *url.URL, page string) []*url.URL {
	var touch, other []*url.URL
	for _, tag := range linkTag.FindAllString(page, -1) {
		attrs := map[string]string{}
		for _, m := range linkAttr.FindAllStringSubmatch(tag, -1) {
			attrs[strings.ToLower(m[1])] = html.UnescapeString(m[2] + m[3] + m[4])
		}
		href, err := base.Parse(strings.TrimSpace(attrs["href"]))
		if err != nil || attrs["href"] == "" || (href.Scheme != "http" && href.Scheme != "https") {
			continue
		}
		for _, rel := range strings.Fields(strings.ToLower(attrs["rel"])) {
			if rel == "apple-touch-icon" {
				touch = append(touch, href)
			} else if rel == "icon" {
				other = append(other, href)
			}
		}
	}
	icons := append(touch, other...)
	if len(icons) > 4 {
		icons = icons[:4]
	}
	return icons
}

// handleIcon serves the icon of the site a link points to.
func (lf *LinkForwarder) handleIcon(w http.ResponseWriter, r *http.Request) {
	link, err := lf.getLink(mux.Vars(r)["shortcode"])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	found := lf.icons.find(link.URL)
	if found == nil {
		w.Header().Set("Cache-Control", fmt.Sprintf("max-age=%d", int(iconMissingTTL.Seconds())))
		http.Error(w, "no icon", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", fmt.Sprintf("max-age=%d", int(iconFoundTTL.Seconds())))
	w.Header().Set("Content-Type", found.contentType)
	// Icons come from other sites, and SVGs can contain scripts
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(found.data)
}
