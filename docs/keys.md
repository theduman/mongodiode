# Keys

<!-- Generated from the help screen by TestKeysDoc (internal/ui/app/keysdoc_test.go). Do not edit by hand. -->

The same list opens in mongodiode with `?`. `␣` is the space bar, the leader key: press it, and a hint shows the keys that can follow. Keys under a section such as *Sidebar* work while that part of the screen has the focus. Keys with a name in the last column can be changed, see [Changing keys](usage.md#changing-keys).

## ␣ Space (leader)

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `␣` | Leader key: starts the keys below | `leader` |
| `␣␣` | Find collection | `find` |
| `␣b` | Buffer list (a digit goes to that buffer) | `buffers` |
| `␣c` | Choose connection | `connections` |
| `␣e` | Toggle sidebar | `sidebar.toggle` |
| `␣x` | Close buffer | `buf.close` |
| `␣f` | Edit Query (filter) | `query.edit` |
| `␣p` | Edit Projection | `projection.edit` |
| `␣s` | Edit Sort | `sort.edit` |
| `␣F` | Clear Query | `query.clear` |
| `␣P` | Clear Projection | `projection.clear` |
| `␣S` | Clear Sort | `sort.clear` |
| `␣r` | Reload collection list | `reload` |

## g

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `gt` | Next buffer (with a count: buffer N) | `buf.next` |
| `gT` | Previous buffer | `buf.prev` |
| `g<` | First page | `page.first` |
| `g>` | Last page | `page.last` |
| `gs` | Schema panel | `schema` |
| `gi` | Indexes view | `indexes` |
| `gC` | Exact count (with filter) | `count` |
| `gg` | First document of page / Top | `top` |
| `gf` | Follow ObjectId | `follow` |

## y — copy

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `yy` | Copy document (shell format) | `copy.document` |
| `yc` | Copy value / Copy the value on the line | `copy.value` |

## z — tree folds

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `za` | Expand/collapse | `tree.toggle` |
| `zo` | Open | `fold.open` |
| `zc` | Collapse | `fold.close` |
| `zR` | Expand all | `expand.all` |
| `zM` | Collapse all | `collapse.all` |

## ctrl-w — focus

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `<ctrl+w>h` | Focus: sidebar | `focus.sidebar` |
| `<ctrl+w>l` | Focus: main area | `focus.main` |
| `<ctrl+w>w` | Switch focus | `focus.toggle` |

## General

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `<ctrl+h>` | Focus: sidebar | `focus.sidebar` |
| `<ctrl+l>` | Focus: main area | `focus.main` |
| `L` | Next buffer | `buf.next` |
| `H` | Previous buffer | `buf.prev` |
| `:` | Command line | `command` |
| `?` | Help | `help` |
| `q` | Close buffer / quit | `quit` |
| `<esc>` | Cancel running query / clear search |  |

## JSON · Table · Tree · Indexes

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `<tab>` | View: JSON → Table → Tree → Indexes | `view.next` |
| `<shift+tab>` | Previous view | `view.prev` |
| `r` | Refresh | `refresh` |
| `/` | Search | `search` |
| `n` | Next match | `search.next` |
| `N` | Previous match | `search.prev` |

## JSON · Table · Tree

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `<ctrl+f>` | Next page | `page.next` |
| `<ctrl+b>` | Previous page | `page.prev` |
| `=` | Add to Query: field = this value | `filter.value` |

## JSON · Table

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `h ←` | Left / Scroll left | `left` |
| `l →` | Right / Scroll right | `right` |

## JSON · Table · Tree · Indexes · Sidebar

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `j ↓` | Down | `down` |
| `k ↑` | Up | `up` |
| `G` | Last document of page / Bottom | `bottom` |
| `<ctrl+d>` | Half screen down | `half.down` |
| `<ctrl+u>` | Half screen up | `half.up` |

## JSON

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `J` | Next document | `document.next` |
| `K` | Previous document | `document.prev` |
| `0` | Scroll to line start | `line.start` |

## Table · Tree

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `K` | Full value + BSON type | `value.info` |

## Table

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `w` | Next field | `column.next` |
| `b` | Previous field | `column.prev` |
| `0` | First field | `column.first` |
| `$` | Last field | `column.last` |
| `⏎` | Open document in Tree | `open.tree` |
| `s` | Sort by this field | `sort.column` |

## Tree · Sidebar

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `l →` | Open / step in / Expand | `expand` |
| `h ←` | Collapse / parent | `collapse` |

## Tree

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `⏎` | Expand/collapse | `tree.toggle` |

## Sidebar

| Keys | Action | Name in `keys.yaml` |
|------|--------|------|
| `⏎ o` | Open (collection → buffer) | `sidebar.open` |
| `x` | Disconnect (on a connection) | `disconnect` |

## Commands

| Keys | Action |
|------|--------|
| `:q` | Close the buffer (quit when none is open) |
| `:qa` | Quit |
| `ctrl-c ctrl-c` | Quit, from anywhere (once: cancel the running query) |
| `:bd` | Close the buffer |
| `:bn  :bp` | Next / previous buffer |
| `:b N` | Go to buffer N |
| `:e coll` | Open a collection by name |
| `:limit N` | Documents per page |
| `:count` | Exact count (with the filter) |
| `:resample` | Read the sample documents for the schema again |
| `:json :table :tree :indexes` | Switch the view |
| `:conn name` | Connect (without a name: connection list) |
| `:noh` | Clear the search highlight |
| `:h` | This help |

## Connections

| Keys | Action |
|------|--------|
| `␣c` | Connection list (⏎ connects or switches) |
| `ctrl-a` | New connection (in the list) |
| `ctrl-e` | Edit the selected connection (in the list) |
| `ctrl-r` | Delete the selected connection: press twice (in the list) |
| `ctrl-t` | Test the connection without saving (in the form) |
| `ctrl-x` | Disconnect the selected connection (in the list) |
| `esc  ctrl-c` | Cancel the running query (the server stops it too) |

## Mouse

| Keys | Action |
|------|--------|
| `click` | Select |
| `double click` | Open the document in Tree |
| `click header` | Sort by the field |
| `wheel` | Scroll |
| `shift+wheel` | Scroll sideways |
| `click a view name` | Switch the view (JSON / Table / Tree / Indexes) |
| `click ◀ ▶` | Previous / next page |
| `click a bar field` | Edit Query / Projection / Sort / Skip / Limit |
| `click ✕` | Clear that field |
| `middle click tab` | Close the tab |
| `drag sidebar edge` | Resize the sidebar |
| `Option/Shift+drag` | Select text (iTerm2, Ghostty …) |
