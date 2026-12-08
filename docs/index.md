# mongodiode

**Read-only MongoDB browser for the terminal and AI agents. It can't write, even with a write-enabled user.**

A *data diode* is a device that lets data flow in one direction only. mongodiode does the same for MongoDB: you, and the AI agents you connect to it, can read a database, and nothing can be written back. Not by a typo, not by a confused agent, not even on a server without authentication.

![mongodiode browsing a MongoDB test database; a write attempt is rejected by the read-only guard](assets/demo.gif)

## What you get

- **A fast terminal browser** with vim-style keys: a sidebar tree of connections, databases and collections with their indexes and inferred schema; documents as **JSON** (mongo shell format), a **table** or a foldable **tree**; a query bar for filter, projection, sort, skip and limit in shell syntax; search with a match count; follow an `ObjectId` to its document.
- **Several connections at once**, each limited to one database if you want; replica sets read from secondaries by default.
- **An MCP server for AI agents** (`mongodiode mcp`): Claude Code, Claude Desktop, Cursor and other MCP clients can list collections, see their indexes and fields, and `find` / `count` on the connections you choose. The agent never sees a password or a URI.
- **Read-only by construction**: the code has no way to write — no insert, update, delete, `aggregate` or free-form command — and server-side JavaScript operators are refused. See the [security model](security.md).

## Quick start

```sh
mongodiode                  # opens the connection form the first time
mongodiode local            # connect straight to a saved connection
claude mcp add mongodiode -- mongodiode mcp         # give an agent read access
```

Next: [install](install.md), then [add a connection](connections.md).
