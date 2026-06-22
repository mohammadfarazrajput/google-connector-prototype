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
	ClientID        string
	ClientSecret    string
	RedirectURI     string
	DeveloperToken  string
	TestCustomerID  string
	LoginCustomerID string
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
		ClientID:        values["GOOGLE_CLIENT_ID"],
		ClientSecret:    values["GOOGLE_CLIENT_SECRET"],
		RedirectURI:     values["GOOGLE_REDIRECT_URI"],
		DeveloperToken:  values["GOOGLE_DEVELOPER_TOKEN"],
		TestCustomerID:  strings.ReplaceAll(values["GOOGLE_TEST_CUSTOMER_ID"], "-", ""),
		LoginCustomerID: strings.ReplaceAll(values["GOOGLE_LOGIN_CUSTOMER_ID"], "-", ""),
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
	if cfg.LoginCustomerID == "" {
		missing = append(missing, "GOOGLE_LOGIN_CUSTOMER_ID")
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
// two API calls: listAccessibleCustomers (proves the manager-level access
// works) and a customer-scoped search against the test client (proves
// read access to the actual test account via login-customer-id).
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

	// Step 1: listAccessibleCustomers. This only ever returns accounts you
	// have DIRECT access to (your manager account) — it will NOT include a
	// test client reached only through that manager. That's expected, not
	// an error. See the README for why.
	customers, err := listAccessibleCustomers(tok.AccessToken)
	if err != nil {
		renderResult(w, "Token exchange OK, but listAccessibleCustomers failed",
			fmt.Sprintf("Access Token: %s\nRefresh Token: %s\n\nAPI call error:\n%s",
				tok.AccessToken, tok.RefreshToken, err.Error()))
		return
	}

	fmt.Println("Directly accessible customers:", customers.ResourceNames)

	// Step 2: the call that actually proves we can read data from the test
	// client account itself, using login-customer-id to authorize through
	// the manager that owns it.
	testCustomerLine := ""
	searchResult, err := searchTestCustomer(tok.AccessToken)
	if err != nil {
		fmt.Println("Test client search failed:", err)
		testCustomerLine = fmt.Sprintf("Test client lookup (customer %s via login-customer-id %s) FAILED:\n%s",
			cfg.TestCustomerID, cfg.LoginCustomerID, err.Error())
	} else if len(searchResult.Results) > 0 {
		c := searchResult.Results[0].Customer
		fmt.Println("Test client found:", c.ID, c.DescriptiveName)
		testCustomerLine = fmt.Sprintf("Test client found: id=%s, name=%q", c.ID, c.DescriptiveName)
	} else {
		testCustomerLine = "Test client search returned no rows."
	}

	body := fmt.Sprintf(
		"Access Token: %s\n\nRefresh Token: %s\n\nExpires In: %d seconds\n\n"+
			"Directly Accessible Customer Resource Names (your manager account, not the test client):\n%s\n\n"+
			"Test Client Lookup (via login-customer-id, proves test-account read access):\n%s",
		tok.AccessToken, tok.RefreshToken, tok.ExpiresIn,
		strings.Join(customers.ResourceNames, "\n"), testCustomerLine)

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
