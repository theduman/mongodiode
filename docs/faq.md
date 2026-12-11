# FAQ

**Do I need a read-only MongoDB user?**
No. mongodiode stays read-only with any user, even without authentication. A read-only user is still recommended (see [limits](security.md#limits)).

**Why was my filter refused?**
The message names the field and the problem: a syntax error, or an operator that runs JavaScript on the server (`$where`, `$function`, `$accumulator`, `$expr`). Write the condition with regular query operators instead.

**Why does sorting fail with a memory limit message?**
No index covers the sort and the data is too big to sort in memory. mongodiode does not let the server spill it to disk, to protect the server. Sort on an indexed field, or narrow the filter.

**Can I run an aggregation pipeline?**
No. `aggregate` can write (`$out`, `$merge`), so no pipeline you write is ever sent. Use filters, projections, sorts and counts. (`count` uses the driver's own fixed `$match` + `$group` pipeline, built from your filter.)

**Can I edit documents?**
No, and that will not change. Use another client for writes.

**Why does the agent say a collection is in another database?**
The connection has a `database`, and MCP keeps the agent inside it. Add a second connection without `database` (or for the other database) and expose it with `mongodiode mcp`.

**Where are my passwords?**
In the OS keyring (Keychain, Secret Service, Credential Manager), never in `connections.yaml` — unless you write one into the URI, which mongodiode warns about.

**It does not connect on a Linux server.**
Without a Secret Service there is no keyring: connections without a password work, saved passwords do not.

**The colors look wrong.**
mongodiode asks the terminal for its background color at start and uses a dark or a light palette to match. Terminals that do not answer get the dark palette. With `NO_COLOR` set (or a terminal without colors) the cursor, the active tab and badges are drawn in reverse video and selected rows are underlined.
