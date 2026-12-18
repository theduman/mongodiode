# MCP for AI agents

`mongodiode mcp` is a [Model Context Protocol](https://modelcontextprotocol.io) server. It lets an AI agent explore your databases and read documents through the same connections and saved passwords you use in the app. The agent never sees a password or a URI.

## Setup

Turn **MCP** on for each connection the agent may use: open the connection form (`ctrl-e` in the connection picker) and set `MCP` to `on`, or add `mcp: true` to it in `connections.yaml`. Connections with MCP off are not exposed.

=== "Claude Code"

    ```sh
    claude mcp add -s user mongodiode -- mongodiode mcp
    ```

    `-s user` makes it available in every project. Check it with `claude mcp list`.

=== "Claude Desktop / Cursor / others"

    ```json
    {
      "mcpServers": {
        "mongodiode": {
          "command": "/usr/local/bin/mongodiode",
          "args": ["mcp"]
        }
      }
    }
    ```

    Use the full path to the binary; these apps do not always see your shell's `PATH`.

The connections file is read again on every tool call: a connection you add, change or turn MCP on for in the app is available to the agent right away, without registering the server again or restarting the agent.

To expose fixed connections instead, name them: `mongodiode mcp local prod` exposes exactly those, whatever their MCP setting.

Options go before the connection names: `mongodiode mcp -timeout 60s`. `-config <file>` goes before `mcp`.

## Asking questions

When an agent connects, the server tells it what it is for, which connections exist and how far each one reaches. A plain question is enough:

> Which fields do documents in `orders` have, and how many orders are still unpaid?

The agent lists the collections, looks at their fields and indexes, and writes the filters itself.

## Tools

| Tool | Input | Returns |
|------|-------|---------|
| `list_connections` | — | The exposed connections: name, hosts, user, database |
| `list_databases` | `connection` | Databases (only the connection's own one if it has a `database`) |
| `list_collections` | `connection`, optional `database` | Collections and views with estimated document counts |
| `describe_collection` | `connection`, `collection`, optional `database` | Estimated count, indexes (`keys`, `unique`, `expire_after_seconds` for a TTL index, and every other option the server lists in `options`, e.g. `{hidden: true, partialFilterExpression: {status: "paid"}}`), and the fields and types found in 40 sample documents. For a view: `view: true` and only the fields (a view has no indexes, and counting it runs its pipeline) |
| `find` | `connection`, `collection`, optional `database`, `filter`, `projection`, `sort`, `skip`, `limit` | Documents in mongo shell format, and whether more exist |
| `count` | `connection`, `collection`, optional `database`, `filter` | The number of matching documents |

`filter`, `projection` and `sort` use mongo shell syntax, the same as the app's query bar: `{status: "paid", createdAt: {$gte: ISODate("2026-01-01")}}`. All tools are marked read-only for the client.

`find` sorts by `_id` ascending unless `sort` is given. Documents with equal sort values have no fixed order, so when paging with `skip`, end the sort with `_id` (`{createdAt: -1, _id: 1}`). The `_id` is not added automatically: it would stop MongoDB from using an index on `createdAt` for the sort. Pages may also shift if the collection changes between calls.

## Skipping the permission prompt (Claude Code)

The tools cannot change anything, so you can let Claude Code use them without asking each time:

```json title="~/.claude/settings.json"
{ "permissions": { "allow": ["mcp__mongodiode"] } }
```

Or answer *Yes, and don't ask again* the first time each tool is used.

!!! note "Only for data that may reach the model"
    Without the prompt, every result goes to the model provider unseen. Do this only for connections whose data may leave your machine, and connect them with a read-only database user. To keep collections or fields out entirely, use a MongoDB user whose role cannot read them: the server enforces that, whatever the agent asks.

## Limits

- `find` returns 20 documents by default and at most 100 (`limit`). When there are more, the result says so.
- One `find` result is capped at about 100,000 characters. A single document longer than that is cut, with a note to use a projection.
- Strings longer than 2000 characters, and binary data over 2000 bytes, are cut with a note of their full size: `"…" /* 150000 bytes, cut */`.
- `find` stops reading once the documents add up to about 4 MB, so large documents do not fill the memory first; the result then says more exist.
- Each call stops after 30 seconds (`-timeout`), and the operation is stopped on the server.
- There is no `aggregate`: grouping and joins are not available. Use `count` with filters, or several `find`s.
- A connection with a `database` allows only that database in every tool. A connection without one reads everything its user can.

!!! warning "Your data goes to the model provider"
    Everything the agent reads is sent to the company that runs the model. Expose only connections whose data may leave your machine, and prefer a connection limited to one database.
