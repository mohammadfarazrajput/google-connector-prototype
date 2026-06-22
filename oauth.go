package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	googleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL = "https://oauth2.googleapis.com/token"
	adsScope       = "https://www.googleapis.com/auth/adwords"
)

// tokenResponse mirrors the JSON body Google returns from the token endpoint.
// Note: refresh_token is only present on the FIRST consent (with prompt=consent
// and access_type=offline). Subsequent exchanges may omit it.
type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token,omitempty"`
	ExpiresIn        int    `json:"expires_in"`
	TokenType        string `json:"token_type"`
	Scope            string `json:"scope"`
	Error            string `json:"error,omitempty"`
	ErrorDescription string `json:"error_description,omitempty"`
}

// generateState creates a random, URL-safe string used to protect against
// CSRF on the OAuth callback. Store it (e.g. in a cookie) and compare it
// when /callback is hit.
func generateState() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

// buildAuthURL constructs the Google OAuth consent screen URL.
// access_type=offline + prompt=consent are REQUIRED to get a refresh token back.
func buildAuthURL(state string) string {
	v := url.Values{}
	v.Set("client_id", cfg.ClientID)
	v.Set("redirect_uri", cfg.RedirectURI)
	v.Set("response_type", "code")
	v.Set("scope", adsScope)
	v.Set("access_type", "offline")
	v.Set("prompt", "consent")
	v.Set("state", state)

	return googleAuthURL + "?" + v.Encode()
}

// exchangeCode swaps an authorization code for an access token + refresh token.
func exchangeCode(code string) (*tokenResponse, error) {
	v := url.Values{}
	v.Set("code", code)
	v.Set("client_id", cfg.ClientID)
	v.Set("client_secret", cfg.ClientSecret)
	v.Set("redirect_uri", cfg.RedirectURI)
	v.Set("grant_type", "authorization_code")

	return postToken(v)
}

// refreshAccessToken exchanges a refresh token for a brand new access token.
// Google does NOT return a new refresh token here — keep reusing the original one.
func refreshAccessToken(refreshToken string) (*tokenResponse, error) {
	v := url.Values{}
	v.Set("refresh_token", refreshToken)
	v.Set("client_id", cfg.ClientID)
	v.Set("client_secret", cfg.ClientSecret)
	v.Set("grant_type", "refresh_token")

	return postToken(v)
}

// postToken is the shared HTTP POST to Google's token endpoint used by both
// the code exchange and the refresh flow.
func postToken(body url.Values) (*tokenResponse, error) {
	resp, err := http.Post(googleTokenURL, "application/x-www-form-urlencoded", strings.NewReader(body.Encode()))
	if err != nil {
		return nil, fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading token response: %w", err)
	}

	var tok tokenResponse
	if err := json.Unmarshal(raw, &tok); err != nil {
		return nil, fmt.Errorf("parsing token response (status %d): %s", resp.StatusCode, string(raw))
	}

	if tok.Error != "" {
		return nil, fmt.Errorf("google returned error: %s - %s", tok.Error, tok.ErrorDescription)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token endpoint returned status %d: %s", resp.StatusCode, string(raw))
	}

	return &tok, nil
}
