# Install

mongodiode is a single binary. It runs on macOS, Linux and Windows (amd64 and arm64).

## Prebuilt binary

Download the archive for your platform from the [releases page](https://github.com/theduman/mongodiode/releases), unpack it and put `mongodiode` on your `PATH`:

```sh
tar xzf mongodiode_1.0.0_darwin_arm64.tar.gz
mv mongodiode /usr/local/bin/
mongodiode -version
```

Each release has a `checksums.txt` to verify the download.

## Homebrew

```sh
brew install theduman/tap/mongodiode
```

`brew upgrade` installs new releases. The binaries are not signed by Apple, so the install clears macOS's quarantine flag on `mongodiode`; otherwise macOS refuses to open it.

## From source

Needs Go 1.26 or newer. The patched Go toolchain pinned in `go.mod` is downloaded automatically.

```sh
go install github.com/theduman/mongodiode/cmd/mongodiode@latest
```

or from a clone:

```sh
git clone https://github.com/theduman/mongodiode && cd mongodiode
go build -o ~/go/bin/mongodiode ./cmd/mongodiode
```

## Where passwords are kept

Passwords are never written to the connections file. They go to the OS keyring:

| Platform | Keyring |
|----------|---------|
| macOS | Keychain |
| Linux | Secret Service (GNOME Keyring, KWallet) |
| Windows | Credential Manager |

On a Linux machine without a Secret Service (servers, containers, WSL), connections without a password still work; a password cannot be saved there.

## Requirements

- MongoDB: tested with 8.0, on standalone servers and replica sets. Older versions supported by the official Go driver, sharded clusters (mongos) and `mongodb+srv://` URIs should work but are not covered by tests.
- A terminal with 256 colors or true color and mouse support (iTerm2, Ghostty, WezTerm, Kitty, Windows Terminal, GNOME Terminal …).
