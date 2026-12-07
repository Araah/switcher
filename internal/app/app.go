//go:build windows

package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"lsw/internal/config"
	"lsw/internal/detect"
	"lsw/internal/layout"
	"lsw/internal/spell"
	"lsw/internal/uia"
	"lsw/internal/w32"
	"lsw/internal/xlog"
)

const (
	wmTray   = w32.WM_APP + 1
	wmFix    = w32.WM_APP + 2
	wmHotkey = w32.WM_APP + 3
	wmDicts  = w32.WM_APP + 4

	refreshTimerID       = 1
	refreshInterval      = 300
	expectedLayoutWindow = 700 * time.Millisecond

	windowClassName = "LayoutSwitcherMain"
	appTitle        = "Переключатель раскладки"
)

type Deps struct {
	Dir      string
	Config   config.Config
	Spell    *spell.Checker
	UIA      *uia.Client
	Warnings []string
}

type passwordState int

const (
	passwordUnknown passwordState = iota
	passwordNo
	passwordYes
)

type App struct {
	deps           Deps
	settings       config.Config
	settingsPath   string
	exceptionsPath string
	exceptions     map[string]bool

	window         uintptr
	taskbarCreated uint32
	tray           *w32.Tray
	keyboardHook   uintptr
	clicked        atomic.Bool

	detector     *detect.Detector
	layouts      []*layout.Layout
	layoutsByHKL map[uintptr]*layout.Layout
	openedDicts  chan map[string]string

	word          []layout.Key
	wordLayout    uintptr
	wordWindow    uintptr
	trailing      string
	autoFixedFrom uintptr
	manualCycles  int
	skipLongWord  bool

	password      passwordState
	passwordReply <-chan uia.Result
	passwordField bool

	shiftHeld    bool
	heldShiftKey uint32
	shiftDownAt  time.Time
	shiftTainted bool
	shiftPresses int
	lastShiftUp  time.Time

	fixing              atomic.Bool
	convertingSelection atomic.Bool
	queuedKeys          []layout.Key
	pendingFix          *fix
	expectedLayout      uintptr
	expectedSince       time.Time

	excludedWindows    map[uintptr]bool
	exceptionsModified time.Time
	shownLayout        uintptr
	shownAuto          bool
}

type fix struct {
	backspaces    int
	text          string
	pressEnter    bool
	shiftEnter    bool
	targetLayout  uintptr
	autoFixedFrom uintptr
	trailingAfter string
}

var current *App

func Run(deps Deps) error {
	runtime.LockOSThread()
	a := &App{
		deps:            deps,
		settings:        deps.Config,
		settingsPath:    config.Path(deps.Dir),
		exceptionsPath:  filepath.Join(deps.Dir, "exceptions.txt"),
		layoutsByHKL:    map[uintptr]*layout.Layout{},
		excludedWindows: map[uintptr]bool{},
		openedDicts:     make(chan map[string]string, 1),
	}
	a.exceptions = config.LoadExceptions(a.exceptionsPath)
	if _, err := os.Stat(a.exceptionsPath); os.IsNotExist(err) {
		_ = config.SaveExceptions(a.exceptionsPath, a.exceptions)
	}

	var dictionary detect.Dict
	if deps.Spell != nil {
		dictionary = deps.Spell
	}
	a.detector = detect.New(dictionary)
	a.detector.Exceptions = a.exceptions
	current = a

	window, err := w32.CreateWindow(windowClassName, syscall.NewCallback(windowProc))
	if err != nil {
		return errors.New("create window: " + err.Error())
	}
	a.window = window
	a.refreshLayouts()
	a.tray = w32.NewTray(window, wmTray)
	a.taskbarCreated = w32.RegisterWindowMessage("TaskbarCreated")
	a.updateTray(true)

	warnings := append([]string(nil), deps.Warnings...)
	a.keyboardHook, err = w32.SetHook(w32.WH_KEYBOARD_LL, syscall.NewCallback(keyboardProc))
	if err != nil {
		xlog.Print("ERROR: keyboard hook: ", err)
		warnings = append(warnings, "Не удалось поставить хук клавиатуры")
	}
	go watchMouse()
	w32.SetTimer(window, refreshTimerID, refreshInterval)
	if len(warnings) > 0 {
		a.tray.Notify(appTitle, strings.Join(warnings, "\n"), true)
	}
	xlog.Print("started: layouts=", a.layoutSummary())

	w32.RunLoop()

	if a.keyboardHook != 0 {
		w32.Unhook(a.keyboardHook)
	}
	a.tray.Remove()
	return nil
}

func (a *App) refreshLayouts() {
	installed := w32.KeyboardLayouts()
	unchanged := len(installed) == len(a.layouts)
	for i := 0; unchanged && i < len(installed); i++ {
		unchanged = installed[i] == a.layouts[i].HKL
	}
	if unchanged || a.fixing.Load() || a.convertingSelection.Load() {
		return
	}

	a.layouts = make([]*layout.Layout, 0, len(installed))
	for _, hkl := range installed {
		keyboardLayout := a.layoutsByHKL[hkl]
		if keyboardLayout == nil {
			keyboardLayout = layout.New(hkl)
			a.layoutsByHKL[hkl] = keyboardLayout
		}
		a.layouts = append(a.layouts, keyboardLayout)
	}
	a.resetWord()
	if a.deps.Spell != nil {
		go a.openDictionaries(slices.Clone(a.layouts))
	}
}

func (a *App) openDictionaries(layouts []*layout.Layout) {
	tags := map[string]string{}
	for _, keyboardLayout := range layouts {
		if keyboardLayout.Lang != "" {
			tags[keyboardLayout.Lang] = a.deps.Spell.OpenFor(keyboardLayout.Tag, keyboardLayout.Lang)
		}
	}
	for {
		select {
		case a.openedDicts <- tags:
			w32.PostMessage(a.window, wmDicts, 0, 0)
			return
		default:
			select {
			case <-a.openedDicts:
			default:
			}
		}
	}
}

func (a *App) applyOpenedDictionaries() {
	select {
	case tags := <-a.openedDicts:
		for lang, tag := range tags {
			a.detector.SetDictTag(lang, tag)
		}
		a.updateTray(true)
	default:
	}
}

func (a *App) layoutByHKL(hkl uintptr) *layout.Layout {
	if known := a.layoutsByHKL[hkl]; known != nil {
		return known
	}
	if hkl == 0 {
		if len(a.layouts) > 0 {
			return a.layouts[0]
		}
		return nil
	}
	created := layout.New(hkl)
	a.layoutsByHKL[hkl] = created
	return created
}

func (a *App) currentLayout(foreground uintptr) uintptr {
	if a.expectedLayout != 0 && time.Since(a.expectedSince) < expectedLayoutWindow {
		return a.expectedLayout
	}
	a.expectedLayout = 0

	_, focus := w32.FocusWindow()
	if hkl := w32.WindowLayout(focus); hkl != 0 {
		return hkl
	}
	return w32.WindowLayout(foreground)
}

func (a *App) layoutSummary() string {
	var tags []string
	for _, keyboardLayout := range a.layouts {
		tags = append(tags, keyboardLayout.Tag)
	}
	return strings.Join(tags, ",")
}

func (a *App) resetWord() {
	a.clearWord()
	a.trailing = ""
	a.autoFixedFrom = 0
	a.manualCycles = 0
	a.wordLayout = 0
	a.skipLongWord = false
}

func (a *App) forgetClick() {
	if !a.clicked.Swap(false) {
		return
	}
	a.resetWord()
	a.passwordField = false
	a.password = passwordUnknown
	a.shiftPresses = 0
}

func (a *App) saveSettings() {
	if err := config.Save(a.settingsPath, a.settings); err != nil {
		xlog.Print("ERROR: save config: ", err)
	}
}

func (a *App) reloadExceptions() {
	info, err := os.Stat(a.exceptionsPath)
	if err != nil || info.ModTime().Equal(a.exceptionsModified) {
		return
	}
	a.exceptionsModified = info.ModTime()

	clear(a.exceptions)
	for word := range config.LoadExceptions(a.exceptionsPath) {
		a.exceptions[word] = true
	}
}

func windowProc(window uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	a := current
	if a == nil {
		return w32.DefWindowProc(window, msg, wParam, lParam)
	}

	switch msg {
	case wmTray:
		switch uint32(lParam) {
		case w32.WM_RBUTTONUP, w32.WM_LBUTTONUP, w32.WM_CONTEXTMENU:
			a.showMenu()
		}
		return 0
	case wmFix:
		a.applyFix()
		return 0
	case wmHotkey:
		a.onHotkey()
		return 0
	case wmDicts:
		a.applyOpenedDictionaries()
		return 0
	case w32.WM_TIMER:
		if wParam == refreshTimerID {
			a.refreshLayouts()
			a.updateTray(false)
			a.reloadExceptions()
		}
		return 0
	case w32.WM_DESTROY:
		w32.PostQuitMessage()
		return 0
	}

	if a.taskbarCreated != 0 && msg == a.taskbarCreated {
		a.tray.Reset()
		a.updateTray(true)
		return 0
	}
	return w32.DefWindowProc(window, msg, wParam, lParam)
}

func keyboardProc(code, wParam, lParam uintptr) uintptr {
	if int32(code) >= 0 && current != nil {
		event := (*w32.KBDLLHOOKSTRUCT)(unsafe.Pointer(lParam))
		if current.onKey(uint32(wParam), event) {
			return 1
		}
	}
	return w32.CallNextHook(code, wParam, lParam)
}

// свой поток: основной бывает занят словарём до 220 мс, и курсор бы подвисал
func watchMouse() {
	runtime.LockOSThread()
	if _, err := w32.SetHook(w32.WH_MOUSE_LL, syscall.NewCallback(mouseProc)); err != nil {
		xlog.Print("WARN: mouse hook: ", err)
		return
	}
	w32.RunLoop()
}

func mouseProc(code, wParam, lParam uintptr) uintptr {
	if int32(code) >= 0 && current != nil {
		switch uint32(wParam) {
		case w32.WM_LBUTTONDOWN, w32.WM_RBUTTONDOWN, w32.WM_MBUTTONDOWN, w32.WM_XBUTTONDOWN:
			current.clicked.Store(true)
		}
	}
	return w32.CallNextHook(code, wParam, lParam)
}
