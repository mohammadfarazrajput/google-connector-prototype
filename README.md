# Google Ads OAuth Connector Prototype

Standalone Go prototype proving the Google Ads OAuth flow end-to-end:
consent → callback → token exchange → authenticated test API call → refresh.

This is **not** wired into the Matus codebase — it's a throwaway proof of the flow,
per the task spec.

## How I set it up

### 1. Google Cloud Console
- Created project `matus-connector-dev` at https://console.cloud.google.com
- Enabled the **Google Ads API** under APIs & Services → Library
- Configured the OAuth consent screen:
  - User type: External
  - App name: Matus Connector (Dev)
  - Support email: info@salfars.com
  - Publishing status: **Testing** (added my own Google account as a Test user —
    this skips Google's full OAuth verification, which otherwise takes 4-8 weeks
    for the restricted `adwords` scope)
- Created OAuth client credentials (Web application type), redirect URI
  `http://localhost:8080/callback`

### 2. Google Ads developer token
- Created a Manager (MCC) account at
  https://ads.google.com/home/tools/manager-accounts
- Applied for a developer token under Admin → API Center — issued instantly
  at **Test Account** access level (no approval wait)
- Created a test manager account, then a test client account ("Matus Test Client",
  id: `6421063849`) underneath it — this is the account the second API call targets
- Set `GOOGLE_TEST_CUSTOMER_ID=6421063849` and `GOOGLE_LOGIN_CUSTOMER_ID` to the
  manager account ID in `.env`

## Scopes requested

| Scope | Why |
|---|---|
| `https://www.googleapis.com/auth/adwords` | Full Google Ads API access — needed for the listAccessibleCustomers test call |

Not requested (out of scope for this prototype, noted as a future step):
`https://www.googleapis.com/auth/analytics.readonly` (GA4, used elsewhere in Matus).

## OAuth flow

```
Browser              Go server                  Google
  | click Connect       |                          |
  |--------------------->| GET /login               |
  |  302 -> Google       |-- builds authorize URL ->|
  |                      |
  |  user approves consent screen (Testing mode, test user only)
  |
  |<----------------- 302 to /callback?code=..&state=..
  |--------------------->| GET /callback            |
  |                      |-- POST /token (code, client_id, secret, redirect_uri) -->|
  |                      |<----- access_token + refresh_token + expires_in --------|
  |                      |-- GET /v23/customers:listAccessibleCustomers
  |                      |   Authorization: Bearer <token>
  |                      |   developer-token: <token>                          --->|
  |<--- renders tokens + accessible customer resource names                        |
```

Refresh flow (`/refresh`): POSTs `grant_type=refresh_token` to the same token
endpoint, gets back a new `access_token`. Google does not re-issue a refresh
token on this call — the original one is reused for the life of the prototype.

## Gotchas I hit

- **`listAccessibleCustomers` does not return the test client — this is expected,
  not a bug.** I initially thought the API call was broken because the test client
  (`Matus Test Client`, id `6421063849`) never appeared in the response. It only
  returned the three manager-level accounts (`customers/8194392258`,
  `customers/3356063647`, `customers/1641350701`). Turns out `listAccessibleCustomers`
  only returns accounts you have *direct* access to — a child account reached
  *through* a manager never shows up here, no matter how valid your tokens are.
  The fix was adding a second `googleAds:search` call against
  `/customers/{testCustomerId}/...` with the `login-customer-id` header pointing
  to the parent manager. That call returned `id=6421063849, name="Matus Test Client"`
  and is the real proof of test-account read access.

- **No refresh token on the second run.** The first time I ran through the flow
  without `prompt=consent`, subsequent runs didn't return a refresh token at all —
  Google skips it once consent is already granted. Fixed by always sending both
  `access_type=offline` AND `prompt=consent` on every `/login` redirect. This
  forces the consent screen every time and guarantees a fresh refresh token.

- **`developer-token` header is completely separate from `Authorization`.** Easy
  to miss — `golang.org/x/oauth2` (or any OAuth library) only adds the
  `Authorization: Bearer` header automatically. The `developer-token` header must
  be added manually on every Google Ads API request. Missing it causes
  `DEVELOPER_TOKEN_NOT_APPROVED` or a 401 even with a perfectly valid OAuth token.

- **`login-customer-id` determines authorization path, not token validity.** I
  confused this with the developer token's home MCC at first. They're two separate
  things: the developer token's MCC just sets the access level (Test vs
  Basic/Standard); `login-customer-id` tells Google *which manager relationship*
  to use when authorizing the call to a child account. Wrong or missing
  `login-customer-id` gives `USER_PERMISSION_DENIED` even with everything else
  correct.

- **"App not verified" warning screen on consent.** Expected in Testing mode —
  clicking Advanced → "Go to Matus Connector (Dev)" gets past it. Only Google
  accounts added as Test users in the OAuth consent screen configuration can
  proceed through this warning.

- **`redirect_uri_mismatch` if there's any difference in the URI.** The redirect
  URI in `/login` must be byte-for-byte identical to what's registered in Cloud
  Console credentials — including trailing slashes, http vs https, port number.
  Used `http://localhost:8080/callback` in both places.

- **API version:** used `v23` throughout. `v17` is sunset as of June 2025 and
  will return errors.

## Running it

```bash
cp .env.example .env
# fill in GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, GOOGLE_DEVELOPER_TOKEN,
# GOOGLE_TEST_CUSTOMER_ID, GOOGLE_LOGIN_CUSTOMER_ID

go run .
# open http://localhost:8080
```

## Acceptance checklist (from the task doc)

- [x] "Connect Google Ads" reaches the real Google consent screen
- [x] `/callback` returns both an access token and a non-empty refresh token
- [x] `listAccessibleCustomers` returns the manager account (your direct
      access), confirming OAuth + developer-token are working together
- [x] A second, customer-scoped call against the test client (using
      `login-customer-id`) successfully returns its `customer.id` —
      this is the real proof of test-account read access, not
      `listAccessibleCustomers`
- [x] Request includes the `developer-token` header (show in the recording)
- [x] `/refresh` returns a new access token
- [x] Uses API v23
- [x] No secrets committed; `.env` git-ignored; `.env.example` present
- [x] This README documents Cloud Console setup, developer-token acquisition,
      scopes, the flow, and gotchas
- [ ] 2-3 min screen recording of the live flow
