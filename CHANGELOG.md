# Changelog

All notable changes to this project are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.2.0] - 2026-12-22

- Keys can be changed. On the help screen (`?`) press `e` on an action and then its new key; `a` adds a key, `d` goes back to the default, `x` leaves the action without a key. A key that is in use is taken from the other action, and the screen says so first. The changes are saved in `~/.config/mongodiode/keys.yaml`, which can also be written by hand, with another leader key if you like; a line with a mistake is left out and reported. `mongodiode -keys` prints every action with its keys.
- `ctrl+c` quits only when pressed twice: the first one asks for the second. Any other key or a click takes it back. `:q`, `:qa` and `q` still quit at once, and `ctrl+c` still cancels a running query first.
- Indexes view next to JSON / Table / Tree (`tab`, `gi`, `:indexes` or a click): every index with its keys, unique or not, when a TTL index deletes documents (`30 days after createdAt`), and every other option the server lists: sparse, partial filter, collation, hidden, text weights …. It replaces the `gi` popup, which only showed keys and unique. The sidebar marks TTL indexes, and `⏎` on an index there shows the same details.
- MCP: `describe_collection` returns each index's details, not only its name and keys: `expire_after_seconds` for a TTL index and every other option the server lists (`options`: partial filter, sparse, collation, hidden …). The `_id_` index is marked unique.
- Fixed: when the indexes could not be read (e.g. no privilege), the index list was just empty. The error is now shown.
- The tabs start above the main area instead of at the far left over the sidebar. When they do not fit, scroll them sideways with two fingers on the trackpad or with the mouse wheel while the pointer is on them; switching to a tab scrolls it into view. `+` stays visible at the right.
- Fixed: with no tab open, clicking `+` did nothing.
- Fixed: going back a page (◀, `ctrl+b`) was much slower than going forward on large collections: the server read every document from the end of the collection back to the page. It now reads only the page.

## [1.1.0] - 2026-12-11

- Editing a connection: when the hosts or the user in the URI change and the password field is left empty, the saved password is no longer sent to the new target, neither by "test connection" nor after saving (it is removed). The form says so; type the password again, or leave it empty for none.
- The title bar tells a checked certificate from an unchecked one: `TLS ✓` normally (also with `tlsAllowInvalidHostnames`, which still checks the chain), a yellow `TLS (unverified)` for a remote server with `tlsInsecure=true`. Before, both showed the same green `TLS`.
- MCP: `find` cuts strings longer than 2000 characters (binary data over 2000 bytes) with a note of their full size, like sqldiode, and stops reading once the documents add up to about 4 MB. Before, values were returned whole and up to 101 documents (each up to 16 MB) were read into memory before the 100K-character cap applied; the first document was always shown in full.
- Security: text from the database can no longer steer the terminal. Field names (table header, tree, schema panel), value info, index, database and collection names and the server version passed escape sequences (hyperlinks, colors, bells) through; cells missed BEL and C1 controls. All of them are now shown as visible symbols (`␛`, `␇`, …), and the screen drops any escape sequence other than the app's own colors before it is drawn.
- Fixed: when a new query, projection or sort failed to load, the previous documents stayed on screen (and could be copied) under it. They are now cleared and the error is shown. A failed next/previous page still keeps the current page.
- Fixed: renaming a connection moved its saved password before writing the file. If writing failed, the connection kept its old name while the password sat under the new one. Now the password is copied first and the old entry removed only after the file is saved.
- Fixed: testing a connection in the form (`ctrl+t`) now uses the same defaults as saving: `~/` in the CA file is expanded and the default read preference applies.
- A spinner turns while a query runs, in the tab, in the status bar next to the running time (`⠹ 2.3s · esc: cancel`) and on an empty page while it loads; the sidebar's `loading…` lines spin too. It only redraws while something runs.
- JSON view: a line cursor. On a field's line `=` adds `field: value` to the query (nested fields by their dotted path, e.g. `items.0.sku`), `yc` copies the value and `gf` follows an `ObjectId`, as in the table and the tree. Clicking a line moves the cursor there.
- `ctrl+d` / `ctrl+u` in the table, the tree and the sidebar now scroll the view by half a screen together with the cursor, like Vim. Before, only the cursor moved and the view followed one line at a time once the cursor reached the edge.
- `␣b` then a digit goes straight to that buffer (`␣b3`: buffer 3), like a leader-key buffer jump in Neovim. The buffer list shows the hint; once a search is typed, digits are part of it.
- Light terminal themes: the colors follow the terminal's background, with a light palette for light backgrounds (dark stays the default when the terminal does not report its background).
- `NO_COLOR` and terminals without colors: the cursor, the active tab and badges are drawn in reverse video and selected rows underlined, so they stay visible without background colors.
- `tlsAllowInvalidHostnames=true` in the URI now works: the certificate is checked against the CA file (`tlsCAFile` or `caFile`) but not the host name, e.g. through an SSH tunnel to `localhost`. The Go driver ignores the option, so before this the host name was still checked and the connection was refused.
- `tlsAllowInvalidCertificates=true` in the URI is refused with a clear error. The Go driver ignores it, so the certificate was still checked and the connection failed with a confusing certificate error.
- Fixed: paging with a sort on a field could skip documents (values of different types) or repeat them (arrays), and stop early. Only the default `_id` order still continues from the last `_id`; other sorts, and `{_id: 0}`, page with skip. `{_id: 0}` now also hides `_id` in the JSON and Tree views and in copies.
- Fixed: the query parser read `{quantity: 1 2}` as `{quantity: 12}`. A missing comma is now an error. `\u` escapes of characters like emoji are decoded correctly.
- Views: opening one no longer runs its pipeline for an estimated count, and MCP `describe_collection` works on a view (`view: true`, fields only) instead of failing.
- Connecting no longer needs a primary when the connection reads from secondaries, and a `readPreference` in the URI wins over the connection's setting, with its tags and `maxStalenessSeconds`.
- MCP: `find` without a sort now really sorts by `_id`, as documented.
- Large documents: a page in the app stops after 32 MB and the next one continues, the schema sample reads at most 16 MB, and the first document of an MCP `find` is cut when it exceeds the result limit.
- MCP: an unreachable server no longer makes calls to the other connections wait until the call times out. In the app, listing collections and loading their details stop after 30 seconds with an error instead of loading forever.
- Fixed: a connect still running when its connection was edited, deleted or disconnected came back later and was used with the new settings. The late result is now ignored and the new settings connect.
- Fixed: when saving the connections file failed, a newly typed password stayed in the keyring next to the old settings. The previous password is now put back.
- Built with Go 1.26.12, which fixes three vulnerabilities in `net/http` (GO-2026-7049, GO-2026-7051, GO-2026-7052).

## [1.0.1] - 2026-12-09

- Homebrew: `brew install theduman/tap/mongodiode`.

## [1.0.0] - 2026-12-09

First public release.

- Read-only terminal browser for MongoDB with vim-style keys, several connections open at once in a sidebar tree, buffers, search with match count, and mouse support.
- Built-in MCP server (`mongodiode mcp`) that lets AI agents read the configured connections, limited to each connection's database. Only connections with MCP on (`mcp: true`, set in the connection form) are exposed; the connections file is read on every call, so changes apply without restarting the server.
- Passwords are kept in the OS keyring, never in the connections file.
- `ctrl-t` in the connection form tests the connection before it is saved.
- `ctrl-r` (twice) in the connection list deletes a connection and its saved password.
- `find` never lets the server spill a sort to disk (`allowDiskUse: false`).

[1.2.0]: https://github.com/theduman/mongodiode/releases/tag/v1.2.0
[1.1.0]: https://github.com/theduman/mongodiode/releases/tag/v1.1.0
[1.0.1]: https://github.com/theduman/mongodiode/releases/tag/v1.0.1
[1.0.0]: https://github.com/theduman/mongodiode/releases/tag/v1.0.0
