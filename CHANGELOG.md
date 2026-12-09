# Changelog

One entry per closed ticket, newest first. Entries are added by `/ticket-close`.
Format: `## <close date> — <Title>`, a short summary, bullets of user-visible and
spec changes, and how to find its commits.

<!-- new entries go below this line -->

## 2026-12-09 — OAuth Plugin Capability

Plugins can now sign in to cloud APIs that use OAuth. Solar View handles the sign-in, then
stores the tokens encrypted and keeps them refreshed.

- New `oauth` manifest block. The client ID and secret can be hard-coded in the plugin or
  taken from config fields. A plugin can also set an optional fixed redirect URI.
- New host functions `oauth.accessToken()` and `oauth.refresh()`.
- The plugin instance form has an **Account connection** section with Connect, Reconnect and
  Disconnect. For plugins with a fixed redirect URI, it also has a field where the user
  pastes the address they landed on.
- New endpoints:
  - `GET|DELETE /api/plugin-instances/{id}/oauth`
  - `POST …/oauth/start`
  - `POST …/oauth/complete`
  - the public `GET /api/oauth/callback`
- `GET /api/plugins` gains `oauth`.
- New table `plugin_oauth_tokens`, cascade-deleted with its instance. It's created
  automatically by AutoMigrate, with no explicit migration.
- The plugin author guide has a new section, "Signing in with OAuth".

Ticket: [`tickets/2026-12-09.oauth.md`](tickets/2026-12-09.oauth.md) · Commits: `git log --grep='^2026-12-09\.oauth:'`
