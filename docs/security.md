# Security model

mongodiode promises one thing above all: **it cannot change a database**, from the app or through MCP, even when the user could, even on a server without authentication. This page explains how, and where the limits are.

## Layers

1. **No way to write in the code.** Only one package can use the MongoDB driver, and it has read methods only: list databases, collections and indexes, `find`, `count`, estimated count. There is no insert, update, delete, `aggregate` (so no `$out` / `$merge`), and no free-form command; no pipeline you write is ever sent (`count` is the driver's fixed `$match` + `$group` pipeline, built from your filter); the only commands sent are three fixed diagnostics (`hello`, `buildInfo`, `connectionStatus`). Tests check the code itself: the read-only client's method list and every driver call in that package are on an allow-list, so a new write path fails the build's tests.
2. **No server-side JavaScript.** `$where`, `$function`, `$accumulator` and `$expr` are refused in filters, projections and sorts, at any depth. The check runs on the exact BSON that would be sent, so quoting, unicode escapes, nesting under `$not` / `$elemMatch` / `$or`, or any Go type carrying the document cannot slip one through.
3. **Gentle reads.** Connections read from secondaries by default (`secondaryPreferred`), so browsing keeps load off the primary, and `find` never lets a sort spill to disk on the server (`allowDiskUse: false`, also on MongoDB 6.0+ where the server would allow it by default). A sort on an unindexed field that does not fit the server's memory limit fails with a clear message instead of loading the server.
4. **Database scope (MCP).** A connection with a `database` cannot reach any other database.
5. **Terminal safety.** Values, field names, collection and index names and error messages come from the database and could hold escape sequences (colors, hyperlinks, clipboard writes, screen clears) or other control characters. The app shows them as visible symbols (`␛`, `␇`, …) instead of passing them to the terminal, and drops any escape sequence other than its own colors from the screen before it is drawn.

## Tested against a real server

The test suite runs hostile filters, projections and sorts (server-side JavaScript in every form, `$out`, `$merge`, `$set`, shell code, two documents in one) and dangerous names (`$cmd`, `system.js`, `admin.system.users`, names with NUL bytes …) through every entry point — the read-only client, the query bar and every MCP tool — against a real MongoDB without authentication. It compares a snapshot of `dbHash`, collections, indexes, users, roles, profiling level and the list of databases before and after.

## Limits

- Reads can still be heavy: a filter on an unindexed field scans the collection. In the app nothing stops a long query except you (`esc`) or the server's own limits; through MCP each call stops after 30 seconds.
- A **read-only MongoDB user** is still the strongest protection. mongodiode shows `⚠ RW user`, or `⚠ RW (no auth)` for a server without authentication, so you know the protection comes from mongodiode.
- A password written into a connection URI is stored in plain text; keep passwords in the keyring.

## Reporting a problem

A way to write through mongodiode is a security bug. Please report it privately: **Security → Report a vulnerability** on the [repository](https://github.com/theduman/mongodiode/security). See [SECURITY.md](https://github.com/theduman/mongodiode/blob/main/SECURITY.md).
