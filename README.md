<h1 align="center"><img alt="mongodiode" src="docs/assets/logo.svg" height="80"></h1>

**Read-only MongoDB browser for the terminal and AI agents. It can't write, even with a write-enabled user.** Like a data diode, which lets data flow in one direction only, mongodiode lets you and your agents read a database and never write to it.

📖 **Documentation: https://theduman.github.io/mongodiode/**

![mongodiode browsing a MongoDB test database; a write attempt is rejected by the read-only guard](docs/assets/demo.gif)

A read-only terminal browser for MongoDB, with vim-style keys. Documents can be viewed as JSON (shell format), a table or a tree. It cannot write: the app only has read methods, with no `aggregate` and no free-form commands. The same connections can be handed to AI agents through a built-in MCP server.

## Install

Runs on macOS, Linux and Windows. Passwords are kept in the OS keyring: the macOS Keychain, the Secret Service (GNOME Keyring, KWallet) on Linux, the Credential Manager on Windows. On a Linux machine without a Secret Service (servers, containers) only connections without a password work.

With Homebrew:

```sh
brew install theduman/tap/mongodiode
```

Prebuilt binaries for every platform are on the [releases page](https://github.com/theduman/mongodiode/releases).

From source (Go 1.26 or newer; the patched toolchain pinned in `go.mod` is fetched automatically):

```sh
git clone https://github.com/theduman/mongodiode && cd mongodiode
go build -o ~/go/bin/mongodiode ./cmd/mongodiode   # any directory on your PATH works
mongodiode -version
```

## Connections

`~/.config/mongodiode/connections.yaml`. Without this file the app connects nowhere: it starts in the new-connection form, and saving the form creates the file.

Example:

```yaml
connections:
  - name: local
    uri: mongodb://127.0.0.1:27017
    database: shop                  # optional: only this database is listed
  - name: prod
    uri: mongodb://reader@db1.example.com:27017,db2.example.com:27017/?replicaSet=rs0&tls=true
    readPreference: secondaryPreferred   # default
```

Do not put the password in the URI. Save it to the OS keyring:

```sh
mongodiode passwd prod
```

Connections can also be added and edited in the app (`␣c`, then `ctrl-a` / `ctrl-e`).

Several connections can be open at once. Each one is a root of the sidebar tree, with its databases and collections under it. To disconnect, press `ctrl-x` on it in the `␣c` picker, or `x` on it in the sidebar; only its own tabs close. The collection finder (`␣␣`) searches the names in every open connection (not the connection or database name).

## Usage

```sh
mongodiode          # pick a connection in the app
mongodiode prod     # connect directly
```

Press `?` in the app for all keys.

## MCP server for AI agents

`mongodiode mcp` lets an AI agent (Claude Code, Claude Desktop, Cursor …) explore databases and read documents, using the connections and saved passwords above. The agent never sees a password or a URI.

### Setup

Turn MCP on for each connection the agent may use (`MCP` in the connection form, or `mcp: true` in `connections.yaml`); the others are not exposed:

```sh
claude mcp add mongodiode -- ~/go/bin/mongodiode mcp
```

Other MCP clients (Claude Desktop, Cursor):

```json
{
  "mcpServers": {
    "mongodiode": {
      "command": "/Users/you/go/bin/mongodiode",
      "args": ["mcp"]
    }
  }
}
```

The connections file is read on every tool call, so connections you add or turn MCP on for in the app are available right away. `mongodiode mcp local prod` exposes exactly the named connections instead.

Options go before the connection names: `mongodiode mcp -timeout 60s`. Use `-config <file>` before `mcp` for another connections file.

When an agent connects, the server tells it which connections exist and how to use the tools, so a plain question ("how many orders per status?") is enough; the agent does not need to be told to use mongodiode.

The tools are read-only, so you can let Claude Code use them without asking each time. Add this to `~/.claude/settings.json`:

```json
{ "permissions": { "allow": ["mcp__mongodiode"] } }
```

### Tools

| Tool | What it does |
|------|--------------|
| `list_connections` | The exposed connections (name, hosts, user, database) |
| `list_databases` | Databases of a connection |
| `list_collections` | Collections and views with estimated document counts |
| `describe_collection` | Estimated count, indexes with their options (unique, TTL, partial filter, …), and the fields and types found in 40 sample documents |
| `find` | Filter / projection / sort in mongo shell syntax, plus skip and limit. Documents are returned in shell format |
| `count` | Count of the documents matching a filter |

Filters use the same syntax as the app's query bar, e.g. `{status: "paid", createdAt: {$gte: ISODate("2026-01-01")}}`.

### Read-only, even with a user that can write

- The server can only call read methods: no insert, update, delete, `aggregate`, or free-form command exists in its code. A test enforces this.
- `$where`, `$function`, `$accumulator` and `$expr` are rejected in filters, projections and sorts. The check runs on the BSON that would be sent, so no way of writing or nesting them gets through.
- Tests enforce that the read-only client has only read methods and calls only allow-listed driver methods, and run hostile filters, projections, sorts and names through every entry point against a real server without auth, comparing `dbHash`, collections, indexes, users and databases before and after.

This holds even on a server without authentication. A read-only MongoDB user is still the strongest protection when you can get one.

### Limits

- `find` returns 20 documents by default and at most 100 (`limit`). When there are more, the result says so.
- One `find` result is capped at about 100K characters. Strings longer than 2000 characters (binary data over 2000 bytes) are cut, with a note of their full size; reading stops after about 4 MB of documents, so large documents do not fill the memory first.
- Each tool call times out after 30 s (`-timeout`). When it does, the operation is stopped on the server.
- A connection with a `database` allows only that database in every tool.
- Everything the agent reads is sent to its model provider. Expose only connections whose data may leave your machine.

## License

MIT, see [LICENSE](LICENSE). Contributions: [CONTRIBUTING.md](CONTRIBUTING.md). Security reports: [SECURITY.md](SECURITY.md).
