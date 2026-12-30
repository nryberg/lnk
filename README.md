# 🔗 Link Forwarder (lnk)

A lightweight Go web server that forwards short URLs to their full destinations. Perfect for creating your own URL shortener service.

## Features

- 🚀 Fast HTTP redirects with 302 status codes
- 🎯 Simple shortcode-to-URL mapping
- 💾 SQLite database storage
- 🌐 Web-based management interface
- 🖥️ Command-line interface for automation
- 📊 List and manage all your links
- 🙈 Hide one-off shortlinks from the homepage, and find them again with search
- 🗑️ Delete links you no longer need

## Quick Start

### 1. Start the Server

```bash
./run.sh
```

Or manually:

```bash
go mod tidy
go run -tags server ./cmd/server
```

The server will start on port 8080 by default. You can change this with the `PORT` environment variable.

Note the `server` build tag is required — the server won't compile without it.

### 2. Access the Service

- **Management Interface**: http://localhost:8080
- **Example Redirect**: http://localhost:8080/google → https://www.google.com

## Usage Examples

### Web Interface

Navigate to http://localhost:8080 in your browser to:
- Add new shortcode → URL mappings
- Untick "Hide from homepage" for links you want listed there (new links are hidden by default)
- View your links, or search all of them, including hidden ones
- Edit links, including renaming, hiding or unhiding them
- Delete unwanted links

### Command Line Interface

Add a new link:
```bash
go run cli.go -add github,github.com
```

Add a link that stays off the homepage:
```bash
go run cli.go -hidden -add 'invoice,mail.example.com/very/long/url'
```

List homepage links:
```bash
go run cli.go -list
```

Search all links, including hidden ones, by shortcode or URL:
```bash
go run cli.go -search invoice
```

Delete a link:
```bash
go run cli.go -delete github
```

### API Endpoints

The service provides a RESTful API:

- `GET /api/links` - List homepage links
- `GET /api/links?q=text` - Search all links, including hidden ones
- `POST /api/links` - Create a new link (409 if the shortcode is taken)
- `PUT /api/links/{shortcode}` - Replace a link's shortcode, URL and `hidden` setting
- `DELETE /api/links/{shortcode}` - Delete a link
- `GET /api/icons/{shortcode}` - The icon of the site a link points to, if it has one

Example API usage:
```bash
# Add a new link
curl -X POST http://localhost:8080/api/links \
  -H "Content-Type: application/json" \
  -d '{"shortcode":"example","url":"example.com"}'

# Add a link that stays off the homepage
curl -X POST http://localhost:8080/api/links \
  -H "Content-Type: application/json" \
  -d '{"shortcode":"invoice","url":"mail.example.com/very/long/url","hidden":true}'

# Get homepage links
curl http://localhost:8080/api/links

# Delete a link
curl -X DELETE http://localhost:8080/api/links/example
```

## Configuration

### Environment Variables

- `PORT`: Server port (default: `8080` locally via `run.sh`, `80` in production)
- `DATA_DIR`: Directory for the SQLite database (default: `.crush` locally, `/root/lnk-data` in production)

### Database

The service uses SQLite (via the pure-Go `modernc.org/sqlite` driver — no CGO required) and stores data in `$DATA_DIR/links.db`. The database is created automatically on first run.

### Tests

```bash
go test -tags server ./...
```

## Default Links

The server comes with two pre-configured links for demonstration:
- `/google` → https://www.google.com
- `/github` → https://github.com

They are re-added at startup if missing, but your changes to them are kept.

Hidden links are only uncluttered, not private: anyone who can reach the server
can search for and open them.

## Shortcode Format

Spaces in shortcodes become dashes: `My Long Email` is saved as `/My-Long-Email`.

## URL Format

When adding URLs, the service automatically adds `https://` if no protocol is specified:
- Input: `google.com` → Stored as: `https://google.com`
- Input: `http://example.com` → Stored as: `http://example.com`

## Deployment

`lnk` runs in production as a systemd service inside a `small_machines` LXC
container, reachable over Tailscale. See [DEPLOYMENT.md](DEPLOYMENT.md) for
the full guide — the short version is `./deploy.sh deploy`.

## Development

### Project Structure

```
lnk/
├── cmd/server/
│   ├── main.go          # Server application (build tag: server)
│   ├── icons.go         # Finds and caches site icons for the tiles
│   └── templates/       # HTML templates + static assets
│       ├── home.html
│       └── static/favicon.ico
├── cli.go                # Command-line client
├── go.mod                # Go module definition
├── go.sum                # Go module dependencies
├── run.sh                # Local dev startup script
├── deploy.sh              # Deploy to the production container
├── DEPLOYMENT.md          # Deployment guide
├── README.md              # This file
└── .crush/                # Local dev data directory
    └── links.db           # SQLite database
```

### Dependencies

- [gorilla/mux](https://github.com/gorilla/mux) - HTTP router
- [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) - Pure-Go SQLite driver (no CGO)

### Building

To build a standalone binary:

```bash
go build -tags server -o lnk ./cmd/server
./lnk
```

## Use Cases

- **Development**: Quick access to frequently used URLs
- **Team Sharing**: Share common links with consistent shortcodes
- **Local Development**: Replace external URL shorteners for local testing
- **Documentation**: Create memorable links for internal resources

## Contributing

Feel free to submit issues and pull requests to improve the service.

## License

This project is open source and available under the MIT License.