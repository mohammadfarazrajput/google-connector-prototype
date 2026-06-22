package main

import (
	"bufio"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
)

// config holds everything read from .env. Loaded once at startup.
type config struct {
	ClientID       string
	ClientSecret   string
	RedirectURI    string
	DeveloperToken string
	TestCustomerID string
}

var cfg config

// session is a deliberately tiny in-memory store. The task says "print,
// don't persist" — no database needed. This just lets /refresh reuse the
// refresh token saved during /callback, within a single run of the server.
type session struct {
	mu           sync.Mutex
	state        string
	accessToken  string
	refreshToken string
}

var sess = &session{}

func main() {
	if err := loadEnv(".env"); err != nil {
		log.Fatalf("failed to load .env: %v\nDid you copy .env.example to .env and fill it in?", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIndex)
	mux.HandleFunc("/login", handleLogin)
	mux.HandleFunc("/callback", handleCallback)
	mux.HandleFunc("/refresh", handleRefresh)

	fmt.Println("Google Ads connector prototype running at http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}

// loadEnv is a minimal .env file reader so we don't need an external
// dependency just for this. Lines are KEY=VALUE, blank lines and lines
// starting with # are ignored.
func loadEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	values := map[string]string{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		values[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}

	cfg = config{
		ClientID:       values["GOOGLE_CLIENT_ID"],
		ClientSecret:   values["GOOGLE_CLIENT_SECRET"],
		RedirectURI:    values["GOOGLE_REDIRECT_URI"],
		DeveloperToken: values["GOOGLE_DEVELOPER_TOKEN"],
		TestCustomerID: values["GOOGLE_TEST_CUSTOMER_ID"],
	}

	missing := []string{}
	if cfg.ClientID == "" {
		missing = append(missing, "GOOGLE_CLIENT_ID")
	}
	if cfg.ClientSecret == "" {
		missing = append(missing, "GOOGLE_CLIENT_SECRET")
	}
	if cfg.RedirectURI == "" {
		missing = append(missing, "GOOGLE_REDIRECT_URI")
	}
	if cfg.DeveloperToken == "" {
		missing = append(missing, "GOOGLE_DEVELOPER_TOKEN")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required values in .env: %s", strings.Join(missing, ", "))
	}

	return scanner.Err()
}

// handleIndex serves the dummy "Connect Google Ads" button page.
func handleIndex(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "index.html")
}

// handleLogin generates CSRF state, stores it, and redirects to Google's
// consent screen.
func handleLogin(w http.ResponseWriter, r *http.Request) {
	state, err := generateState()
	if err != nil {
		http.Error(w, "failed to generate state: "+err.Error(), http.StatusInternalServerError)
		return
	}

	sess.mu.Lock()
	sess.state = state
	sess.mu.Unlock()

	http.Redirect(w, r, buildAuthURL(state), http.StatusFound)
}

// resultPageTmpl renders tokens + API response on a simple result page,
// per the "print, don't persist" requirement (terminal + simple HTML page).
var resultPageTmpl = template.Must(template.New("result").Parse(`
<!DOCTYPE html>
<html>
<head><title>Google Ads Connector — Result</title></head>
<body style="font-family: monospace; max-width: 800px; margin: 40px auto;">
  <h2>{{.Title}}</h2>
  <pre style="background: #f4f4f4; padding: 16px; white-space: pre-wrap;">{{.Body}}</pre>
  <p><a href="/refresh">Try /refresh</a> | <a href="/">Back to start</a></p>
</body>
</html>
`))

func renderResult(w http.ResponseWriter, title, body string) {
	w.Header().Set("Content-Type", "text/html")
	resultPageTmpl.Execute(w, struct{ Title, Body string }{title, body})
}

// handleCallback verifies state, exchanges the code for tokens, then makes
// the one required test API call (listAccessibleCustomers).
func handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	if errMsg := q.Get("error"); errMsg != "" {
		http.Error(w, "Google returned an OAuth error: "+errMsg, http.StatusBadRequest)
		return
	}

	state := q.Get("state")
	sess.mu.Lock()
	expectedState := sess.state
	sess.mu.Unlock()

	if state == "" || state != expectedState {
		http.Error(w, "state mismatch — possible CSRF, or you started a fresh /login in another tab", http.StatusBadRequest)
		return
	}

	code := q.Get("code")
	if code == "" {
		http.Error(w, "missing code param on callback", http.StatusBadRequest)
		return
	}

	tok, err := exchangeCode(code)
	if err != nil {
		http.Error(w, "token exchange failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	sess.mu.Lock()
	sess.accessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		sess.refreshToken = tok.RefreshToken
	}
	sess.mu.Unlock()

	fmt.Println("=== Token exchange successful ===")
	fmt.Println("Access Token:", tok.AccessToken)
	fmt.Println("Refresh Token:", tok.RefreshToken)
	fmt.Println("Expires In:", tok.ExpiresIn, "seconds")

	if tok.RefreshToken == "" {
		fmt.Println("WARNING: no refresh token returned. Did you already grant consent once before? " +
			"Revoke access at https://myaccount.google.com/permissions and try again, " +
			"or make sure /login sends access_type=offline and prompt=consent.")
	}

	customers, err := listAccessibleCustomers(tok.AccessToken)
	if err != nil {
		renderResult(w, "Token exchange OK, but API call failed",
			fmt.Sprintf("Access Token: %s\nRefresh Token: %s\n\nAPI call error:\n%s",
				tok.AccessToken, tok.RefreshToken, err.Error()))
		return
	}

	fmt.Println("Accessible customers:", customers.ResourceNames)

	body := fmt.Sprintf(
		"Access Token: %s\n\nRefresh Token: %s\n\nExpires In: %d seconds\n\nAccessible Customer Resource Names:\n%s",
		tok.AccessToken, tok.RefreshToken, tok.ExpiresIn, strings.Join(customers.ResourceNames, "\n"))

	renderResult(w, "Connected to Google Ads", body)
}

// handleRefresh uses the stored refresh token to mint a new access token.
func handleRefresh(w http.ResponseWriter, r *http.Request) {
	sess.mu.Lock()
	rt := sess.refreshToken
	sess.mu.Unlock()

	if rt == "" {
		http.Error(w, "no refresh token in memory yet — go through /login -> /callback first", http.StatusBadRequest)
		return
	}

	tok, err := refreshAccessToken(rt)
	if err != nil {
		http.Error(w, "refresh failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	sess.mu.Lock()
	sess.accessToken = tok.AccessToken
	sess.mu.Unlock()

	fmt.Println("=== Refresh successful ===")
	fmt.Println("New Access Token:", tok.AccessToken)
	fmt.Println("Expires In:", tok.ExpiresIn, "seconds")

	renderResult(w, "Refreshed access token",
		fmt.Sprintf("New Access Token: %s\n\nExpires In: %d seconds\n\n(Note: Google does not return a new refresh token here — the original one is reused.)",
			tok.AccessToken, tok.ExpiresIn))
}
