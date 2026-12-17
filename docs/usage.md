# Using mongodiode

```sh
mongodiode               # opens the connection list (or the form, the first time)
mongodiode prod          # connects straight to "prod"
mongodiode -version
```

Press `?` at any time for every key; the same list is on the [Keys](keys.md) page. `␣` below means the space bar, the leader key.

## The screen

| Area | What it shows |
|------|---------------|
| Title bar | Active connection and database, topology, TLS / RW badges, MongoDB version |
| Tabs | One tab (buffer) per opened collection, above the main area; a spinner (`⠹`) while a query runs |
| Sidebar | Every open connection as a tree: databases → collections (with estimated documents) → indexes and the inferred schema |
| Query bar | Query, Projection, Sort, Skip and Limit of the current tab |
| View switcher | **JSON**, **Table**, **Tree** or **Indexes**, and the page buttons ◀ ▶ |
| Status bar | Mode, tab, view, document range, query time, search term with `[current/total]` |

The mode in the bottom-left corner tells where your keys go: **NORMAL** (keys are commands), **COMMAND** (`:` line), **SEARCH** (`/`), **QUERY** / **PROJECTION** / **SORT** … (typing in the query bar), **POPUP** (a list or help is open). `esc` always returns to NORMAL.

## Opening collections

- `␣␣` opens the collection finder. It fuzzy-searches collection names in every open connection; `⏎` opens the collection in a **new tab**, so the same collection can be open several times with different queries.
- In the sidebar, `⏎` on a collection opens it, or switches to its tab if it is already open.
- `:e orders` opens a collection by name.
- Move between tabs with `H` / `L`, `gt` / `gT`, or the list `␣b` (`␣b3` goes straight to buffer 3); close one with `␣x` or `q`.

## Views

`tab` / `shift-tab` cycle the views of the current tab (or `:json`, `:table`, `:tree`, `:indexes`):

- **JSON** (default): documents in mongo shell format, one after another, with full `ObjectId`s and dates. A line cursor moves with `j` / `k`; on a field's line `=` adds it to the query, `yc` copies its value and `gf` follows an `ObjectId`. `J` / `K` jump between documents, `h` / `l` scroll sideways.
- **Table**: one row per document, one column per field (nested fields as `a.b`). `⏎` opens the document in the tree.
- **Tree**: each document as a foldable tree. `l` / `h` open and close, `zR` / `zM` open or close everything.
- **Indexes** (also `gi`): every index of the collection, read-only: its keys, whether it is unique, when a TTL index deletes documents, and any other option the server lists (sparse, partial filter, collation, hidden, text weights …). `r` reads them again.

## Querying

The query bar takes mongo shell syntax: unquoted keys, single or double quotes, `ObjectId(…)`, `ISODate(…)`, `NumberLong(…)`, `/regex/i`.

| Key | Edits |
|-----|-------|
| `␣f` | **Query** (filter), e.g. `{status: "paid", createdAt: {$gte: ISODate("2026-01-01")}}` |
| `␣p` | **Projection**, e.g. `{email: 1, address.city: 1}` |
| `␣s` | **Sort**, e.g. `{createdAt: -1}`; `s` on a table column sorts by it |
| `=` | Adds `field: value` under the cursor (table cell, tree or JSON line) to the query |

While typing, field names (from the inferred schema), operators and values are suggested. `⏎` applies all fields together; a field with an error stays open and the message tells what is wrong. `␣F` / `␣P` / `␣S` clear them.

## Paging and counts

Documents load a page at a time (`:limit N` changes the page size). `ctrl-f` / `ctrl-b` page, `g<` / `g>` jump to the first / last page. In the default `_id` order pages continue from the last `_id` (keyset paging), so deep pages stay fast on large collections. With another sort, or `{_id: 0}`, pages use skip: always exact, even when a field holds values of different types or arrays, but deep pages get slower, and the last page first counts the documents. The total is an estimate until you ask for the exact count with `gC`. A page stops early once its documents add up to 32 MB (large documents), and the next page continues; the schema sample reads at most 16 MB.

## Looking closer

| Key | Does |
|-----|------|
| `K` | Full value and its BSON type |
| `gf` | Follow the `ObjectId` under the cursor (e.g. `userId` → `users`), in a new tab |
| `gs` | Schema panel: fields, types and how often they appear in the sample |
| `gi` | Indexes view: keys, unique, TTL, partial filter … |
| `yy` / `yc` | Copy the document (shell format) / the value |

## Search

`/` searches the loaded page in every view: table cells, JSON lines, tree fields (a match inside a folded node opens it), index details. Matches light up while you type; `n` / `N` jump to the next / previous one, and the status bar shows `/term [3/12]`. `esc` or `:noh` clears it.

## Long queries

A query runs until the server finishes it. `esc` (or `ctrl-c`) cancels it, and the operation is stopped on the server too, not just abandoned.

With no query running, `ctrl-c` twice quits the app, from anywhere. `:qa` quits at once.

## Changing keys

Press `?`, move to an action with `j` / `k` and press:

| Key | What it does |
|-----|--------------|
| `e` | Change its key: press the new key, or keys one after another (`g` `n`), then `⏎` |
| `a` | Add a key and keep the ones it has |
| `d` | Back to the default |
| `x` | No key |

A key that another action has is taken from it; the screen says from which one before you press `⏎`. The change works at once and is saved in `~/.config/mongodiode/keys.yaml` (or `$XDG_CONFIG_HOME/mongodiode/`), which holds only what you changed. You can also write that file yourself; it is read when mongodiode starts:

```yaml
leader: ","                 # instead of the space bar
keys:
  page.next: ctrl+n
  page.prev: [ctrl+p, "["]  # more than one key
  buf.close: leader q       # the leader, then q
  down: e                   # in every view and the sidebar
  refresh: none             # no key
```

- `mongodiode -keys` prints every action with its keys, in the format of the file. The names are also on the [Keys](keys.md) page.
- A key is a character (`n`, `G`), a name (`enter`, `tab`, `space`, `backspace`, `delete`, `home`, `pgup`, `f5` …) or either with `ctrl+`, `alt+` or `shift+`. Put quotes around symbols: `"["`, `"/"`.
- A line with a mistake is left out and the default stays. The status bar then shows `⚠ keys.yaml`, and `?` lists what is wrong.
- The arrow keys, `esc` and `ctrl+c` always work, and `1`–`9` start a count (`3j`), so none of them can be given to another action. Keys inside lists, forms, pop-ups and while typing cannot be changed.

## Mouse

Click to select, double-click to open a document in the tree, click a header to sort, click JSON / Table / Tree / Indexes to switch the view, ◀ ▶ to page, click a query bar field to edit it and ✕ to clear it, scroll with the wheel (`shift` for sideways), scroll the tabs with the wheel or two fingers on the trackpad while the pointer is on them, middle-click a tab to close it, drag the sidebar edge to resize it. Hold `Option` (macOS) or `Shift` to select text with the terminal.
