package nav

type Action int

const (
	ActionNone Action = iota
	ActionUp
	ActionDown
	ActionLeft
	ActionRight
	ActionEnter
	ActionTab
	ActionQuit
	ActionStack
	ActionFilter
	ActionFuzzyFind
	ActionSearchContent
	ActionRefresh
	ActionClear
	ActionSort
	ActionTogglePreview
	ActionToggleDotfiles
	ActionGoto
	ActionKeyList
	ActionCopy
	ActionPaste
	ActionDelete
	ActionMark
	ActionAdd
	ActionAddDir
	ActionRename
	ActionJump
	ActionOpenTrash
	ActionPageUp
	ActionPageDown
	ActionHome
	ActionEnd
	ActionHomeDir
	ActionMarkAll
	ActionInvertMarks
	ActionClearMarks
	ActionExtendMarkUp
	ActionExtendMarkDown
	ActionPreviewScrollUp
	ActionPreviewScrollDown
	ActionOpenEditor
	ActionChangePermissions
	ActionProperties
	ActionBookmarks
	ActionHistoryBack
	ActionHistoryForward
	ActionMounts
	ActionExtract
)

// Section groups actions for the key-list overlay.
type Section string

const (
	SectionNavigation Section = "navigation"
	SectionJump       Section = "jump"
	SectionFileOps    Section = "file_ops"
	SectionPaneView   Section = "pane_view"
	SectionSystem     Section = "system"
)

type ActionRow struct {
	Keys    string
	Desc    string
	Section Section
}

type Keybind struct {
	Key     string
	Action  Action
	Desc    string
	Section Section
}

// Keybinds is the single source of truth for dispatch (Lookup) and
// documentation (the key-list overlay).
var Keybinds = []Keybind{
	// Navigation (direct keys)
	{"up", ActionUp, "move up", SectionNavigation},
	{"down", ActionDown, "move down", SectionNavigation},
	{"left", ActionLeft, "parent directory", SectionNavigation},
	{"right", ActionRight, "enter directory", SectionNavigation},
	{"enter", ActionEnter, "enter dir / open file", SectionNavigation},
	{"tab", ActionTab, "switch pane", SectionNavigation},
	{"pgup", ActionPageUp, "page up", SectionNavigation},
	{"pgdown", ActionPageDown, "page down", SectionNavigation},
	{"home", ActionHome, "first entry", SectionNavigation},
	{"end", ActionEnd, "last entry", SectionNavigation},
	{"shift+home", ActionHomeDir, "home folder", SectionNavigation},

	// Jump (Space + letter)
	{"space", ActionJump, "jump to file by first letter", SectionJump},

	// File Operations (Shift + key)
	{"shift+c", ActionCopy, "copy (yank)", SectionFileOps},
	{"shift+v", ActionPaste, "paste into this pane", SectionFileOps},
	{"shift+d", ActionDelete, "delete", SectionFileOps},
	{"shift+m", ActionMark, "mark / unmark", SectionFileOps},
	{"ctrl+a", ActionMarkAll, "mark all visible entries", SectionFileOps},
	{"alt+i", ActionInvertMarks, "invert marks on visible entries", SectionFileOps},
	{"alt+c", ActionClearMarks, "clear marks on visible entries", SectionFileOps},
	{"shift+up", ActionExtendMarkUp, "extend marks up (marks each row entered; moving back does not unmark)", SectionFileOps},
	{"shift+down", ActionExtendMarkDown, "extend marks down (marks each row entered; moving back does not unmark)", SectionFileOps},
	{"shift+a", ActionAdd, "add file", SectionFileOps},
	{"shift+n", ActionAddDir, "add directory", SectionFileOps},
	{"shift+r", ActionRename, "rename", SectionFileOps},
	{"shift+t", ActionOpenTrash, "open the trash", SectionFileOps},
	{"alt+x", ActionExtract, "extract archive", SectionFileOps},

	// Pane / View (Shift + key)
	{"shift+s", ActionStack, "stack / unstack panes", SectionPaneView},
	{"shift+o", ActionSort, "cycle sort order", SectionPaneView},
	{"shift+i", ActionTogglePreview, "toggle preview", SectionPaneView},
	{"alt+h", ActionToggleDotfiles, "toggle hidden files", SectionPaneView},
	{"shift+p", ActionFuzzyFind, "fuzzy find (type to search, arrows or ctrl+j/k move, enter jumps)", SectionPaneView},
	{"shift+f", ActionFilter, "filter pane", SectionPaneView},
	{"alt+f", ActionSearchContent, "search content", SectionPaneView},
	{"shift+g", ActionGoto, "goto path", SectionPaneView},
	{"shift+e", ActionRefresh, "refresh pane", SectionPaneView},
	{"shift+k", ActionKeyList, "key list overlay", SectionPaneView},
	{"alt+up", ActionPreviewScrollUp, "scroll preview up", SectionPaneView},
	{"alt+down", ActionPreviewScrollDown, "scroll preview down", SectionPaneView},

	// System
	{"alt+left", ActionHistoryBack, "history back", SectionSystem},
	{"alt+right", ActionHistoryForward, "history forward", SectionSystem},
	{"alt+b", ActionBookmarks, "open bookmarks", SectionSystem},
	{"alt+u", ActionMounts, "mounts", SectionSystem},
	{"alt+e", ActionOpenEditor, "open in editor", SectionSystem},
	{"alt+m", ActionChangePermissions, "change permissions", SectionSystem},
	{"alt+enter", ActionProperties, "show properties", SectionSystem},
	{"q", ActionQuit, "quit", SectionSystem},
	{"shift+q", ActionQuit, "quit", SectionSystem},
	{"esc", ActionClear, "cancel / clear / back", SectionSystem},
}

func KeyRows() []ActionRow {
	var rows []ActionRow
	index := map[Action]int{}
	for _, kb := range Keybinds {
		// Skip lowercase 'q' for display: it is the same key as shift+q, and
		// the shift+ form is the canonical one shown in the key list.
		if kb.Key == "q" {
			continue
		}
		// Display space as "space+key" for the jump action
		key := kb.Key
		if key == "space" {
			key = "space+key"
		}
		if i, ok := index[kb.Action]; ok {
			rows[i].Keys = rows[i].Keys + "/" + key
			continue
		}
		rows = append(rows, ActionRow{Keys: key, Desc: kb.Desc, Section: kb.Section})
		index[kb.Action] = len(rows) - 1
	}
	return rows
}

func Lookup(key string) Action {
	for _, kb := range Keybinds {
		if kb.Key == key {
			return kb.Action
		}
	}
	return ActionNone
}
