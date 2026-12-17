# Keys

<!-- Generated from the help screen by TestKeysDoc (internal/ui/app/keysdoc_test.go). Do not edit by hand. -->

The same list opens in mongodiode with `?`. `␣` is the space bar, the leader key: press it, and a hint shows the keys that can follow. Keys under a section such as *Sidebar* work while that part of the screen has the focus.

## ␣ Space (leader)

| Keys | Action |
|------|--------|
| `␣␣` | Find collection |
| `␣b` | Buffer list (␣bN: buffer N) |
| `␣c` | Choose connection |
| `␣e` | Toggle sidebar |
| `␣x` | Close buffer |
| `␣f` | Edit Query (filter) |
| `␣p` | Edit Projection |
| `␣s` | Edit Sort |
| `␣F` | Clear Query |
| `␣P` | Clear Projection |
| `␣S` | Clear Sort |
| `␣r` | Reload collection list |

## g

| Keys | Action |
|------|--------|
| `gt` | Next buffer (Ngt: buffer N) |
| `gT` | Previous buffer |
| `g<` | First page |
| `g>` | Last page |
| `gs` | Schema panel |
| `gi` | Indexes view |
| `gC` | Exact count (with filter) |
| `gg` | First document of page / Top |
| `gf` | Follow ObjectId |

## y — copy

| Keys | Action |
|------|--------|
| `yy` | Copy document (shell format) |
| `yc` | Copy value / Copy the value on the line |

## z — tree folds

| Keys | Action |
|------|--------|
| `za` | Expand/collapse |
| `zo` | Open |
| `zc` | Collapse |
| `zR` | Expand all |
| `zM` | Collapse all |

## ctrl-w — focus

| Keys | Action |
|------|--------|
| `<ctrl+w>h` | Focus: sidebar |
| `<ctrl+w>l` | Focus: main area |
| `<ctrl+w>w` | Switch focus |

## General

| Keys | Action |
|------|--------|
| `<ctrl+h>` | Focus: sidebar |
| `<ctrl+l>` | Focus: main area |
| `L` | Next buffer |
| `H` | Previous buffer |
| `:` | Command line |
| `?` | Help |
| `q` | Close buffer / quit |
| `<esc>` | Cancel running query / clear search |

## JSON · Table · Tree · Indexes

| Keys | Action |
|------|--------|
| `<tab>` | View: JSON → Table → Tree → Indexes |
| `<shift+tab>` | Previous view |
| `r` | Refresh |
| `/` | Search page |
| `n` | Next match |
| `N` | Previous match |

## JSON · Table · Tree

| Keys | Action |
|------|--------|
| `<ctrl+f>` | Next page |
| `<ctrl+b>` | Previous page |
| `=` | Add to Query: field = this value |

## JSON

| Keys | Action |
|------|--------|
| `j ↓` | Down |
| `k ↑` | Up |
| `<ctrl+d>` | Half screen down |
| `<ctrl+u>` | Half screen up |
| `G` | Bottom |
| `J` | Next document |
| `K` | Previous document |
| `l →` | Scroll right |
| `h ←` | Scroll left |
| `0` | Scroll to line start |

## Table · Tree

| Keys | Action |
|------|--------|
| `K` | Full value + BSON type |

## Table

| Keys | Action |
|------|--------|
| `h ←` | Left |
| `j ↓` | Down |
| `k ↑` | Up |
| `l →` | Right |
| `w` | Next field |
| `b` | Previous field |
| `0` | First field |
| `$` | Last field |
| `G` | Last document of page |
| `<ctrl+d>` | Half screen down |
| `<ctrl+u>` | Half screen up |
| `⏎` | Open document in Tree |
| `s` | Sort by this field |

## Tree

| Keys | Action |
|------|--------|
| `j ↓` | Down |
| `k ↑` | Up |
| `l` | Open / step in |
| `→` | Open |
| `h` | Collapse / parent |
| `←` | Collapse |
| `⏎` | Expand/collapse |
| `G` | Bottom |
| `<ctrl+d>` | Half screen down |
| `<ctrl+u>` | Half screen up |

## Indexes

| Keys | Action |
|------|--------|
| `j ↓` | Down |
| `k ↑` | Up |
| `<ctrl+d>` | Half screen down |
| `<ctrl+u>` | Half screen up |
| `G` | Bottom |

## Sidebar

| Keys | Action |
|------|--------|
| `j ↓` | Down |
| `k ↑` | Up |
| `⏎` | Open (collection → buffer) |
| `o` | Open |
| `l →` | Expand |
| `h` | Collapse / parent |
| `←` | Collapse |
| `G` | Bottom |
| `<ctrl+d>` | Half screen down |
| `<ctrl+u>` | Half screen up |
| `x` | Disconnect (on a connection) |

## Commands

| Keys | Action |
|------|--------|
| `:q` | Close the buffer (quit when none is open) |
| `:qa` | Quit |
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
