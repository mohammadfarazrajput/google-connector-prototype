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

*(screenshot placeholders — add your own screenshots here for each step above)*

### 2. Google Ads developer token
- Created a Manager (MCC) account at
  https://ads.google.com/home/tools/manager-accounts
- Applied for a developer token under Admin → API Center — issued instantly
  at **Test Account** access level (no approval wait)
- Created a test manager account, then a test client account underneath it,
  to have something for the test API call to read

*(screenshot placeholders)*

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

## Gotchas I hit (fill in with your real experience when you run this)

- **No refresh token on second run**: Google only returns `refresh_token` on
  the *first* consent grant unless you force it. Fixed by always sending
  `access_type=offline` **and** `prompt=consent` on every `/login`.
- **`DEVELOPER_TOKEN_NOT_APPROVED` / 401 on the Ads API call**: the
  `developer-token` header is separate from the OAuth `Authorization` header
  and easy to forget — `golang.org/x/oauth2` (if used) does not add it for you.
- **`redirect_uri_mismatch`**: the URI built in `/login` must be byte-for-byte
  identical to the one registered in Cloud Console credentials.
- **"App not verified" warning screen**: expected in Testing mode — click
  Advanced → Go to Matus Connector (Dev). Only accounts added as Test users
  can get past this.
- **Wrong API version**: this prototype uses `v23`. `v17` is sunset.

(Replace this section with what you actually hit while running it — the
task explicitly wants your real gotchas, not a generic list.)

## Running it

```bash
cp .env.example .env
# fill in GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, GOOGLE_DEVELOPER_TOKEN, GOOGLE_TEST_CUSTOMER_ID

go run .
# open http://localhost:8080
```

## Acceptance checklist (from the task doc)

- [ ] "Connect Google Ads" reaches the real Google consent screen
- [ ] `/callback` returns both an access token and a non-empty refresh token
- [ ] `listAccessibleCustomers` returns at least the test customer ID
- [ ] Request includes the `developer-token` header (show in the recording)
- [ ] `/refresh` returns a new access token
- [ ] Uses API v23
- [ ] No secrets committed; `.env` git-ignored; `.env.example` present
- [ ] This README documents Cloud Console setup, developer-token acquisition,
      scopes, the flow, and gotchas
- [ ] 2-3 min screen recording of the live flow
