# AGENTS.md

Guide for AI coding agents (and humans) working on this repository.

mongodiode is a read-only terminal browser for MongoDB with a built-in MCP server (`mongodiode mcp`) that lets AI agents read the same connections. **It must never be able to change a database.** Every change is judged against that first.

## Layout

| Path | What it is |
|------|------------|
| `cmd/mongodiode` | CLI entry point: TUI, `passwd`, `mcp`, `-version` |
| `internal/readonly` | The ONLY package that uses the MongoDB driver client. Read methods only; `CheckFilter` rejects `$where`, `$function`, `$accumulator`, `$expr` in the BSON that is sent |
| `internal/filter` | Parses mongo shell syntax typed in the query bar (filter, projection, sort) |
| `internal/bsonfmt` | Formats BSON for cells, the tree and the JSON view |
| `internal/schema` | Infers fields and types from sample documents |
| `internal/mcpserver` | MCP tools: `list_connections`, `list_databases`, `list_collections`, `describe_collection`, `find`, `count` |
| `internal/ui/app` | Bubble Tea model: buffers, views (JSON / Table / Tree / Indexes), query bar, sidebar, popups |
| `internal/tuikit` | Reusable UI pieces: grid, picker, keys, textinput, style |
| `internal/config` | `~/.config/mongodiode/connections.yaml`; passwords live in the OS keyring, never in the file. `keysfile.go`: `keys.yaml`, the keys the user changed |
| `internal/testdb` | Test-only helpers: throw-away `apptest_*` databases, temporary containers, attack lists, snapshots |
| `docs/`, `mkdocs.yml` | User documentation (MkDocs Material, published to GitHub Pages by `.github/workflows/docs.yml`). `docs/keys.md` is generated from the help screen: `UPDATE_DOCS=1 go test ./internal/ui/app -run TestKeysDoc` |

## Read-only rules (do not break)

1. Only `internal/readonly` (and test-only `internal/testdb`) may import `go.mongodb.org/mongo-driver/v2/mongo`. `imports_test.go` enforces it.
2. `readonly.Client` has read methods only, and `internal/readonly` calls only allow-listed driver methods (`TestClientMethodsAreReads`, `TestReadonlyCallsAreAllowListed`). There is no `aggregate`, no free-form command; `RunCommand` only sends the allow-listed diagnostics.
3. Every filter, projection and sort passes `CheckFilter` before it is sent. Do not add a path that skips it.
4. A new way to reach the database (tool, command, feature) must be added to the attack tests: run `Env.FilterAttacks()` / `Env.NameAttacks()` through it and compare `Env.Snapshot()` before and after.

## Build and test

```sh
go build ./...
go vet ./...
go test ./...            # add -race before a PR
gofmt -l .               # must print nothing
staticcheck ./...        # honnef.co/go/tools/cmd/staticcheck
govulncheck ./...        # golang.org/x/vuln/cmd/govulncheck
```

Database tests need a local MongoDB 8.0 on `127.0.0.1:27017` without auth (they skip when it is not reachable; with `MONGODIODE_REQUIRE_DB=1`, as in CI, they fail instead):

```sh
docker run -d --name mongo -p 127.0.0.1:27017:27017 mongo:8.0
```

Replica-set and auth tests start temporary `mongo:8.0` containers with `docker` (`--pull=never`, so pull the image once) and skip without docker. Tests only touch databases named `apptest_*` and drop them afterwards. Never point tests at a non-local server.

## Conventions

- Go version and toolchain are pinned in `go.mod`; keep `go mod tidy` clean.
- Errors and UI text are short and say what to do next. No panics in non-test code.
- Keep the TUI keys vim-like and consistent with the sister project sqldiode; the help screen (`?`) is generated from `internal/ui/app/keymap.go`.
- The action names in `keys.yaml` (`actionNames` in `keymap.go`, else the action itself) are in users' files: do not rename them, and use the same name in both apps. Hints on the screen take the key from `keymap.Hint(name)`, never a fixed one.
- Update `README.md`, the pages in `docs/` and `CHANGELOG.md` with every user-visible change. Check the docs with `mkdocs build --strict`.

## Pull requests

- One topic per PR, with tests. CI (vet, race tests on Linux + MongoDB, Windows build, gofmt, staticcheck, govulncheck) must pass; the separate macOS workflow should pass too, unless GitHub cancelled it for lack of runners.
- Describe how you verified the change. If it touches `internal/readonly`, `internal/filter` or `internal/mcpserver`, say which attack tests cover it.
