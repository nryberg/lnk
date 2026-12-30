//go:build server

package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gorilla/mux"
	_ "modernc.org/sqlite"
)

type LinkForwarder struct {
	db    *sql.DB
	icons *iconFinder
}

type Link struct {
	Shortcode string `json:"shortcode"`
	URL       string `json:"url"`
	Hidden    bool   `json:"hidden"` // left off the homepage; still searchable
}

var errNotFound = errors.New("shortcode not found")

// slugTakenError reports that a shortcode is already in use.
type slugTakenError struct{ existing Link }

func (e slugTakenError) Error() string {
	kind := ""
	if e.existing.Hidden {
		kind = " (hidden)"
	}
	return fmt.Sprintf("/%s is already taken%s: it points to %s", e.existing.Shortcode, kind, e.existing.URL)
}

type Response struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func NewLinkForwarder() (*LinkForwarder, error) {
	// Get data directory from environment variable, default to .crush
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = ".crush"
	}

	// Ensure data directory exists
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create data directory %s: %v", dataDir, err)
	}

	dbPath := filepath.Join(dataDir, "links.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %v", err)
	}

	lf := &LinkForwarder{db: db, icons: newIconFinder()}
	if err := lf.initDB(); err != nil {
		return nil, fmt.Errorf("failed to initialize database: %v", err)
	}

	return lf, nil
}

func (lf *LinkForwarder) initDB() error {
	query := `
	CREATE TABLE IF NOT EXISTS links (
		shortcode TEXT PRIMARY KEY,
		url TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		hidden INTEGER NOT NULL DEFAULT 0
	);`

	if _, err := lf.db.Exec(query); err != nil {
		return err
	}

	// Databases created before links could be hidden lack the column.
	var hasHidden bool
	err := lf.db.QueryRow(`SELECT COUNT(*) > 0 FROM pragma_table_info('links') WHERE name = 'hidden'`).Scan(&hasHidden)
	if err != nil || hasHidden {
		return err
	}
	_, err = lf.db.Exec(`ALTER TABLE links ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0`)
	return err
}

func (lf *LinkForwarder) Close() error {
	return lf.db.Close()
}

// ensureProtocol defaults URLs without a protocol to https.
func ensureProtocol(url string) string {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return "https://" + url
	}
	return url
}

// cleanShortcode turns spaces into dashes, so short URLs don't need %20.
func cleanShortcode(shortcode string) string {
	return strings.Join(strings.Fields(shortcode), "-")
}

// createLink adds a new link, returning a slugTakenError if the shortcode is
// already in use.
func (lf *LinkForwarder) createLink(link Link) error {
	query := `INSERT INTO links (shortcode, url, hidden) VALUES (?, ?, ?) ON CONFLICT (shortcode) DO NOTHING`
	result, err := lf.db.Exec(query, link.Shortcode, ensureProtocol(link.URL), link.Hidden)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		existing, err := lf.getLink(link.Shortcode)
		if err != nil {
			return err
		}
		return slugTakenError{existing}
	}
	return nil
}

// updateLink replaces the link at shortcode, renaming it if link.Shortcode
// differs.
func (lf *LinkForwarder) updateLink(shortcode string, link Link) error {
	if link.Shortcode != shortcode {
		existing, err := lf.getLink(link.Shortcode)
		if err == nil {
			return slugTakenError{existing}
		}
		if !errors.Is(err, errNotFound) {
			return err
		}
	}

	query := `UPDATE links SET shortcode = ?, url = ?, hidden = ? WHERE shortcode = ?`
	result, err := lf.db.Exec(query, link.Shortcode, ensureProtocol(link.URL), link.Hidden, shortcode)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return errNotFound
	}
	return nil
}

func (lf *LinkForwarder) getLink(shortcode string) (Link, error) {
	link := Link{Shortcode: shortcode}
	query := `SELECT url, hidden FROM links WHERE shortcode = ?`
	err := lf.db.QueryRow(query, shortcode).Scan(&link.URL, &link.Hidden)
	if err == sql.ErrNoRows {
		return Link{}, errNotFound
	}
	return link, err
}

// getVisibleLinks returns the links shown on the homepage.
func (lf *LinkForwarder) getVisibleLinks() ([]Link, error) {
	return lf.queryLinks(`SELECT shortcode, url, hidden FROM links WHERE NOT hidden ORDER BY created_at DESC`)
}

// searchLinks returns all links, hidden ones included, whose shortcode or URL
// contains text. Spaces in text also match dashes in shortcodes. It uses instr rather than LIKE because URLs are full of
// LIKE's wildcards, % and _.
func (lf *LinkForwarder) searchLinks(text string) ([]Link, error) {
	return lf.queryLinks(`SELECT shortcode, url, hidden FROM links
		WHERE instr(lower(shortcode), lower(?1)) OR instr(lower(shortcode), lower(?2)) OR instr(lower(url), lower(?1))
		ORDER BY created_at DESC`, text, cleanShortcode(text))
}

func (lf *LinkForwarder) queryLinks(query string, args ...any) ([]Link, error) {
	rows, err := lf.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []Link
	for rows.Next() {
		var link Link
		if err := rows.Scan(&link.Shortcode, &link.URL, &link.Hidden); err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

func (lf *LinkForwarder) deleteLink(shortcode string) error {
	query := `DELETE FROM links WHERE shortcode = ?`
	result, err := lf.db.Exec(query, shortcode)
	if err != nil {
		return err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if affected == 0 {
		return errNotFound
	}

	return nil
}

func (lf *LinkForwarder) handleForward(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	shortcode := vars["shortcode"]

	log.Printf("handleForward called for path: %s, shortcode: '%s'", r.URL.Path, shortcode)

	if shortcode == "" {
		log.Printf("Empty shortcode received, sending error")
		http.Error(w, "Shortcode is required", http.StatusBadRequest)
		return
	}

	link, err := lf.getLink(shortcode)
	if err != nil {
		// Redirect to home page with shortcode and error message
		redirectURL := fmt.Sprintf("/?shortcode=%s&error=not_found", shortcode)
		log.Printf("Link not found for shortcode: %s, redirecting to home", shortcode)
		http.Redirect(w, r, redirectURL, http.StatusFound)
		return
	}

	log.Printf("Forwarding %s to %s", shortcode, link.URL)
	http.Redirect(w, r, link.URL, http.StatusFound)
}

func (lf *LinkForwarder) handleAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case "GET":
		var links []Link
		var err error
		if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
			links, err = lf.searchLinks(q)
		} else {
			links, err = lf.getVisibleLinks()
		}
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(Response{
				Success: false,
				Message: "Failed to retrieve links",
			})
			return
		}

		json.NewEncoder(w).Encode(Response{
			Success: true,
			Message: "Links retrieved successfully",
			Data:    links,
		})

	case "POST", "PUT":
		var link Link
		if err := json.NewDecoder(r.Body).Decode(&link); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(Response{
				Success: false,
				Message: "Invalid JSON",
			})
			return
		}

		link.Shortcode = cleanShortcode(link.Shortcode)
		if link.Shortcode == "" || link.URL == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(Response{
				Success: false,
				Message: "Shortcode and URL are required",
			})
			return
		}

		var err error
		if r.Method == "POST" {
			err = lf.createLink(link)
		} else {
			err = lf.updateLink(mux.Vars(r)["shortcode"], link)
		}
		if err != nil {
			status, message := http.StatusInternalServerError, "Failed to save link"
			var taken slugTakenError
			if errors.As(err, &taken) {
				status, message = http.StatusConflict, err.Error()
			} else if errors.Is(err, errNotFound) {
				status, message = http.StatusNotFound, err.Error()
			} else {
				log.Printf("Failed to save link %s: %v", link.Shortcode, err)
			}
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(Response{
				Success: false,
				Message: message,
			})
			return
		}

		json.NewEncoder(w).Encode(Response{
			Success: true,
			Message: "Link saved successfully",
			Data:    link,
		})

	case "DELETE":
		vars := mux.Vars(r)
		shortcode := vars["shortcode"]

		if shortcode == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(Response{
				Success: false,
				Message: "Shortcode is required",
			})
			return
		}

		if err := lf.deleteLink(shortcode); err != nil {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(Response{
				Success: false,
				Message: err.Error(),
			})
			return
		}

		json.NewEncoder(w).Encode(Response{
			Success: true,
			Message: "Link deleted successfully",
		})

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(Response{
			Success: false,
			Message: "Method not allowed",
		})
	}
}

type TemplateData struct {
	Shortcode    string
	ErrorMessage string
}

func (lf *LinkForwarder) handleHome(w http.ResponseWriter, r *http.Request) {
	log.Printf("handleHome called for path: %s", r.URL.Path)

	// Try multiple possible template paths - using home template
	templatePaths := []string{
		"templates/home.html",            // Docker/production path
		"cmd/server/templates/home.html", // Development path
	}

	var tmpl *template.Template
	var err error

	for _, path := range templatePaths {
		tmpl, err = template.ParseFiles(path)
		if err == nil {
			break
		}
	}

	if err != nil {
		http.Error(w, "Failed to load template", http.StatusInternalServerError)
		log.Printf("Template error: tried paths %v, last error: %v", templatePaths, err)
		return
	}

	log.Printf("Template loaded successfully")

	// Get query parameters
	shortcode := r.URL.Query().Get("shortcode")
	errorType := r.URL.Query().Get("error")

	var errorMessage string
	if errorType == "not_found" {
		errorMessage = fmt.Sprintf("Link '/%s' doesn't exist yet. You can create it below!", shortcode)
	}

	data := TemplateData{
		Shortcode:    shortcode,
		ErrorMessage: errorMessage,
	}

	w.Header().Set("Content-Type", "text/html")
	log.Printf("Executing template with data: %+v", data)
	if err := tmpl.Execute(w, data); err != nil {
		log.Printf("Template execution error: %v", err)
		return
	}
	log.Printf("Template executed successfully")
}

var devMode bool

func init() {
	flag.BoolVar(&devMode, "dev", false, "Enable development mode")
}

func isDevelopment() bool {
	// Check if explicitly set via flag
	return devMode
}

// seedDefaults adds some default links for testing, leaving any that already
// exist as they are.
func (lf *LinkForwarder) seedDefaults() {
	lf.createLink(Link{Shortcode: "google", URL: "https://www.google.com"})
	lf.createLink(Link{Shortcode: "github", URL: "https://github.com"})
}

func (lf *LinkForwarder) newRouter() *mux.Router {
	r := mux.NewRouter()

	// Static files (favicon, etc.)
	r.PathPrefix("/static/").Handler(http.StripPrefix("/static/", http.FileServer(http.Dir("templates/static/"))))
	r.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "templates/static/favicon.ico")
	})

	// Home page with management interface
	r.HandleFunc("/", lf.handleHome).Methods("GET")

	// API endpoints
	r.HandleFunc("/api/links", lf.handleAPI).Methods("GET", "POST")
	r.HandleFunc("/api/links/{shortcode}", lf.handleAPI).Methods("PUT", "DELETE")
	r.HandleFunc("/api/icons/{shortcode}", lf.handleIcon).Methods("GET")

	// Forward shortcodes (this should be last to catch all other routes)
	r.HandleFunc("/{shortcode}", lf.handleForward).Methods("GET")

	return r
}

func main() {
	flag.Parse()
	lf, err := NewLinkForwarder()
	if err != nil {
		log.Fatal("Failed to initialize LinkForwarder:", err)
	}
	defer lf.Close()

	lf.seedDefaults()
	r := lf.newRouter()

	port := os.Getenv("PORT")
	if port == "" {
		port = "80"
	}

	log.Printf("Server starting on port %s", port)
	log.Printf("Visit http://localhost:%s to manage links", port)
	log.Printf("Example: http://localhost:%s/google will redirect to https://www.google.com", port)

	log.Fatal(http.ListenAndServe(":"+port, r))
}
