# Connections

Connections live in `~/.config/mongodiode/connections.yaml` (or `$XDG_CONFIG_HOME/mongodiode/`). Without the file mongodiode connects nowhere: it opens the new-connection form, and saving the form creates the file. Use `-config <file>` to read another file.

## The file

```yaml
connections:
  - name: local
    uri: mongodb://127.0.0.1:27017
    database: shop                       # optional: only this database
  - name: prod
    uri: mongodb://reader@db1.example.com:27017,db2.example.com:27017/?replicaSet=rs0&tls=true
    readPreference: secondaryPreferred   # default
    caFile: ~/certs/ca.pem
```

| Field | Required | Meaning |
|-------|----------|---------|
| `name` | yes | Name used in the app, on the command line and by MCP. Unique. |
| `uri` | yes | A `mongodb://` or `mongodb+srv://` URI: hosts, user, `replicaSet`, `tls`, `authSource` and other options. **Without the password.** |
| `readPreference` | no | `primary`, `primaryPreferred`, `secondary`, `secondaryPreferred` (default) or `nearest`. Reading from secondaries keeps load off the primary. A `readPreference` in the `uri` wins over this field and keeps its `readPreferenceTags` and `maxStalenessSeconds`. |
| `database` | no | Limits the connection to one database: only its collections are listed (no `listDatabases` privilege needed), and through MCP no other database can be read. Empty: every database the user can see. |
| `caFile` | no | CA certificate (PEM) for TLS, e.g. for clusters with their own CA. Same as `tlsCAFile` in the URI; `caFile` wins if both are set. |
| `mcp` | no | `true`: AI agents can read this connection through `mongodiode mcp`. Default `false`. |

## TLS when the host name does not match

Through an SSH tunnel or `kubectl port-forward` you connect to `localhost`, which the server certificate does not name, so the connection is refused. Add `tlsAllowInvalidHostnames=true` to the URI: the certificate is still checked against your CA file, only the host name is not.

```yaml
  - name: docdb
    uri: mongodb://reader@localhost:27017/?tls=true&tlsCAFile=/path/to/global-bundle.pem&tlsAllowInvalidHostnames=true&directConnection=true
```

A CA file (`tlsCAFile` in the URI or `caFile`) is required: without one, any certificate from a public CA would be accepted. `tlsInsecure=true` turns off every certificate check; avoid it. The official Go driver ignores `tlsAllowInvalidHostnames`; mongodiode implements it itself. The driver also ignores `tlsAllowInvalidCertificates`, so mongodiode refuses it with an error instead of failing later with a certificate error.

## Passwords

```sh
mongodiode passwd prod     # asks for the password and saves it to the OS keyring
```

The URI then only names the user (`mongodb://reader@…`); the password is added when connecting. In the connection form the password field saves to the keyring too; leaving it empty keeps the saved one. If you change the hosts or the user in the URI, the saved password is not sent to the new target: type it again (empty means no password). The form says so. Saved passwords are stored by connection name, so two config files (`-config`) with a connection of the same name share one.

!!! warning "Password in the URI"
    A password written into the URI (`mongodb://reader:secret@…`) works, but it is stored in plain text in the connections file. mongodiode warns about it at start and on every connect. Move it to the keyring with `mongodiode passwd <name>`.

## Managing connections in the app

| Key | In the connection list (`␣c`) |
|-----|-------------------------------|
| `⏎` | Connect (or switch to it if already open) |
| `ctrl-a` | New connection |
| `ctrl-e` | Edit the selected connection |
| `ctrl-x` | Disconnect the selected connection |
| `ctrl-r` | Delete the selected connection: press it twice. Its saved password is removed from the keyring too. |

In the form, `⏎` on the *Database* field connects with the values typed so far and lists the databases to choose from. `ctrl-t` connects with the values typed so far without saving and shows the server version or the error. Saving rewrites the file (comments are not kept) and reconnects.

## Several connections at once

Every open connection is a root of the sidebar tree, with its databases and collections under it. The collection finder (`␣␣`) searches the open connections, the active one first. `x` on a connection in the sidebar, or `ctrl-x` in the list, disconnects it and closes only its tabs.

## Status badges

The title bar shows the topology (standalone, replica set member, mongos) and how the connection is protected: `TLS ✓` when the certificate was checked, a yellow `TLS (unverified)` for a remote server with `tlsInsecure=true` (encrypted, but anyone in between could have answered). It warns about risky setups: no TLS to a remote server (`⚠ no TLS`), a server without authentication (`⚠ RW (no auth)`), or a user with write privileges (`⚠ RW user`). The app stays read-only either way; the badge tells you that the protection comes from mongodiode, not from the server.
