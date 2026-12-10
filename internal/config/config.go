// Package config loads connection definitions from
// ~/.config/<AppName>/connections.yaml. Passwords never live in this file;
// they come from the OS keyring and are added to the URI at runtime.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	yaml "go.yaml.in/yaml/v3"
)

// AppName is the single place the application name lives.
const AppName = "mongodiode"

var validReadPrefs = map[string]bool{
	"primary": true, "primaryPreferred": true, "secondary": true, "secondaryPreferred": true, "nearest": true,
}

type Connection struct {
	Name           string `yaml:"name"`
	URI            string `yaml:"uri"`
	ReadPreference string `yaml:"readPreference,omitempty"`
	// Database limits the connection to one database: only its collections
	// are listed and selectable (listDatabases is not needed). Empty = all.
	Database string `yaml:"database,omitempty"`
	CAFile   string `yaml:"caFile,omitempty"`

	// MCP exposes the connection to AI agents through "<AppName> mcp"
	// (run without connection names).
	MCP bool `yaml:"mcp,omitempty"`

	// Password is never saved to the file. It is only set for a connection
	// that is being edited and not saved yet; otherwise the OS keyring is used.
	Password string `yaml:"-"`
	// NoSavedPassword makes an empty Password mean "no password" instead of
	// "the one in the keyring": an edited connection whose hosts or user
	// changed must not send its saved password to the new target.
	NoSavedPassword bool `yaml:"-"`
}

type File struct {
	Connections []Connection `yaml:"connections"`
}

func DefaultPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, AppName, "connections.yaml")
}

func Load(path string) ([]Connection, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

func Parse(data []byte) ([]Connection, error) {
	var f File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("cannot read config: %w", err)
	}
	if len(f.Connections) == 0 {
		return nil, errors.New("config has no connections")
	}
	if err := Check(f.Connections); err != nil {
		return nil, err
	}
	return f.Connections, nil
}

// Check validates the connections and fills in defaults, in place.
func Check(conns []Connection) error {
	seen := map[string]bool{}
	for i := range conns {
		c := &conns[i]
		if c.Name == "" {
			return fmt.Errorf("connection #%d has no name", i+1)
		}
		if seen[c.Name] {
			return fmt.Errorf("connection name used twice: %q", c.Name)
		}
		seen[c.Name] = true
		if !strings.HasPrefix(c.URI, "mongodb://") && !strings.HasPrefix(c.URI, "mongodb+srv://") {
			return fmt.Errorf("%q: uri must start with mongodb:// or mongodb+srv://", c.Name)
		}
		if len(c.Hosts()) == 0 || c.Hosts()[0] == "" {
			return fmt.Errorf("%q: uri has no host", c.Name)
		}
		if c.ReadPreference != "" && !validReadPrefs[c.ReadPreference] {
			return fmt.Errorf("%q: invalid readPreference %q", c.Name, c.ReadPreference)
		}
		c.CAFile = expandHome(c.CAFile)
		c.applyDefaults()
	}
	return nil
}

func (c *Connection) applyDefaults() {
	if c.ReadPreference == "" {
		c.ReadPreference = "secondaryPreferred"
	}
}

// Hosts returns the host part of the URI ("a:27017", "b:27017").
func (c Connection) Hosts() []string {
	rest := c.URI[strings.Index(c.URI, "://")+3:]
	if at := strings.LastIndex(strings.SplitN(rest, "/", 2)[0], "@"); at >= 0 {
		rest = rest[at+1:]
	}
	end := strings.IndexAny(rest, "/?")
	if end >= 0 {
		rest = rest[:end]
	}
	return strings.Split(rest, ",")
}

// IsLoopback reports whether every host is this machine.
func (c Connection) IsLoopback() bool {
	if c.IsSRV() {
		return false
	}
	for _, h := range c.Hosts() {
		host := h
		if hh, _, err := net.SplitHostPort(h); err == nil {
			host = hh
		}
		host = strings.Trim(host, "[]")
		if host == "localhost" {
			continue
		}
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return false
		}
	}
	return true
}

func (c Connection) IsSRV() bool { return strings.HasPrefix(c.URI, "mongodb+srv://") }

// TLSRequested reports whether the URI asks for TLS (srv implies TLS).
func (c Connection) TLSRequested() bool {
	if c.IsSRV() {
		return true
	}
	if i := strings.IndexByte(c.URI, '?'); i >= 0 {
		q, _ := url.ParseQuery(c.URI[i+1:])
		return q.Get("tls") == "true" || q.Get("ssl") == "true"
	}
	return false
}

// AllowInvalidHostnames reports whether the URI sets
// tlsAllowInvalidHostnames=true.
func (c Connection) AllowInvalidHostnames() bool { return c.uriOptionTrue("tlsAllowInvalidHostnames") }

// AllowInvalidCertificates reports whether the URI sets
// tlsAllowInvalidCertificates=true.
func (c Connection) AllowInvalidCertificates() bool {
	return c.uriOptionTrue("tlsAllowInvalidCertificates")
}

// Insecure reports whether the URI sets tlsInsecure=true: the server's
// certificate is not checked at all.
func (c Connection) Insecure() bool { return c.uriOptionTrue("tlsInsecure") }

// uriOptionTrue reports whether the URI sets the option to true (option
// names are case-insensitive; the last value wins).
func (c Connection) uriOptionTrue(name string) bool {
	i := strings.IndexByte(c.URI, '?')
	if i < 0 {
		return false
	}
	q, _ := url.ParseQuery(c.URI[i+1:])
	for k, v := range q {
		if strings.EqualFold(k, name) && len(v) > 0 && v[len(v)-1] == "true" {
			return true
		}
	}
	return false
}

// Redacted returns the URI with any password removed, for display.
func (c Connection) Redacted() string {
	i := strings.Index(c.URI, "://") + 3
	authority := strings.SplitN(c.URI[i:], "/", 2)[0]
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return c.URI
	}
	user := authority[:at]
	colon := strings.IndexByte(user, ':')
	if colon < 0 {
		return c.URI
	}
	return c.URI[:i] + user[:colon] + ":xxxxx" + c.URI[i+at:]
}

// HasURIPassword reports whether the URI itself holds a password, which the
// connections file then stores in plain text.
func (c Connection) HasURIPassword() bool {
	return c.Redacted() != c.URI
}

// URIPasswordWarning names the connections that keep a password in their
// URI, or returns "" when none do.
func URIPasswordWarning(conns []Connection) string {
	var names []string
	for _, c := range conns {
		if c.HasURIPassword() {
			names = append(names, c.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("the URI of %s holds a password, stored in plain text in the connections file: "+
		"remove it from the URI and save it with `%s passwd <name>`", strings.Join(names, ", "), AppName)
}

// Username returns the user in the URI, if any.
func (c Connection) Username() string {
	i := strings.Index(c.URI, "://") + 3
	authority := strings.SplitN(c.URI[i:], "/", 2)[0]
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return ""
	}
	u, _ := url.PathUnescape(strings.SplitN(authority[:at], ":", 2)[0])
	return u
}

// Save validates conns and writes them to path (creating the directory).
// Comments in an existing file are not kept. With no connections the file
// is removed: the app then starts as on first use.
func Save(path string, conns []Connection) error {
	if err := Check(conns); err != nil {
		return err
	}
	if len(conns) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := yaml.Marshal(File{Connections: conns})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[2:])
	}
	return p
}
