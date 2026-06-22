package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const googleAdsAPIBase = "https://googleads.googleapis.com/v23"

// listAccessibleCustomersResponse mirrors the JSON shape returned by
// GET /v23/customers:listAccessibleCustomers
type listAccessibleCustomersResponse struct {
	ResourceNames []string `json:"resourceNames"`
}

// listAccessibleCustomers makes the one authenticated test API call required
// by the task: it proves both the OAuth access token AND the developer-token
// header are working together. Missing either one fails this call.
func listAccessibleCustomers(accessToken string) (*listAccessibleCustomersResponse, error) {
	req, err := http.NewRequest("GET", googleAdsAPIBase+"/customers:listAccessibleCustomers", nil)
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}

	// Both headers are required. The developer-token header is easy to forget
	// since golang.org/x/oauth2 (if you use it) only handles the Authorization
	// header automatically — developer-token must be added manually.
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("developer-token", cfg.DeveloperToken)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("calling Google Ads API: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading API response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		// Common failure here is DEVELOPER_TOKEN_NOT_APPROVED or a missing header.
		return nil, fmt.Errorf("Google Ads API returned status %d: %s", resp.StatusCode, string(raw))
	}

	var out listAccessibleCustomersResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	return &out, nil
}

// searchCustomerResponse mirrors the JSON shape returned by
// POST /v23/customers/{customerId}/googleAds:search
type searchCustomerResponse struct {
	Results []struct {
		Customer struct {
			ID              string `json:"id"`
			DescriptiveName string `json:"descriptiveName"`
		} `json:"customer"`
	} `json:"results"`
}

// searchTestCustomer is the call that actually proves read access to the
// test client account (GOOGLE_TEST_CUSTOMER_ID), as opposed to
// listAccessibleCustomers, which only ever returns accounts you have DIRECT
// access to — i.e. the manager (GOOGLE_LOGIN_CUSTOMER_ID), never a child
// test client reached only through that manager. See:
// https://developers.google.com/google-ads/api/docs/oauth/access-model
//
// This is why login-customer-id is required here: it tells Google which
// manager account's permissions to use when reaching the target customer.
// Without it, calls against a child account fail even with a perfectly
// valid token + developer-token, because the API has no way to know which
// manager relationship to authorize through.
func searchTestCustomer(accessToken string) (*searchCustomerResponse, error) {
	url := googleAdsAPIBase + "/customers/" + cfg.TestCustomerID + "/googleAds:search"
	body := strings.NewReader(`{"query":"SELECT customer.id, customer.descriptive_name FROM customer LIMIT 1"}`)

	req, err := http.NewRequest("POST", url, body)
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("developer-token", cfg.DeveloperToken)
	// The manager account that the test client is actually linked under.
	// Must be the manager your Google account has DIRECT access to, not
	// necessarily the manager that issued the developer token — those two
	// don't have to be the same account.
	req.Header.Set("login-customer-id", cfg.LoginCustomerID)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("calling Google Ads API: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading API response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		// Common failure here is USER_PERMISSION_DENIED (wrong or missing
		// login-customer-id) or CUSTOMER_NOT_FOUND (wrong test customer ID).
		return nil, fmt.Errorf("Google Ads API returned status %d: %s", resp.StatusCode, string(raw))
	}

	var out searchCustomerResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	return &out, nil
}
