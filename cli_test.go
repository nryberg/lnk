package main

import (
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// runCLI runs main against a fake server, returning stdout, the request's
// query string and its body.
func runCLI(t *testing.T, reply string, args ...string) (stdout, query, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		query, body = r.URL.RawQuery, string(b)
		io.WriteString(w, reply)
	}))
	defer srv.Close()

	oldArgs, oldFlags, oldStdout := os.Args, flag.CommandLine, os.Stdout
	defer func() { os.Args, flag.CommandLine, os.Stdout = oldArgs, oldFlags, oldStdout }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Args = append([]string{"lnk", "-server", srv.URL}, args...)
	flag.CommandLine = flag.NewFlagSet("lnk", flag.ContinueOnError)
	flag.CommandLine.SetOutput(io.Discard)
	os.Stdout = w
	main()
	w.Close()
	out, _ := io.ReadAll(r)
	return string(out), query, body
}

func TestAddAcceptsCommasInURL(t *testing.T) {
	_, _, body := runCLI(t, `{"success":true}`, "-add", "mail,mail.com/a,b,c")
	if !strings.Contains(body, `"url":"mail.com/a,b,c"`) {
		t.Errorf("sent %q", body)
	}
}

func TestAddHidden(t *testing.T) {
	_, _, body := runCLI(t, `{"success":true}`, "-hidden", "-add", "mail,mail.com")
	if !strings.Contains(body, `"hidden":true`) {
		t.Errorf("sent %q", body)
	}
}

func TestSearchSendsQueryAndMarksHidden(t *testing.T) {
	out, query, _ := runCLI(t,
		`{"success":true,"data":[{"shortcode":"mail","url":"https://m.com","hidden":true},{"shortcode":"news","url":"https://n.com","hidden":false}]}`,
		"-search", "a&b")
	if query != "q=a%26b" {
		t.Errorf("query %q", query)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "mail") && !strings.Contains(line, "(hidden)") {
			t.Errorf("hidden link not marked: %q", line)
		}
		if strings.HasPrefix(line, "news") && strings.Contains(line, "(hidden)") {
			t.Errorf("visible link marked hidden: %q", line)
		}
	}
	if !strings.Contains(out, "mail") {
		t.Errorf("no results printed: %q", out)
	}
}

func TestAddPrintsSavedSlug(t *testing.T) {
	out, _, _ := runCLI(t, `{"success":true,"data":{"shortcode":"my-mail"}}`, "-add", "my mail,mail.com")
	if !strings.Contains(out, "my-mail ->") {
		t.Errorf("printed %q", out)
	}
}
