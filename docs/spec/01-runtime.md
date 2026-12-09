# 01 Runtime: Config, Startup, Packaging, Auth, Secrets

## Server configuration (`internal/config`)

There are flags and environment variables. A flag wins over its environment variable, and an
environment variable wins over the default.

| Flag | Env var | Default | Meaning |
|---|---|---|---|
| `--listen` | `SOLARVIEW_LISTEN` | `:8080` | HTTP listen address |
| `--data-dir` | `SOLARVIEW_DATA_DIR` | `./data` | Data directory (created if missing, mode 0700) |
| `--plugin-dir` | `SOLARVIEW_PLUGIN_DIR` | `<data-dir>/plugins` | Plugin directory |
| `--log-level` | `SOLARVIEW_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `--dev` | `SOLARVIEW_DEV` | `false` | Dev mode: serve the UI from `./web/dist` on disk instead of the embed, and log as text instead of JSON |

`config.Load(args []string, getenv func(string) string) (Config, error)` must be pure, so it
can be tested without touching the real environment.

## Data directory layout

```
<data-dir>/
├── solarview.db          SQLite database (WAL mode)
├── secret.key            32 random bytes, mode 0600, created on first run, never rotated
├── plugins/              installed plugins (one subdirectory per plugin)
└── plugins.backup/       previous copies of bundled plugins replaced during updates
```

If `secret.key` is missing but the database already has plugin instances with encrypted
values, log an error and refuse to start. Generating a new key would make existing secrets
unreadable.

## Startup sequence (`internal/app`)

`app.Run(ctx, cfg)` does these steps in this exact order. If any step fails, return the error.
`main` prints it and exits with code 1.

1. Create the data directory and plugin directory if missing.
2. Load or create `secret.key` → `secrets.NewBox(key)`.
3. Open the store: `store.Open(ctx, path)`. This opens GORM with the `glebarez/sqlite` driver
   and sets pragmas `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=5000` and
   `synchronous=NORMAL` in the DSN. It then runs AutoMigrate and any pending explicit
   migrations (`02-data.md` § Database).
4. Install or update bundled plugins: `plugin.InstallBundled(bundledFS, pluginDir, backupDir)`.
5. Build the runtime, the host and `plugin.NewOAuth(registry, store, box, log)`. Assign the
   OAuth manager to `host.OAuth` (and later to `api.Server.OAuth`). Then load all plugins with
   `registry.LoadAll(ctx)`. Load errors are recorded in the registry, not returned.
6. Reconcile plugin instances with loaded plugins (see `03-plugins.md` § Instance
   reconciliation).
7. Start the plugin directory watcher.
8. Build the forecast runner, alert manager, controller, ingest scheduler and HTTP server.
9. Start the background goroutines:
   - ingest scheduler
   - forecast runner workers
   - alert delivery worker
   - maintenance loop (retention, hourly base load refresh, daily calibration)
10. Trigger one forecast run per power plant.
11. Start the HTTP server. Block until `ctx` is cancelled (SIGINT/SIGTERM via
    `signal.NotifyContext` in `main`).

### Shutdown

When `ctx` is cancelled:
- Call `http.Server.Shutdown` with a 10 s timeout.
- Cancel the background goroutines and wait for them with a `sync.WaitGroup` (10 s max).
- Close the watcher, then close the store.

## Packaging

All static files are embedded with `embed.FS`:

| What | Where | Embedded by |
|---|---|---|
| UI build output | `web/dist/` | `web/embed.go` → `web.Dist() fs.FS` (`//go:embed all:dist`) |
| Bundled plugins | `plugins/<name>/` | `plugins/embed.go` → `var FS embed.FS` (`//go:embed all:*`, excluding `embed.go` at read time) |
| Load profile templates | `internal/profile/templates/*.json` | `internal/profile/templates.go` |

`web/dist/` contains only `.gitkeep` in git. The Vite build writes into it. If `index.html`
is not present in the embed (for example, when the UI wasn't built), the SPA handler serves
a plain-text 200 response: `Solar View UI not built. Run "make ui".`

### Makefile targets

```make
ui:       cd web && npm ci && npm run build
build:    go build -o bin/solarview ./cmd/solarview
release:  ui then CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/solarview ./cmd/solarview
test:     go vet ./... && go test ./...
dev:      go run ./cmd/solarview --dev --data-dir ./data   (run "cd web && npm run dev" separately)
```

`VERSION` defaults to `git describe --tags --always --dirty`.

## Authentication (`internal/auth`)

Solar View is single-user.

- **Password.** Minimum 10 characters, maximum 128. Hash with `bcrypt` at cost 12. Stored in
  `users` (exactly one row, `id = 1`).
- **Setup.** `POST /api/setup` works only while the `users` table is empty. Otherwise it
  returns 409 `already_set_up`.
- **Sessions.**
  - Token: 32 bytes from `crypto/rand`, base64url (no padding) in the cookie.
  - Stored as `hex(sha256(token))` in `sessions` with `expires_at = now + 30 days`.
  - Cookie: name `solarview_session`, `Path=/`, `HttpOnly`, `SameSite=Lax`. Set `Secure`
    when `r.TLS != nil` or the header `X-Forwarded-Proto: https` is present.
  - Each authenticated request whose session expires in under 15 days extends it to
    now + 30 days.
- **Middleware.**
  - Requests to `/api/*`, except `GET /api/health`, `GET /api/session`, `POST /api/setup`,
    `POST /api/login` and `GET /api/oauth/callback`, need a valid session. Otherwise return 401
    `{"error":{"code":"unauthorized","message":"login required"}}`.
  - Non-API paths (the SPA) never require auth; the UI redirects to the login page itself.
- **CSRF.** Requests with a method other than GET or HEAD to `/api/*` must have the header
  `X-Requested-With: solarview`. Otherwise return 403 `csrf`. The UI's fetch wrapper always
  sends it.
- **Login throttling.** Keep an in-memory counter. After 5 failed logins within 1 minute,
  return 429 `too_many_attempts` for the rest of that minute.
- **Logout** deletes the session row and clears the cookie (`Max-Age=-1`).
- **Password change** (`PUT /api/password`) requires the current password and deletes all
  other sessions.

## Secrets (`internal/secrets`)

- `Box` wraps AES-256-GCM using the 32-byte key from `secret.key`.
- `Encrypt(plaintext string) (string, error)` returns
  `base64std(nonce(12 bytes) || ciphertext)`.
- `Decrypt(s string) (string, error)` reverses it.
- **Marking secrets.** A plugin's `config_schema` marks secret fields with `"x-secret": true`
  on a **top-level** property. Only top-level string properties can be secret. Ignore
  `x-secret` anywhere else, and log a warning when loading the plugin.
- **Storage.** In `plugin_instances.config_json`, each secret value is stored as the object
  `{"$enc": "<Encrypt output>"}` in place of the string.
- **API responses.** Secret properties that have a value are returned as the string
  `"__unchanged__"`. Properties with no value are omitted.
- **API updates.** If a secret property's value is `"__unchanged__"`, keep the stored
  ciphertext. If it's any other string, encrypt it. If it's missing or `null`, remove it.
- **Validation.** Before validating config against `config_schema`, decrypt all secrets into
  a temporary plaintext copy. Validate the plaintext copy, never the stored form.
- **Plugins.** The `config` object passed to plugin functions has all secret properties
  **removed**. Plugins read them with `secrets.get("<property name>")` (see
  `03-plugins.md`).
- **OAuth tokens.** Access and refresh tokens are encrypted with the same `Box`, as one
  ciphertext per instance in `plugin_oauth_tokens.token_enc` (`02-data.md`). They are never
  returned by the API or written to logs.
