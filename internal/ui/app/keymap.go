package app

import "github.com/theduman/mongodiode/internal/tuikit/keys"

const (
	ctxTable   = "table"
	ctxTree    = "tree"
	ctxJSON    = "json"
	ctxIndexes = "indexes"
	ctxSidebar = "sidebar"
)

func defaultKeymap() *keys.Map {
	b := keys.B
	var bs []keys.Binding
	add := func(x ...keys.Binding) { bs = append(bs, x...) }
	// every view that shows documents
	main := func(seq, action, desc string) {
		add(b(seq, action, desc, ctxTable), b(seq, action, desc, ctxTree), b(seq, action, desc, ctxJSON))
	}
	// those and the Indexes view
	views := func(seq, action, desc string) {
		main(seq, action, desc)
		add(b(seq, action, desc, ctxIndexes))
	}

	// global
	add(
		b("space space", "picker.colls", "Find collection", ""),
		b("space b", "picker.buffers", "Buffer list (␣bN: buffer N)", ""),
		b("space c", "picker.conns", "Choose connection", ""),
		b("space e", "sidebar.toggle", "Toggle sidebar", ""),
		b("space x", "buf.close", "Close buffer", ""),
		b("space f", "bar.query", "Edit Query (filter)", ""),
		b("space p", "bar.proj", "Edit Projection", ""),
		b("space s", "bar.sort", "Edit Sort", ""),
		b("space F", "query.clear", "Clear Query", ""),
		b("space P", "proj.clear", "Clear Projection", ""),
		b("space S", "sort.clear", "Clear Sort", ""),
		b("space r", "colls.reload", "Reload collection list", ""),
		b("ctrl+w h", "focus.sidebar", "Focus: sidebar", ""),
		b("ctrl+w l", "focus.main", "Focus: main area", ""),
		b("ctrl+w w", "focus.toggle", "Switch focus", ""),
		b("ctrl+h", "focus.sidebar", "Focus: sidebar", ""),
		b("ctrl+l", "focus.main", "Focus: main area", ""),
		b("g t", "buf.next", "Next buffer (Ngt: buffer N)", ""),
		b("g T", "buf.prev", "Previous buffer", ""),
		b("L", "buf.next", "Next buffer", ""),
		b("H", "buf.prev", "Previous buffer", ""),
		b(":", "cmdline", "Command line", ""),
		b("?", "help", "Help", ""),
		b("q", "quit", "Close buffer / quit", ""),
		b("esc", "esc", "Cancel running query / clear search", ""),
	)

	// shared by the views
	views("tab", "view.next", "View: JSON → Table → Tree → Indexes")
	views("shift+tab", "view.prev", "Previous view")
	main("ctrl+f", "page.next", "Next page")
	main("ctrl+b", "page.prev", "Previous page")
	main("g <", "page.first", "First page")
	main("g >", "page.last", "Last page")
	views("g s", "schema", "Schema panel")
	views("g i", "indexes", "Indexes view")
	main("y y", "yank.doc", "Copy document (shell format)")
	views("r", "refresh", "Refresh")
	main("g C", "count.exact", "Exact count (with filter)")

	// table
	add(
		b("h", "move.left", "Left", ctxTable), b("j", "move.down", "Down", ctxTable),
		b("k", "move.up", "Up", ctxTable), b("l", "move.right", "Right", ctxTable),
		b("left", "move.left", "Left", ctxTable), b("down", "move.down", "Down", ctxTable),
		b("up", "move.up", "Up", ctxTable), b("right", "move.right", "Right", ctxTable),
		b("w", "col.next", "Next field", ctxTable), b("b", "col.prev", "Previous field", ctxTable),
		b("0", "col.first", "First field", ctxTable), b("$", "col.last", "Last field", ctxTable),
		b("g g", "row.first", "First document of page", ctxTable), b("G", "row.last", "Last document of page", ctxTable),
		b("ctrl+d", "half.down", "Half screen down", ctxTable), b("ctrl+u", "half.up", "Half screen up", ctxTable),
		b("enter", "open.tree", "Open document in Tree", ctxTable),
		b("s", "sort.quick", "Sort by this field", ctxTable),
		b("=", "filter.quick", "Add to Query: field = this value", ctxTable),
		b("g f", "follow", "Follow ObjectId", ctxTable),
		b("K", "value.info", "Full value + BSON type", ctxTable),
		b("y c", "yank.cell", "Copy value", ctxTable),
		b("/", "search", "Search page", ctxTable),
		b("n", "search.next", "Next match", ctxTable),
		b("N", "search.prev", "Previous match", ctxTable),
	)

	// tree
	add(
		b("j", "tree.down", "Down", ctxTree), b("k", "tree.up", "Up", ctxTree),
		b("down", "tree.down", "Down", ctxTree), b("up", "tree.up", "Up", ctxTree),
		b("l", "tree.open", "Open / step in", ctxTree), b("right", "tree.open", "Open", ctxTree),
		b("h", "tree.close", "Collapse / parent", ctxTree), b("left", "tree.close", "Collapse", ctxTree),
		b("enter", "tree.toggle", "Expand/collapse", ctxTree), b("z a", "tree.toggle", "Expand/collapse", ctxTree),
		b("z o", "tree.open", "Open", ctxTree), b("z c", "tree.close", "Collapse", ctxTree),
		b("z R", "tree.openall", "Expand all", ctxTree), b("z M", "tree.closeall", "Collapse all", ctxTree),
		b("g g", "tree.top", "Top", ctxTree), b("G", "tree.bottom", "Bottom", ctxTree),
		b("ctrl+d", "tree.halfdown", "Half screen down", ctxTree), b("ctrl+u", "tree.halfup", "Half screen up", ctxTree),
		b("g f", "follow", "Follow ObjectId", ctxTree),
		b("K", "value.info", "Full value + BSON type", ctxTree),
		b("y c", "yank.cell", "Copy value", ctxTree),
		b("=", "filter.quick", "Add to Query: field = this value", ctxTree),
		b("/", "search", "Search page (opens matches)", ctxTree),
		b("n", "search.next", "Next match", ctxTree),
		b("N", "search.prev", "Previous match", ctxTree),
	)

	// json
	add(
		b("j", "json.down", "Down", ctxJSON), b("k", "json.up", "Up", ctxJSON),
		b("down", "json.down", "Down", ctxJSON), b("up", "json.up", "Up", ctxJSON),
		b("ctrl+d", "json.halfdown", "Half screen down", ctxJSON), b("ctrl+u", "json.halfup", "Half screen up", ctxJSON),
		b("g g", "json.top", "Top", ctxJSON), b("G", "json.bottom", "Bottom", ctxJSON),
		b("J", "doc.next", "Next document", ctxJSON), b("K", "doc.prev", "Previous document", ctxJSON),
		b("l", "json.right", "Scroll right", ctxJSON), b("h", "json.left", "Scroll left", ctxJSON),
		b("right", "json.right", "Scroll right", ctxJSON), b("left", "json.left", "Scroll left", ctxJSON),
		b("0", "json.home", "Scroll to line start", ctxJSON),
		b("y c", "yank.cell", "Copy the value on the line", ctxJSON),
		b("=", "filter.quick", "Add to Query: field = this value", ctxJSON),
		b("g f", "follow", "Follow ObjectId", ctxJSON),
		b("/", "search", "Search page", ctxJSON),
		b("n", "search.next", "Next match", ctxJSON),
		b("N", "search.prev", "Previous match", ctxJSON),
	)

	// indexes
	add(
		b("j", "index.down", "Down", ctxIndexes), b("k", "index.up", "Up", ctxIndexes),
		b("down", "index.down", "Down", ctxIndexes), b("up", "index.up", "Up", ctxIndexes),
		b("ctrl+d", "index.halfdown", "Half screen down", ctxIndexes), b("ctrl+u", "index.halfup", "Half screen up", ctxIndexes),
		b("g g", "index.top", "Top", ctxIndexes), b("G", "index.bottom", "Bottom", ctxIndexes),
		b("/", "search", "Search", ctxIndexes),
		b("n", "search.next", "Next match", ctxIndexes),
		b("N", "search.prev", "Previous match", ctxIndexes),
	)

	// sidebar
	add(
		b("j", "side.down", "Down", ctxSidebar), b("k", "side.up", "Up", ctxSidebar),
		b("down", "side.down", "Down", ctxSidebar), b("up", "side.up", "Up", ctxSidebar),
		b("enter", "side.open", "Open (collection → buffer)", ctxSidebar), b("o", "side.open", "Open", ctxSidebar),
		b("l", "side.expand", "Expand", ctxSidebar), b("right", "side.expand", "Expand", ctxSidebar),
		b("h", "side.collapse", "Collapse / parent", ctxSidebar), b("left", "side.collapse", "Collapse", ctxSidebar),
		b("g g", "side.top", "Top", ctxSidebar), b("G", "side.bottom", "Bottom", ctxSidebar),
		b("ctrl+d", "side.halfdown", "Half screen down", ctxSidebar), b("ctrl+u", "side.halfup", "Half screen up", ctxSidebar),
		b("x", "side.disconnect", "Disconnect (on a connection)", ctxSidebar),
	)
	return keys.NewMap(bs...)
}
