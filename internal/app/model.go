package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/bjornramberg/omakaiju/internal/config"
	"github.com/bjornramberg/omakaiju/internal/fs"
	"github.com/bjornramberg/omakaiju/internal/icons"
	"github.com/bjornramberg/omakaiju/internal/ui"

	tea "charm.land/bubbletea/v2"
)

type Model struct {
	cfg    config.Config
	theme  config.Theme
	width  int
	height int

	activePane int
	// panesStacked toggles the file panes between side by side and stacked.
	// It lives for the session only and resets on launch.
	panesStacked bool
	// leftSort/rightSort hold the per-pane sort cycle:
	// name -> size↓ -> size↑ -> date↓ -> kind -> name. Zero value is
	// SortByName (default).
	leftSort    fs.SortMode
	rightSort   fs.SortMode
	leftPath    string
	leftFiles   []fs.Entry
	leftCursor  int
	rightPath   string
	rightFiles  []fs.Entry
	rightCursor int
	// leftScroll/rightScroll hold the index of the first row each pane draws.
	// The listing window is model state, not a function of the cursor, so a
	// pane scrolled to the middle of a long list stays there when a click moves
	// the cursor to a row inside it.
	leftScroll  int
	rightScroll int
	// leftTruncated/rightTruncated report that the pane's listing on screen
	// stopped at the read cap (see fs.ReadDirCapped) and the directory holds
	// more entries than are shown. They belong to the listing, so a failed
	// load leaves the previous listing's flag standing with it.
	leftTruncated  bool
	rightTruncated bool
	// leftPending/rightPending hold the path of a listing the pane is still
	// waiting for. The pane's path and listing are committed together when
	// that listing arrives, so a failed load leaves both as they were.
	// Navigation uses the pending path meanwhile, which keeps "enter, then
	// leave" heading for the parent of the directory just entered.
	leftPending  string
	rightPending string
	// leftBack/leftForward and rightBack/rightForward are the per-pane
	// directory history stacks: directories left behind, and directories a
	// back step can return to. They live for the session only and each is
	// capped at historyLimit entries, dropping the oldest.
	leftBack     []string
	leftForward  []string
	rightBack    []string
	rightForward []string
	// historyDir records what kind of load is in flight for a pane (see the
	// historyDir* constants). A normal load records the directory it replaces
	// when its listing commits; a back or forward load moves the stacks
	// instead, so history navigation never records itself again.
	historyDir [2]int
	// loadErr reports a directory-listing failure. It is deliberately
	// separate from opErr: a pane reload must never erase the outcome of a
	// file operation, and an operation must not erase a listing error. It
	// stands until a listing loads successfully, not until the next keypress,
	// so a failure the user has not read yet does not vanish.
	loadErr error
	// themeErr reports a theme file the app refused to read (see
	// config.ErrThemeRefused): what is at the palette path is not a regular
	// file under the size cap. Unlike loadErr it is not cleared by a listing
	// or a keypress — the refusal stands until a readable palette replaces
	// it — because falling back to the default palette in silence is how a
	// FIFO at the theme path hides forever.
	themeErr error
	// opErr reports the last file-operation failure. It survives the pane
	// reloads an operation triggers and unrelated keypresses; it is cleared
	// when a new operation starts or a later result succeeds.
	opErr error

	clipboard     Clipboard
	clipboardOn   bool
	confirmDelete bool
	// deleteTargets are the entries the delete prompt will act on: the entry
	// under the cursor, or every marked entry in the listing when the cursor
	// entry is one of the marked. The entries carry their own IsDir, so the
	// permanent-delete question can say what the operation will remove.
	deleteTargets []fs.Entry
	// confirmPermanentDelete is the second delete step. The first key opens
	// it, and only a further confirmation deletes anything permanently.
	confirmPermanentDelete bool
	permanentTargets       []fs.Entry
	// confirmPaste holds a paste at the point where a destination name is
	// already taken, so the user chooses overwrite, skip, or keep both.
	confirmPaste bool
	pastePlan    *pastePlan
	// confirmExtract holds an extraction at the point where files already
	// exist at the destination. Only an affirmative answer overwrites; Enter
	// and Esc dismiss it without touching the destination.
	confirmExtract bool
	extractPlan    *extractPlan
	// confirmEmptyTrash holds the quit prompt open while the user decides
	// whether the home trash should be emptied on the way out.
	confirmEmptyTrash bool
	// quitPending marks a quit request whose trash check or trash empty is
	// running in a command. A second quit press while one is in flight must
	// not start another check racing it.
	quitPending bool

	// trashActive pins the trash overlay open. It is modal like the fuzzy
	// finder and key list: the keys it claims never reach the panes.
	trashActive bool
	// trashLoading marks the window while the home trash listing is being
	// read in a command, so the overlay says it is loading instead of
	// looking empty.
	trashLoading bool
	// trashEntries are the rows the overlay lists: the home trash entries
	// first, then each per-filesystem trash grouped under its root, plus one
	// error row for a collection that could not be listed.
	trashEntries []trashRow
	trashCursor  int
	// trashRoot is the home trash directory the current listing came from.
	trashRoot string
	// trashOtherRoots is how many per-filesystem trashes the listing found,
	// so the empty confirmation can name the scope it will empty.
	trashOtherRoots int
	// trashGen identifies the current listing run. A listing that lands
	// after the overlay closed or after a newer reload is stale and dropped.
	trashGen int
	// trashConfirmEmpty arms the second step of emptying the trashes from
	// the overlay: the first Shift+E opens the question, the second confirms
	// it, and Enter/Esc cancels.
	trashConfirmEmpty bool

	// propertiesActive pins the properties overlay open; it is modal like
	// the other overlays and closes on esc, enter or q. properties holds the
	// snapshot gathered when the overlay opened, so the panel keeps showing
	// what was inspected rather than re-statting on every frame.
	propertiesActive bool
	properties       fs.PropertyInfo

	// bookmarksActive pins the bookmarks overlay open; it is modal like the
	// other overlays. bookmarks holds this session's bookmarks, copied from
	// config.Bookmarks and changed by the overlay's add and delete keys
	// without touching the config. homeBookmarkHidden records that the
	// derived home entry was deleted for this session.
	bookmarksActive    bool
	bookmarks          []config.Bookmark
	bookmarksCursor    int
	homeBookmarkHidden bool

	// mountsActive pins the mounts overlay open; it is modal like the other
	// overlays. mounts holds the mount table read when the overlay opened,
	// mountsConfirm holds a mountpoint armed for unmounting, and mountsGen
	// drops a listing that lands after the overlay closed or reloaded.
	mountsActive  bool
	mountsLoading bool
	mounts        []fs.Mount
	mountsCursor  int
	mountsGen     int
	mountsConfirm string

	opResult string

	// marked accumulates entries selected with m for a bulk move to the other
	// pane. Keyed by absolute path so it survives directory changes.
	marked map[string]fs.Entry

	// copier drives an in-flight copy so long copies can report progress and be
	// cancelled. Small copies skip this and use the blocking path.
	copier    *fs.Copier
	copyFiles int
	// copyClipboard is the paste selection a large copy consumed. If the copy
	// fails, the selection is re-armed so the paste can be retried.
	copyClipboard *Clipboard
	// copyMarks holds the marked entries a move consumed. A failed entry is
	// put back so the user can fix the cause and try again.
	copyMarks map[string]fs.Entry
	// copySkipped counts the entries a transfer never attempted, such as ones
	// that had already vanished or a paste the user chose to skip because the
	// destination name was taken. They are reported with the result.
	copySkipped int
	// copyReplaced counts the paste destinations that already existed and
	// were replaced with the user's consent, so the result says what was lost.
	copyReplaced int
	// copySource names where the paste selection that started the transfer in
	// flight came from ("marks" or "clipboard"), so the outcome of a stepped
	// copy or move still says so when it finishes or stops.
	copySource string
	// copyGen identifies the current copy. It changes whenever a copy
	// starts or ends, so a message from a copy that has been cancelled is
	// recognised as stale and dropped.
	copyGen int

	// leftRestore/rightRestore hold the name the cursor should land on when a
	// pane's listing loads: the directory we came from after going up a level,
	// and the entry a copy, move, or paste just put there. Without them both
	// operations end with the pane scrolled back to the top.
	leftRestore  string
	rightRestore string

	themeWatcher *fs.Watcher
	// dirWatcher notices changes to the directories the panes are showing, so
	// a file created, removed or renamed by another program appears in the
	// listing without the user leaving and re-entering the directory.
	// leftWatched/rightWatched remember what each pane has added to it, so a
	// directory both panes show is only registered once.
	dirWatcher    *fs.Watcher
	leftWatched   string
	rightWatched  string
	previewPath   string
	previewHidden bool

	// debugActive toggles the hidden debug pane. It lives for the session only.
	debugActive bool
	// debugStats is the last runtime sample. It is written by the tick handler
	// (and once when the pane opens), never by the render path, so nothing is
	// sampled while the pane is closed.
	debugStats ui.DebugStats
	// startedAt anchors the debug pane's uptime.
	startedAt time.Time

	// previewContent is the gathered preview for previewPath. It is built
	// in the background so the render path never waits for the disk.
	previewContent ui.Content
	// previewCachePath is the file previewContent belongs to.
	previewCachePath string
	// previewCacheStamp identifies the version of that file previewContent
	// was read from. Together with the path it is the preview's identity.
	previewCacheStamp string
	// previewStamp identifies the version of the file whose content is on
	// screen (or cached). The stamp is read from the file inside the preview
	// load's goroutine, never on the event loop, and moves with an accepted
	// result; "" means no cached stamp is known yet.
	previewStamp string
	// previewVersion identifies the preview being asked for. It moves on
	// whenever that preview changes — another file, another version of the
	// file, another palette — and a load result carries the version it was
	// started for. A result whose version is no longer current was produced
	// for a screen that is gone and must not be drawn. The render cache uses
	// it too, to tell a changed preview from an unchanged one.
	previewVersion int
	// previewPending is the load currently in flight, if any. There is at
	// most one, and it only answers the current previewVersion; anything
	// else is a load the user has already moved on from.
	previewPending previewRequest
	// previewLoading marks the window between asking for a preview and
	// it arriving.
	previewLoading bool
	// previewDirty records that updatePreview was called again while a load
	// for the same preview was in flight. The running load's stamp was read
	// before that call, so it may be stale; the receipt runs one more check
	// instead of trusting it.
	previewDirty bool
	// previewCancel stops the preview load in flight. A new preview load
	// cancels this one so work for a file the cursor has left stops in its
	// reader instead of finishing for a screen that is gone.
	previewCancel context.CancelFunc
	// previewRender remembers the last drawn preview so an unchanged one
	// is not redrawn on every frame.
	previewRender *previewRenderCache
	// previewScroll is the first line offset of the text preview on screen.
	// It is reset to the top when the previewed path or the palette changes,
	// and clamped to the largest offset that still shows a full page when
	// the content shrinks or the panel resizes.
	previewScroll int

	fuzzyActive   bool
	fuzzyInput    string
	fuzzyResults  []string
	fuzzyCursor   int
	fuzzyAllFiles []string
	// fuzzyLoading marks the window between pressing ctrl+f and the walk
	// finishing. A large root takes seconds, and without this the panel would
	// show the previous search's results in the meantime.
	fuzzyLoading bool
	// fuzzyRoot is the directory the live walk belongs to.
	fuzzyRoot string
	// fuzzyGen identifies the current filter run. It changes on every
	// query, so a slow run that finishes after a faster one is dropped
	// instead of overwriting the newer results.
	fuzzyGen int
	// fuzzyCancel stops the walk in flight. Closing the finder, or starting
	// another walk, cancels the old one so a large tree stops being walked.
	fuzzyCancel context.CancelFunc
	// fuzzyTruncated reports that the walk stopped at its limit, so the
	// results cover only part of the tree.
	fuzzyTruncated bool
	// fuzzySpinner is the current animation frame.
	fuzzySpinner int

	// searchActive pins the content search overlay open; it is modal like the
	// fuzzy finder. searchInput holds the query, searchResults the matching
	// paths relative to searchRoot, and searchCursor the selected row.
	searchActive bool
	searchInput  string
	// searchResults are replaced when a search lands; searchDone switches the
	// overlay from the query input to the results view, even when the list is
	// empty ("no matches"). searchRunning marks the walk and reads in flight.
	searchResults []fs.ContentMatch
	searchCursor  int
	searchRunning bool
	searchDone    bool
	// searchRoot is the directory the current search walked, so a result path
	// can be joined back to the file it names.
	searchRoot  string
	searchStats fs.SearchStats
	// searchHint is the transient line under the input or results, such as
	// "type a query" or "cancelled".
	searchHint string
	// searchGen identifies the current search run. A result from a cancelled,
	// closed or superseded run carries an older generation and is dropped.
	searchGen int
	// searchCancel stops the walk and its reads in flight, the same way
	// previewCancel and fuzzyCancel stop theirs.
	searchCancel context.CancelFunc

	// splashStep counts the version-splash frames drawn since startup; the
	// bar renders the corresponding mix level until the splash fades out.
	splashStep int

	// keyListActive pins the key overlay up; every key press feeds its
	// search or moves its cursor (see handleKeyListKeys).
	keyListActive bool
	// keyListQuery is the live search over both the key and description
	// columns; keyListCursor indexes the filtered rows.
	keyListQuery  string
	keyListCursor int

	// jumpActive marks that Space was pressed and we're waiting for a letter
	// to jump to the first file starting with that letter.
	jumpActive bool

	// fuzzySpinning records whether the animation loop is running. It only
	// starts once the user types, so a walk that finishes immediately does not
	// flash a spinner for results nobody has had time to see.
	fuzzySpinning bool

	leftFilter  string
	rightFilter string

	// hideDotfiles hides entries whose names start with "." in both panes.
	// It starts from config.HideDotfiles and alt+h toggles it for the session;
	// like the sort mode it is view-only state and allowed while a pane loads.
	hideDotfiles bool

	mode         inputMode
	inputBuf     string
	renameTarget string
	// chmodTargets are the entries the permissions prompt will change, taken
	// when the prompt opens so the marked-set rule is settled once.
	chmodTargets []fs.Entry
	// symlinkTarget is the path of the entry the Create symlink prompt will
	// point the new link at; the new link is created beside it.
	symlinkTarget string
	// extractTarget is the archive path the extract destination prompt will
	// extract, taken when the prompt opens.
	extractTarget string

	// crash holds the session's panic history. It is a pointer because Model
	// is copied by value on every update, and a crash recorded during a
	// render must be visible to the next render.
	crash *crashState
	// crashErr is the one-line summary of the most recent crash, shown in
	// the bottom bar. There is no dismiss key: a recovered bug is worth
	// keeping in view, so it stands until the session ends.
	crashErr error

	// updateHook and viewHook inject a fault into the update and render
	// paths. They exist so the panic recovery can be exercised without
	// waiting for a real bug to trip it; both are nil in production.
	//
	// updateAfterHook runs once the message handler has finished and before
	// its result is returned. It lets a test panic after a handler has made
	// a change, which is the case the crash recovery has to discard.
	updateHook      func()
	updateAfterHook func()
	viewHook        func()

	// startup measures the time from the process starting to the first frame
	// reaching the terminal. It is nil when nothing is measuring, which is
	// every test and every build that is not the real program.
	startup *StartupTracker

	// lastClick remembers where the last click landed and when, so a second
	// click on the same thing soon after can be recognized as a double-click.
	lastClick   clickTarget
	lastClickAt time.Time

	// drag is the entry being dragged between the panes, if any. It is a
	// pointer because "nothing is being dragged" has to be a state of its
	// own: the zero value of a drag is an ordinary drag of the zero entry, so
	// a struct value could not say "no drag" without a second flag.
	//
	// The gesture it describes is a press that is still moving: without it
	// the app cannot tell a drag from a click that happened to end over the
	// other pane.
	drag *dragState

	// menu is the context menu open on the screen, if any. It is a pointer
	// for the same reason the drag is: the zero value of the menu is a real
	// menu about row zero, so a struct value could not say "no menu" without
	// a second flag.
	menu *contextMenu
}

// clickTarget is what a click landed on: a row of a pane's listing, the
// pane's ".." row, or the pane's chrome. Two clicks on the same target, close
// enough together, are one double-click.
type clickTarget struct {
	pane   int
	row    int
	parent bool
}

// Option configures a model at construction.
type Option func(*Model)

// WithStartup attaches a startup tracker to the model, so the debug pane can
// show how long the app took to reach the screen.
func WithStartup(tracker *StartupTracker) Option {
	return func(m *Model) {
		m.startup = tracker
	}
}

// WithStartDir starts the active pane in dir instead of the working directory.
// The other pane keeps the working directory so the two can still be compared.
// An empty dir leaves the default in place. The path is made absolute when it
// can be, so the pane and the exit-directory output name the same directory
// whichever way the user spelled the argument.
func WithStartDir(dir string) Option {
	return func(m *Model) {
		if dir == "" {
			return
		}
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		m.setPath(m.activePane, dir)
	}
}

func NewModel(cfg config.Config, opts ...Option) Model {
	// The icons package is a leaf, so the app tells it once at startup
	// whether to draw the Nerd Font glyphs. The config default is to draw
	// them; OMAKAIJU_NO_ICONS turns them off for a terminal without the font.
	icons.SetEnabled(!cfg.NoIcons)

	theme, themeErr := config.LoadTheme(cfg.ThemePath)
	if themeErr != nil {
		theme = config.DefaultTheme()
	}

	cwd, err := os.Getwd()
	if err != nil {
		cwd = "/"
	}

	m := Model{
		cfg:           cfg,
		theme:         theme,
		leftPath:      cwd,
		rightPath:     cwd,
		leftCursor:    0,
		rightCursor:   0,
		hideDotfiles:  cfg.HideDotfiles,
		bookmarks:     append([]config.Bookmark(nil), cfg.Bookmarks...),
		crash:         &crashState{},
		previewRender: &previewRenderCache{},
		startedAt:     time.Now(),
	}
	if errors.Is(themeErr, config.ErrThemeRefused) {
		// A missing or unparseable palette falls back quietly, as it always
		// has; a refused one (a FIFO, a device, an over-cap file) is reported
		// and stands until a readable palette replaces it.
		m.themeErr = themeErr
	}

	// The watcher belongs to the model so it can be closed on quit and so the
	// waiting command has something to block on. Creating it here rather than in
	// a goroutine also means the model actually holds it; assigning from inside a
	// command only mutates that command's copy.
	if watcher, err := fs.NewWatcher(); err == nil {
		dirs := cfg.ThemeWatchDirs
		if len(dirs) == 0 {
			dirs = []string{filepath.Dir(cfg.ThemePath)}
		}
		for _, dir := range dirs {
			_ = watcher.Watch(dir)
		}
		m.themeWatcher = watcher
	}

	for _, opt := range opts {
		if opt != nil {
			opt(&m)
		}
	}

	// The pane watcher is separate from the theme watcher: the theme wait
	// consumes every event it sees, and a directory event reaching it would
	// make a palette reload out of something that never touched the palette.
	if watcher, err := fs.NewWatcher(); err == nil {
		m.dirWatcher = watcher
		m.followPaneWatch(0, m.leftPath)
		m.followPaneWatch(1, m.rightPath)
	}

	return m
}

// ActiveDir returns the directory the active pane is showing. It is the path
// main prints after a normal quit when OMAKAIJU_PRINT_DIR_ON_EXIT asks for it.
func (m Model) ActiveDir() string {
	return m.rawPath(m.activePane)
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		loadDirCmd(0, m.leftPath),
		loadDirCmd(1, m.rightPath),
		m.waitThemeCmd(),
		m.waitDirCmd(),
		splashTickCmd(),
		resetAnyMotionCmd(),
	)
}

// resetAnyMotionCmd turns off the terminal's "report all motion" mode.
//
// The mouse modes are separate switches in the terminal, and one that reports
// every movement is not turned off by asking for the mode that reports
// movement only while a button is down. A program that asked for it earlier
// and did not put the terminal back leaves it on, and then every movement of
// the pointer across the terminal arrives here as an event: the app redraws on
// each one, and the mouse feels stuck. Asking for the mode we want is not
// enough; the other one has to be put back explicitly.
func resetAnyMotionCmd() tea.Cmd {
	return tea.Raw("\x1b[?1003l")
}
