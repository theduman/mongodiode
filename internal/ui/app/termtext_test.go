package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/config"
	"github.com/theduman/mongodiode/internal/readonly"
)

// evil is database text that tries to steer the terminal: a hyperlink, a
// color, a screen clear, a clipboard write, a bell, a C1 CSI and DEL.
const evil = "\x1b]8;;https://evil.example\x07LINK\x1b]8;;\x07\x1b[31mRED\x1b[2J\x1b]52;c;aGk=\x07\x07\u009b1m\x7f"

// evilSource returns evil in every piece of text the database controls.
type evilSource struct{ fakeSource }

func (evilSource) ServerInfo() readonly.Info {
	return readonly.Info{Version: "8.0.0" + evil, Topology: "standalone" + evil, ReadPref: "primary" + evil}
}
func (evilSource) Databases(context.Context) ([]readonly.DBInfo, error) {
	return []readonly.DBInfo{{Name: "db" + evil}}, nil
}
func (evilSource) Collections(context.Context, string) ([]readonly.CollInfo, error) {
	return []readonly.CollInfo{{Name: "c" + evil}}, nil
}
func (evilSource) Indexes(context.Context, string, string) ([]readonly.IndexInfo, error) {
	ttl := int64(60)
	opts, _ := bson.Marshal(bson.D{{Key: "o" + evil, Value: evil}, {Key: "partialFilterExpression", Value: bson.D{{Key: "p" + evil, Value: evil}}}})
	elems, _ := bson.Raw(opts).Elements()
	return []readonly.IndexInfo{{Name: "i" + evil, Keys: []readonly.IndexKey{{Field: "f" + evil, Dir: "1" + evil}}, TTL: &ttl, Options: elems}}, nil
}
func evilDocs() []bson.Raw {
	d, _ := bson.Marshal(bson.D{{Key: "_id", Value: 1}, {Key: "k" + evil, Value: "v" + evil + "\nsecond line\tend"},
		{Key: "sub", Value: bson.D{{Key: "n" + evil, Value: evil}}}})
	return []bson.Raw{d}
}
func (evilSource) Find(context.Context, string, string, readonly.FindQuery) ([]bson.Raw, error) {
	return evilDocs(), nil
}
func (evilSource) Sample(context.Context, string, string, int) ([]bson.Raw, error) {
	return evilDocs(), nil
}
func (evilSource) Estimated(context.Context, string, string) (int64, error) { return 1, nil }
func (evilSource) Count(context.Context, string, string, bson.D) (int64, error) {
	return 0, errors.New("count failed: " + evil)
}

// checkScreen fails when the rendered screen holds anything but text, \n
// and SGR, or the evil color (SGR is allowed, but not from the database).
func checkScreen(t *testing.T, where, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if s[i] != 0x1b {
			continue
		}
		j := i + 2
		for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == ';' || s[j] == ':') {
			j++
		}
		if i+1 >= len(s) || s[i+1] != '[' || j >= len(s) || s[j] != 'm' {
			t.Errorf("%s: escape sequence other than SGR at %d: %q", where, i, s[i:min(i+20, len(s))])
			return
		}
	}
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != 0x1b) || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			t.Errorf("%s: control character %U on screen", where, r)
			return
		}
	}
	if strings.Contains(s, "\x1b[31mRED") {
		t.Errorf("%s: the database's color reached the screen", where)
	}
}

func TestDatabaseTextCannotSteerTheTerminal(t *testing.T) {
	src := &evilSource{}
	h := &harness{t: t, now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), store: &fakeStore{passwords: map[string]string{}}}
	h.m = New(Options{
		Conns:       []config.Connection{{Name: "fake", URI: "mongodb://db.example.com:27017", ReadPreference: "secondaryPreferred"}},
		InitialConn: "fake",
		Connect:     func(context.Context, config.Connection) (Source, error) { return src, nil },
		Store:       h.store,
		Clipboard:   func(s string) error { h.clip = s; return nil },
		Now:         func() time.Time { return h.now },
	})
	spinTick = func() tea.Cmd { return nil }
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	h.run(h.m.Init())
	h.keys("enter", "j", "enter") // expand the connection and the database in the sidebar
	checkScreen(t, "sidebar and title", h.m.render())

	h.run(h.m.openColl("fake", "db"+evil, "c"+evil, false, ""))
	b := h.m.curBuf()
	for _, v := range []viewMode{viewJSON, viewTable, viewTree, viewIndexes} {
		b.View = v
		checkScreen(t, fmt.Sprintf("view %d", v), h.m.render())
		h.keys("l", "K")
		checkScreen(t, fmt.Sprintf("value info in view %d", v), h.m.render())
		h.keys("esc")
	}
	h.keys("g", "s")
	checkScreen(t, "schema", h.m.render())
	h.keys("esc", "g", "i")
	checkScreen(t, "indexes", h.m.render())
	h.m.openIndexesFor("fake", "db"+evil, "c"+evil)
	checkScreen(t, "indexes popup", h.m.render())
	h.keys("esc")

	h.run(h.m.countExact(b))
	checkScreen(t, "error message", h.m.render())
}

// tlsSource is a fake connection with a given URI and TLS state.
type tlsSource struct {
	fakeSource
	conn config.Connection
	tls  bool
}

func (s *tlsSource) Conn() config.Connection { return s.conn }
func (s *tlsSource) ServerInfo() readonly.Info {
	return readonly.Info{Version: "8.0.0", Topology: "standalone", TLS: s.tls}
}

// The title bar tells a checked certificate from an unchecked one.
func TestTLSBadge(t *testing.T) {
	for _, tc := range []struct {
		uri  string
		tls  bool
		want string
	}{
		{"mongodb://db.example.com/?tls=true", true, "TLS ✓"},
		{"mongodb://db.example.com/?tls=true&tlsAllowInvalidHostnames=true", true, "TLS ✓"}, // chain still checked
		{"mongodb://db.example.com/?tls=true&tlsInsecure=true", true, "TLS (unverified)"},
		{"mongodb://127.0.0.1/?tls=true&tlsInsecure=true", true, "TLS"},
		{"mongodb://db.example.com", false, "⚠ no TLS"},
		{"mongodb://127.0.0.1", false, ""},
	} {
		c := config.Connection{Name: "fake", URI: tc.uri, ReadPreference: "primary"}
		src := &tlsSource{conn: c, tls: tc.tls}
		h := &harness{t: t, now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), store: &fakeStore{passwords: map[string]string{}}}
		h.m = New(Options{
			Conns: []config.Connection{c}, InitialConn: "fake",
			Connect: func(context.Context, config.Connection) (Source, error) { return src, nil },
			Store:   h.store, Now: func() time.Time { return h.now },
		})
		spinTick = func() tea.Cmd { return nil } // the test clock stands still
		h.send(tea.WindowSizeMsg{Width: 140, Height: 30})
		h.run(h.m.Init())
		title := strings.Split(h.screen(), "\n")[0]
		// the badges sit between the topology and the server version
		got := title[strings.Index(title, "standalone")+len("standalone") : strings.Index(title, "MongoDB 8.0.0")]
		if got = strings.TrimSpace(got); got != tc.want {
			t.Errorf("%s: badge %q, want %q (title %q)", tc.uri, got, tc.want, title)
		}
	}
}

// hangSource never answers the list of tables or collections.
type hangSource struct{ fakeSource }

func (hangSource) Collections(ctx context.Context, _ string) ([]readonly.CollInfo, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// A server that stops answering ends the list load with an error, not a
// sidebar that says "loading" forever.
func TestMetadataLoadHasDeadline(t *testing.T) {
	old := metaTimeout
	metaTimeout = 50 * time.Millisecond
	t.Cleanup(func() { metaTimeout = old })
	h := &harness{t: t, now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), store: &fakeStore{passwords: map[string]string{}}}
	h.m = New(Options{
		Conns: []config.Connection{config.Connection{Name: "fake", URI: "mongodb://127.0.0.1:27017", ReadPreference: "primary", Database: "shop"}}, InitialConn: "fake",
		Connect: func(context.Context, config.Connection) (Source, error) { return &hangSource{}, nil },
		Store:   h.store, Now: func() time.Time { return h.now },
	})
	spinTick = func() tea.Cmd { return nil }
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	h.run(h.m.Init())
	if !strings.Contains(h.m.msg, "cannot list collections") || !strings.Contains(h.m.msg, "deadline") {
		t.Errorf("message: %q", h.m.msg)
	}
}
