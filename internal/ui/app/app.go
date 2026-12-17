// Package app is the root Bubble Tea model of the Mongo browser.
package app

import (
	"context"
	"fmt"
	"github.com/theduman/mongodiode/internal/tuikit/spin"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
	"github.com/charmbracelet/colorprofile"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/config"
	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/readonly"
	"github.com/theduman/mongodiode/internal/schema"
	"github.com/theduman/mongodiode/internal/tuikit/keys"
	"github.com/theduman/mongodiode/internal/tuikit/style"
	"github.com/theduman/mongodiode/internal/tuikit/termtext"
	"github.com/theduman/mongodiode/internal/tuikit/textinput"
)

// SampleSize is how many documents are read for schema inference.
const SampleSize = 200

// PageBytes bounds the documents of one page: a page of large documents
// stops early (the first is always kept) and the next page continues.
var PageBytes = 32 << 20 // a test lowers it

type Options struct {
	Conns       []config.Connection
	Connect     Connector
	Clipboard   func(string) error
	InitialConn string
	Notice      string
	Now         func() time.Time
	Store       ConnStore // where the connection form saves (default: the config file + OS keyring)

	Keymap      *keys.Map                 // the default keys with the user's changes
	KeyWarnings []string                  // mistakes in the keys file
	SaveKeys    func([]keys.Change) error // where changed keys are saved (nil: only kept until the app closes)
}

type mode int

const (
	modeNormal mode = iota
	modeCommand
	modeSearch
	modeBar // typing into the query bar
)

type collRef struct {
	db, name string
	view     bool
	est      int64 // -1 unknown
}

func (c collRef) full() string { return c.db + "." + c.name }

type collMeta struct {
	schema  schema.Schema
	indexes []readonly.IndexInfo
	err     error

	indexErr error
}

type Model struct {
	opts          Options
	width, height int

	sources    map[string]Source
	connecting map[string]bool
	// connGen goes up when a connection is dropped (edited, deleted or
	// disconnected): a connect still running is for the old settings
	connGen  map[string]int
	spinning bool // a spinner tick is scheduled
	active   string
	dbs      map[string][]string
	colls    map[string][]collRef
	meta     map[string]*collMeta // conn\x00db\x00coll
	metaLoad map[string]bool

	sideVisible bool
	sideW       int
	focusSide   bool
	sideCursor  int
	sideTop     int
	expanded    map[string]bool
	dragging    bool

	tabLeft int // columns of the tab strip scrolled off the left
	tabSpot tabSpot

	buffers []*Buffer
	cur     int
	nextID  int
	mru     []int

	keymap   *keys.Map
	keyState keys.State
	keySeq   int
	whichKey bool

	mode   mode
	input  textinput.Model
	search string

	// query bar editing
	editBuf int
	field   int
	drafts  [nFields]string
	comp    completion

	popup any

	msg     string
	msgErr  bool
	msgSeq  int
	quitSeq int // the message that asks for a second ctrl+c

	lastClick struct {
		at   time.Time
		x, y int
	}
}

func New(opts Options) *Model {
	if opts.Connect == nil {
		opts.Connect = MongoConnector
	}
	if opts.Clipboard == nil {
		opts.Clipboard = clipboard.WriteAll
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Keymap == nil {
		opts.Keymap = DefaultKeymap()
	}
	if opts.Store == nil {
		opts.Store = FileStore(config.DefaultPath())
	}
	return &Model{
		opts: opts, sources: map[string]Source{}, connecting: map[string]bool{}, connGen: map[string]int{},
		dbs: map[string][]string{}, colls: map[string][]collRef{},
		meta: map[string]*collMeta{}, metaLoad: map[string]bool{},
		sideVisible: true, sideW: 30, expanded: map[string]bool{},
		keymap: opts.Keymap, width: 100, height: 30,
	}
}

// ---------------------------------------------------------------- messages

type connectedMsg struct {
	name string
	gen  int // connGen when the connect started
	src  Source
	err  error
}

type collsMsg struct {
	conn  string
	src   Source // the connection they were read from
	dbs   []string
	colls []collRef
	err   error
}

type estimatesMsg struct {
	conn string
	src  Source           // the connection they were read from
	est  map[string]int64 // db.coll → count
	rest []collRef        // still to read
}

type metaMsg struct {
	conn, db, coll string
	src            Source
	meta           *collMeta
}

type loadedMsg struct {
	bufID    int
	seq      int
	move     pageMove
	docs     []bson.Raw
	cond     bson.D
	reversed bool
	cut      bool  // the page stopped at PageBytes: more documents may follow
	skip     int64 // skip paging: where the page starts; -1 = keyset paging
	total    int64 // exact count read for the last page; -1 = not read
	est      int64 // -1 = not fetched
	err      error
	elapsed  time.Duration
}

type countMsg struct {
	bufID, seq int
	n          int64
	err        error
}

type whichKeyMsg struct{ seq int }
type clearMsgMsg struct{ seq int }

// ---------------------------------------------------------------- init / connect

func (m *Model) Init() tea.Cmd {
	// The answer (tea.BackgroundColorMsg) picks the dark or light palette;
	// terminals that do not answer keep the dark one.
	cmds := []tea.Cmd{tea.RequestBackgroundColor}
	if m.opts.Notice != "" {
		cmds = append(cmds, m.setMsg(m.opts.Notice, false))
	}
	// Connect only to a connection named on the command line; otherwise the
	// user picks one, even when there is only one, or adds the first one.
	switch {
	case m.opts.InitialConn != "":
		cmds = append(cmds, m.connect(m.opts.InitialConn))
	case len(m.opts.Conns) == 0:
		m.openConnForm("") // nothing to pick yet: wait in the new-connection form
	default:
		m.openConnPicker()
	}
	return tea.Batch(cmds...)
}

func (m *Model) connByName(name string) (config.Connection, bool) {
	for _, c := range m.opts.Conns {
		if c.Name == name {
			return c, true
		}
	}
	return config.Connection{}, false
}

func (m *Model) connect(name string) tea.Cmd {
	if _, ok := m.sources[name]; ok {
		m.active = name
		m.expanded[connKey(name)] = true
		m.revealConn(name)
		return nil
	}
	c, ok := m.connByName(name)
	if !ok {
		return m.setMsg("unknown connection: "+name, true)
	}
	if m.connecting[name] {
		return nil
	}
	m.connecting[name] = true
	connect, gen := m.opts.Connect, m.connGen[name]
	return tea.Batch(m.setMsg("connecting: "+name+" ("+c.Redacted()+")…", false), func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		src, err := connect(ctx, c)
		return connectedMsg{name: name, gen: gen, src: src, err: err}
	})
}

// metaTimeout bounds a metadata load (lists, table details): a server that
// stops answering shows an error instead of loading forever.
var metaTimeout = 30 * time.Second // a test shortens it

func (m *Model) loadColls(conn string) tea.Cmd {
	src := m.sources[conn]
	if src == nil {
		return nil
	}
	c, _ := m.connByName(conn)
	scope := c.Database // a connection with a database only lists that one
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), metaTimeout)
		defer cancel()
		msg := collsMsg{conn: conn, src: src}
		if scope != "" {
			msg.dbs = []string{scope}
		} else {
			dbs, err := src.Databases(ctx)
			if err != nil {
				return collsMsg{conn: conn, src: src, err: err}
			}
			for _, d := range dbs {
				msg.dbs = append(msg.dbs, d.Name)
			}
		}
		for _, db := range msg.dbs {
			cs, err := src.Collections(ctx, db)
			if err != nil {
				if scope != "" {
					return collsMsg{conn: conn, src: src, err: err}
				}
				continue // e.g. no privilege on that database
			}
			for _, c := range cs {
				msg.colls = append(msg.colls, collRef{db: db, name: c.Name, view: c.View, est: -1})
			}
		}
		return msg
	}
}

// Estimated counts are read a few collections at a time, in parallel, and
// shown as each batch arrives: a server with hundreds of collections behind a
// slow link would otherwise show nothing for a long time, and one stuck call
// would hold back every count.
const (
	estimateWorkers = 8
	estimateBatch   = 32
)

var estimateTimeout = 5 * time.Second // per collection; a test shortens it

func (m *Model) loadEstimates(conn string, colls []collRef) tea.Cmd {
	src := m.sources[conn]
	if src == nil {
		return nil
	}
	refs := slices.DeleteFunc(slices.Clone(colls), func(c collRef) bool { return c.view })
	if len(refs) == 0 {
		return nil
	}
	batch, rest := refs[:min(estimateBatch, len(refs))], refs[min(estimateBatch, len(refs)):]
	return func() tea.Msg {
		out := map[string]int64{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		jobs := make(chan collRef)
		for range min(estimateWorkers, len(batch)) {
			wg.Go(func() {
				for c := range jobs {
					ctx, cancel := context.WithTimeout(context.Background(), estimateTimeout)
					n, err := src.Estimated(ctx, c.db, c.name)
					cancel()
					if err == nil {
						mu.Lock()
						out[c.full()] = n
						mu.Unlock()
					}
				}
			})
		}
		for _, c := range batch {
			jobs <- c
		}
		close(jobs)
		wg.Wait()
		return estimatesMsg{conn: conn, src: src, est: out, rest: rest}
	}
}

func metaKey(conn, db, coll string) string { return conn + "\x00" + db + "\x00" + coll }

func (m *Model) metaFor(b *Buffer) *collMeta { return m.meta[metaKey(b.Conn, b.DB, b.Coll)] }

func (m *Model) loadMeta(conn, db, coll string, force bool) tea.Cmd {
	k := metaKey(conn, db, coll)
	if (m.meta[k] != nil && !force) || m.metaLoad[k] {
		return nil
	}
	src := m.sources[conn]
	if src == nil {
		return nil
	}
	m.metaLoad[k] = true
	view := m.isView(conn, db, coll)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), metaTimeout)
		defer cancel()
		cm := &collMeta{}
		docs, err := src.Sample(ctx, db, coll, SampleSize)
		if err != nil {
			cm.err = err
		} else {
			cm.schema = schema.Infer(docs)
		}
		if !view { // a view has no indexes (the server refuses to list them)
			cm.indexes, cm.indexErr = src.Indexes(ctx, db, coll)
		}
		return metaMsg{conn: conn, db: db, coll: coll, src: src, meta: cm}
	}
}

func (m *Model) isView(conn, db, coll string) bool {
	return slices.ContainsFunc(m.colls[conn], func(c collRef) bool { return c.db == db && c.name == coll && c.view })
}

func (m *Model) collEstimate(conn, db, coll string) int64 {
	for _, c := range m.colls[conn] {
		if c.db == db && c.name == coll {
			return c.est
		}
	}
	return -1
}

func (m *Model) schemaTop(b *Buffer) []string {
	if cm := m.metaFor(b); cm != nil {
		return cm.schema.TopLevel()
	}
	return nil
}

// indexed reports whether field is the leading key of an index (or _id).
func (cm *collMeta) indexed(field string) bool {
	if field == "_id" {
		return true
	}
	if cm == nil {
		return false
	}
	for _, ix := range cm.indexes {
		if len(ix.Keys) > 0 && ix.Keys[0].Field == field {
			return true
		}
	}
	return false
}

func (m *Model) setMsg(s string, isErr bool) tea.Cmd {
	m.msg, m.msgErr = termtext.Line(s), isErr // errors may quote database text
	m.msgSeq++
	seq := m.msgSeq
	d := 4 * time.Second
	if isErr {
		d = 8 * time.Second
	}
	return tea.Tick(d, func(time.Time) tea.Msg { return clearMsgMsg{seq: seq} })
}

// ---------------------------------------------------------------- buffers

func (m *Model) curBuf() *Buffer {
	if m.cur < 0 || m.cur >= len(m.buffers) {
		return nil
	}
	return m.buffers[m.cur]
}

func (m *Model) bufByID(id int) (*Buffer, int) {
	for i, b := range m.buffers {
		if b.ID == id {
			return b, i
		}
	}
	return nil, -1
}

func (m *Model) touch(id int) {
	out := []int{id}
	for _, x := range m.mru {
		if x != id {
			out = append(out, x)
		}
	}
	m.mru = out
}

func (m *Model) switchTo(i int) {
	if i < 0 || i >= len(m.buffers) {
		return
	}
	m.cur = i
	b := m.buffers[i]
	m.touch(b.ID)
	m.active = b.Conn
	m.focusSide = false
}

func (m *Model) existingBuffer(conn, db, coll string) int {
	for _, id := range m.mru {
		b, i := m.bufByID(id)
		if b != nil && b.Conn == conn && b.DB == db && b.Coll == coll {
			return i
		}
	}
	return -1
}

// openColl: an already-open collection is switched to (most recent copy)
// unless forceNew is set or a query is given (ObjectId follow).
func (m *Model) openColl(conn, db, coll string, forceNew bool, query string) tea.Cmd {
	if !forceNew && query == "" {
		if i := m.existingBuffer(conn, db, coll); i >= 0 {
			m.switchTo(i)
			return nil
		}
	}
	dup := 1
	for _, b := range m.buffers {
		if b.Conn == conn && b.DB == db && b.Coll == coll && b.Dup >= dup {
			dup = b.Dup + 1
		}
	}
	m.nextID++
	b := &Buffer{ID: m.nextID, Conn: conn, DB: db, Coll: coll, Dup: dup, Limit: DefaultLimit,
		Total: m.collEstimate(conn, db, coll), Query: query, expanded: map[string]bool{}, View: viewJSON}
	m.buffers = append(m.buffers, b)
	m.switchTo(len(m.buffers) - 1)
	return tea.Batch(m.loadMeta(conn, db, coll, false), m.loadPage(b, moveFirst))
}

func (m *Model) userFilter(b *Buffer) (bson.D, error) { return filter.Parse(b.Query) }

func (m *Model) loadPage(b *Buffer, move pageMove) tea.Cmd {
	src := m.sources[b.Conn]
	if src == nil {
		b.Err = fmt.Errorf("not connected: %s", b.Conn)
		return nil
	}
	uf, err := m.userFilter(b)
	if err != nil {
		b.Err = err
		return m.setMsg("Query: "+err.Error(), true)
	}
	proj, err := filter.ParseProjection(b.Proj)
	if err != nil {
		b.Err = err
		return m.setMsg("Projection: "+err.Error(), true)
	}
	b.proj = proj
	q, cond, reversed := b.findQuery(move, uf)
	q.MaxBytes = PageBytes
	skipPaging := !b.keyset()
	end := b.Offset // a previous page ends where this one starts
	total := int64(-1)
	if b.Exact {
		total = b.Total
	}
	b.Seq++
	b.Loading, b.Err = true, nil
	seq, id, db, coll := b.Seq, b.ID, b.DB, b.Coll
	// a view has no count of its own: estimating it runs its pipeline
	wantEst := move == moveFirst && b.Query == "" && !m.isView(b.Conn, b.DB, b.Coll)
	ctx := b.newLoadCtx(move)
	return func() tea.Msg {
		start := time.Now()
		msg := loadedMsg{bufID: id, seq: seq, move: move, cond: cond, reversed: reversed, skip: -1, total: -1, est: -1}
		if skipPaging && move == moveLast {
			// the last page starts at total-limit: the reverse sort is not
			// the exact reverse when a sort field holds arrays
			if total < 0 {
				n, err := src.Count(ctx, db, coll, uf)
				if err != nil {
					msg.err = err
					return msg
				}
				total = n
			}
			msg.total = total
			q.Skip = max(total-q.Limit, q.Skip)
		}
		docs, err := src.Find(ctx, db, coll, q)
		// A previous page cut by PageBytes would leave out the documents
		// right before this page: start later until the page reaches it.
		for skipPaging && move == movePrev && err == nil && size(docs) > q.MaxBytes && q.Skip+int64(len(docs)) < end {
			q.Skip += int64(len(docs))
			q.Limit = end - q.Skip
			docs, err = src.Find(ctx, db, coll, q)
		}
		if skipPaging {
			msg.skip = q.Skip
		}
		msg.elapsed = time.Since(start)
		if err != nil {
			msg.err = err
			return msg
		}
		if reversed {
			slices.Reverse(docs)
		}
		msg.docs = docs
		msg.cut = size(docs) > q.MaxBytes
		if wantEst {
			if n, err := src.Estimated(ctx, db, coll); err == nil {
				msg.est = n
			}
		}
		return msg
	}
}

// size is the BSON size of docs.
func size(docs []bson.Raw) int {
	n := 0
	for _, d := range docs {
		n += len(d)
	}
	return n
}

// applyLoaded updates paging state; it may return a follow-up command
// (a short previous page means we reached the start: load the first page).
func (m *Model) applyLoaded(b *Buffer, msg loadedMsg) tea.Cmd {
	b.Loading = false
	if msg.err != nil {
		b.Err = msg.err
		if msg.move == moveFirst || msg.move == moveReload {
			// The query, projection or sort changed before it ran: the
			// previous documents must not stay on screen, or be copied,
			// under it. A failed next/previous page keeps them: the offset
			// only moves on success.
			b.Docs = nil
			b.buildTable(m.schemaTop(b))
			b.CurRow, b.Top, b.treeCursor, b.treeTop, b.jsonScroll, b.jsonView = 0, 0, 0, 0, 0, 0
		}
		return m.setMsg(msg.err.Error(), true)
	}
	b.Elapsed = msg.elapsed
	lim := b.limit()
	n := len(msg.docs)
	if msg.est >= 0 {
		b.Total, b.Exact = msg.est, false
	}
	if b.Query != "" && msg.move == moveFirst && !b.Exact {
		b.Total = -1
	}
	place := 0         // 0 first row, 1 last row, 2 keep
	if msg.skip >= 0 { // skip paging
		if msg.move == moveNext && n == 0 {
			b.AtEnd = true
			b.Total, b.Exact = b.Offset+int64(len(b.Docs)), true
			return m.setMsg("last page", false)
		}
		b.Offset, b.OffsetKnown = msg.skip, true
		b.AtStart, b.AtEnd = msg.skip <= int64(b.Skip), !msg.cut && (n < lim || msg.move == moveLast)
		if msg.total >= 0 {
			b.Total, b.Exact = msg.total, true
		}
		switch msg.move {
		case movePrev, moveLast:
			place = 1
		case moveReload:
			place = 2
		}
	} else {
		switch msg.move {
		case moveFirst:
			b.Offset, b.OffsetKnown, b.AtStart, b.AtEnd = int64(b.Skip), true, true, n < lim && !msg.cut
		case moveNext:
			if n == 0 {
				b.AtEnd = true
				if b.OffsetKnown {
					b.Total, b.Exact = b.Offset+int64(len(b.Docs)), true
				}
				return m.setMsg("last page", false)
			}
			b.Offset += int64(len(b.Docs))
			b.AtStart, b.AtEnd = false, n < lim && !msg.cut
		case movePrev:
			if n < lim && !msg.cut {
				return m.loadPage(b, moveFirst)
			}
			if b.OffsetKnown {
				b.Offset = max(b.Offset-int64(n), 0)
			}
			b.AtEnd, b.AtStart = false, b.OffsetKnown && b.Offset <= int64(b.Skip)
			place = 1
		case moveLast:
			b.AtEnd, b.AtStart = true, n < lim && !msg.cut
			switch {
			case b.AtStart:
				b.Offset, b.OffsetKnown = 0, true
			case b.Exact:
				b.Offset, b.OffsetKnown = b.Total-int64(n), true
			default:
				b.OffsetKnown = false
			}
			place = 1
		case moveReload:
			place = 2
		}
	}
	b.Docs = msg.docs
	b.pageCond, b.pageReversed = msg.cond, msg.reversed
	if b.AtEnd && b.OffsetKnown {
		b.Total, b.Exact = b.Offset+int64(n), true
	}
	b.buildTable(m.schemaTop(b))
	switch place {
	case 0:
		b.CurRow, b.Top, b.treeCursor, b.treeTop, b.jsonScroll, b.jsonView = 0, 0, 0, 0, 0, 0
	case 1:
		b.CurRow = max(n-1, 0)
	}
	b.CurRow = max(0, min(b.CurRow, n-1))
	b.CurCol = max(0, min(b.CurCol, len(b.Columns)-1))
	if place != 2 {
		b.expanded = map[string]bool{}
	}
	if msg.cut {
		return m.setMsg(fmt.Sprintf("large documents: this page stops at %d (over %d MB); the next page continues", n, PageBytes>>20), false)
	}
	return nil
}

func (m *Model) closeBuffer(i int) {
	if i < 0 || i >= len(m.buffers) {
		return
	}
	id := m.buffers[i].ID
	m.buffers = append(m.buffers[:i], m.buffers[i+1:]...)
	var mru []int
	for _, x := range m.mru {
		if x != id {
			mru = append(mru, x)
		}
	}
	m.mru = mru
	if len(m.buffers) == 0 {
		m.cur = 0
		return
	}
	if len(m.mru) > 0 {
		if _, j := m.bufByID(m.mru[0]); j >= 0 {
			m.cur = j
			return
		}
	}
	m.cur = min(i, len(m.buffers)-1)
}

// ---------------------------------------------------------------- update

type spinMsg struct{}

// spinTick schedules the next spinner frame. Tests replace it: their clock
// stands still.
var spinTick = func() tea.Cmd {
	return tea.Tick(spin.Interval, func(time.Time) tea.Msg { return spinMsg{} })
}

// Update handles a message, then keeps the spinner turning while something
// runs: one tick at a time, none when idle.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(spinMsg); ok {
		m.spinning = false
	}
	model, cmd := m.update(msg)
	busy := len(m.connecting) > 0
	now := m.opts.Now()
	for _, b := range m.buffers {
		switch {
		case !b.busy():
			b.busySince = time.Time{}
		case b.busySince.IsZero():
			b.busySince = now
		}
		busy = busy || b.busy()
	}
	if !busy {
		busy = m.sideLoading()
	}
	if busy && !m.spinning {
		m.spinning = true
		cmd = tea.Batch(cmd, spinTick())
	}
	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.sideW = max(16, min(m.sideW, m.width/2))
		return m, nil

	case tea.BackgroundColorMsg:
		style.SetDark(msg.IsDark())
		return m, nil

	case tea.ColorProfileMsg:
		// NO_COLOR, TERM=dumb or no terminal: backgrounds are dropped, so
		// highlights switch to reverse video and underline.
		style.SetNoColor(msg.Profile == colorprofile.ASCII || msg.Profile == colorprofile.NoTTY)
		return m, nil

	case connectedMsg:
		if msg.gen != m.connGen[msg.name] {
			// the settings changed (or it was removed) while connecting
			if msg.src != nil {
				_ = msg.src.Close()
			}
			return m, nil
		}
		delete(m.connecting, msg.name)
		if msg.err != nil {
			return m, m.setMsg(msg.name+": "+msg.err.Error(), true)
		}
		m.sources[msg.name] = msg.src
		m.active = msg.name
		m.expanded[connKey(msg.name)] = true
		m.revealConn(msg.name)
		info := msg.src.ServerInfo()
		status := m.setMsg(fmt.Sprintf("connected: %s (MongoDB %s, %s)", msg.name, info.Version, info.Topology), false)
		if c, ok := m.connByName(msg.name); ok && c.HasURIPassword() {
			status = m.setMsg(fmt.Sprintf("connected: %s — its URI holds a password, stored in plain text: "+
				"remove it and use the Password field (ctrl-e in %s) or %s passwd %s", msg.name, m.connHint(), config.AppName, msg.name), true)
		}
		return m, tea.Batch(m.loadColls(msg.name), status)

	case collsMsg:
		if m.sources[msg.conn] != msg.src {
			return m, nil // disconnected or reconnected meanwhile
		}
		if msg.err != nil {
			return m, m.setMsg("cannot list collections: "+msg.err.Error(), true)
		}
		m.dbs[msg.conn] = msg.dbs
		m.colls[msg.conn] = msg.colls
		if c, ok := m.connByName(msg.conn); ok && c.Database != "" {
			m.expanded[dbKey(msg.conn, c.Database)] = true
		}
		return m, m.loadEstimates(msg.conn, msg.colls)

	case estimatesMsg:
		if m.sources[msg.conn] != msg.src {
			return m, nil // disconnected or reconnected meanwhile
		}
		cs := m.colls[msg.conn]
		for i := range cs {
			if n, ok := msg.est[cs[i].full()]; ok {
				cs[i].est = n
			}
		}
		for _, b := range m.buffers {
			if b.Conn == msg.conn && b.Total < 0 && b.Query == "" {
				if n, ok := msg.est[b.FullName()]; ok {
					b.Total = n
				}
			}
		}
		return m, m.loadEstimates(msg.conn, msg.rest)

	case metaMsg:
		if m.sources[msg.conn] != msg.src {
			return m, nil // disconnected or reconnected meanwhile
		}
		k := metaKey(msg.conn, msg.db, msg.coll)
		delete(m.metaLoad, k)
		m.meta[k] = msg.meta
		if msg.meta.err != nil {
			return m, m.setMsg("cannot sample schema: "+msg.meta.err.Error(), true)
		}
		for _, b := range m.buffers {
			if b.Conn == msg.conn && b.DB == msg.db && b.Coll == msg.coll && len(b.Docs) > 0 {
				b.buildTable(m.schemaTop(b))
			}
		}
		return m, nil

	case loadedMsg:
		b, _ := m.bufByID(msg.bufID)
		if b == nil || b.Seq != msg.seq {
			return m, nil
		}
		b.loadCancel = nil
		return m, m.applyLoaded(b, msg)

	case countMsg:
		b, _ := m.bufByID(msg.bufID)
		if b == nil || b.Seq != msg.seq {
			return m, nil
		}
		b.countCancel = nil
		if msg.err != nil {
			return m, m.setMsg("count: "+msg.err.Error(), true)
		}
		b.Total, b.Exact = msg.n, true
		if !b.OffsetKnown && b.AtEnd {
			b.Offset, b.OffsetKnown = msg.n-int64(len(b.Docs)), true
		}
		return m, m.setMsg(fmt.Sprintf("%s: %d documents", b.Coll, msg.n), false)

	case formDBsMsg:
		m.formDBs(msg)
		return m, nil

	case formTestMsg:
		m.formTested(msg)
		return m, nil

	case whichKeyMsg:
		if msg.seq == m.keySeq && len(m.keyState.Pending) > 0 {
			m.whichKey = true
		}
		return m, nil

	case clearMsgMsg:
		if msg.seq == m.msgSeq {
			m.msg = ""
		}
		return m, nil

	case tea.KeyPressMsg:
		return m, m.handleKey(msg)

	case tea.PasteMsg:
		return m, m.paste(msg.Content)

	case tea.MouseMsg:
		return m, m.handleMouse(msg)
	}
	return m, nil
}
