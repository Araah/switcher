//go:build windows

package app

import (
	"math"
	"slices"
	"strings"
	"time"

	"lsw/internal/config"
	"lsw/internal/detect"
	"lsw/internal/layout"
	"lsw/internal/w32"
	"lsw/internal/xlog"
)

const (
	hotkeyPasswordCheck   = 150 * time.Millisecond
	hotkeyBudget          = 220 * time.Millisecond
	selectionCheckBudget  = time.Second
	copyPollInterval      = 15 * time.Millisecond
	maxSelectionLength    = 5000
	knownWordBonus        = 10
	noModelScore          = -6
	foreignLettersPenalty = 10
)

var consoleClasses = []string{
	"ConsoleWindowClass",
	"CASCADIA_HOSTING_WINDOW_CLASS",
	"mintty",
	"VirtualConsoleClass",
	"PuTTY",
}

// Ctrl+C тут либо не копирует, либо шлёт SIGINT в терминал
// TODO: остальные терминалы не проверял, добавлены по названию
var appsWithoutCopy = []string{
	"code.exe", "cursor.exe", "windsurf.exe", "windowsterminal.exe",
	"idea64.exe", "goland64.exe", "pycharm64.exe", "webstorm64.exe", "rider64.exe",
	"clion64.exe", "phpstorm64.exe", "rustrover64.exe", "datagrip64.exe", "studio64.exe",
	"wezterm-gui.exe", "alacritty.exe", "kitty.exe", "tabby.exe", "hyper.exe", "mobaxterm.exe",
	"conemu64.exe", "termius.exe", "securecrt.exe", "xshell.exe",
	"mstsc.exe", "vmconnect.exe", "vmware.exe", "virtualboxvm.exe",
}

func isConsole(window uintptr) bool {
	return slices.Contains(consoleClasses, w32.ClassName(window))
}

func (a *App) onHotkey() {
	started := time.Now()
	if a.fixing.Load() || a.convertingSelection.Load() {
		return
	}
	foreground := w32.GetForegroundWindow()
	if a.excluded(foreground) {
		return
	}
	if foreground != a.wordWindow {
		a.resetWord()
	}
	if a.passwordField {
		return
	}
	notPassword := a.recheckNotPassword(hotkeyPasswordCheck)
	if a.passwordField {
		return
	}
	_, focus := w32.FocusWindow()
	if a.deps.UIA == nil || !notPassword || isConsole(foreground) {
		a.resetWord()
		a.switchLayout(focus, a.layoutByHKL(a.currentLayout(foreground)))
		return
	}
	if len(a.word) > 0 {
		a.convertWord(started.Add(hotkeyBudget))
		return
	}

	a.convertingSelection.Store(true)
	go a.convertSelection(foreground, focus, a.layoutByHKL(a.currentLayout(foreground)))
}

func (a *App) switchLayout(focus uintptr, source *layout.Layout) {
	if source == nil {
		return
	}
	if next := a.nextLayout(source, nil); next != nil {
		w32.RequestLayout(focus, next.HKL)
	}
}

func (a *App) convertWord(deadline time.Time) {
	source := a.layoutByHKL(a.wordLayout)
	if source == nil || len(a.layouts) < 2 {
		return
	}

	var target *layout.Layout
	switch {
	case a.autoFixedFrom != 0:
		target = a.layoutByHKL(a.autoFixedFrom)
		a.addException(layout.Render(a.word, target))
	case a.manualCycles == 0:
		target = a.bestTarget(source, deadline)
	}
	if target == nil {
		target = a.nextLayout(source, a.word)
	}
	if target == nil || target.HKL == source.HKL {
		return
	}

	a.pendingFix = &fix{
		backspaces:    len([]rune(layout.Render(a.word, source) + a.trailing)),
		text:          layout.Render(a.word, target) + a.trailing,
		targetLayout:  target.HKL,
		trailingAfter: a.trailing,
	}
	a.manualCycles++
	a.fixing.Store(true)
	a.applyFix()
}

func (a *App) addException(text string) {
	word := strings.ToLower(detect.Core(text))
	if word == "" {
		return
	}
	a.reloadExceptions()
	a.exceptions[word] = true
	if err := config.SaveExceptions(a.exceptionsPath, a.exceptions); err != nil {
		xlog.Print("ERROR: save exceptions: ", err)
	}
	xlog.Print("undo auto: word added to exceptions (", len(a.exceptions), " total)")
	a.tray.Notify("Добавлено в исключения", word+" больше не исправляется само", false)
}

func (a *App) bestTarget(source *layout.Layout, deadline time.Time) *layout.Layout {
	typed := detect.Core(layout.Render(a.word, source))
	detector, _ := a.detectorUntil(deadline)
	var best *layout.Layout
	bestScore := math.Inf(-1)
	for _, candidate := range a.layouts {
		text := layout.Render(a.word, candidate)
		if candidate.HKL == source.HKL || detect.Core(text) == typed {
			continue
		}
		if score := wordScore(detector, candidate.Lang, text); score > bestScore {
			best, bestScore = candidate, score
		}
	}
	return best
}

func wordScore(detector *detect.Detector, lang, text string) float64 {
	verdict := detector.Judge(lang, text)
	score := verdict.Score
	if !verdict.HasModel {
		score = noModelScore
	}
	if verdict.Known {
		score += knownWordBonus
	}
	if verdict.Alien || verdict.Bad {
		score -= foreignLettersPenalty
	}
	return score
}

func (a *App) nextLayout(source *layout.Layout, word []layout.Key) *layout.Layout {
	position := slices.IndexFunc(a.layouts, func(candidate *layout.Layout) bool {
		return candidate.HKL == source.HKL
	})
	typed := layout.Render(word, source)
	for step := 1; step <= len(a.layouts); step++ {
		candidate := a.layouts[(position+step)%len(a.layouts)]
		if candidate.HKL == source.HKL {
			continue
		}
		if len(word) == 0 || layout.Render(word, candidate) != typed {
			return candidate
		}
	}
	return nil
}

func (a *App) convertSelection(foreground, focus uintptr, source *layout.Layout) {
	defer a.convertingSelection.Store(false)
	if source == nil {
		return
	}
	a.switchLayout(focus, source)
	if slices.Contains(appsWithoutCopy, w32.ProcessName(w32.WindowPID(foreground))) {
		return
	}

	saved, err := w32.SaveClipboard(a.window)
	if err != nil {
		return
	}
	restore := func() {
		if err := w32.RestoreClipboard(a.window, saved); err != nil {
			xlog.Print("WARN: clipboard restore: ", err)
		}
	}

	selected := a.copySelection()
	from, target, retyped := a.retypeSelection(selected, source)
	if target == nil || retyped == selected {
		restore()
		return
	}

	xlog.Print("selection: ", from.Tag, "->", target.Tag, ", ", len([]rune(selected)), " chars")
	_ = w32.SendText(retyped)
	w32.RequestLayout(focus, target.HKL)
	time.Sleep(150 * time.Millisecond)
	restore()
}

func (a *App) copySelection() string {
	w32.ClearClipboard(a.window)
	sequence := w32.ClipboardSequence()
	w32.WaitModifiersReleased(500 * time.Millisecond)
	_ = w32.SendCtrl('C')

	for range 25 {
		time.Sleep(copyPollInterval)
		if w32.ClipboardSequence() == sequence {
			continue
		}
		// sequence меняется уже на EmptyClipboard, текст кладут позже
		if text := w32.ClipboardText(a.window); text != "" {
			return text
		}
	}
	return ""
}

func selectionUsable(text string) bool {
	if strings.TrimSpace(text) == "" || len([]rune(text)) > maxSelectionLength {
		return false
	}
	wholeLine := strings.HasSuffix(text, "\n") && strings.Count(text, "\n") == 1
	return !wholeLine
}

func (a *App) retypeSelection(text string, current *layout.Layout) (from, to *layout.Layout, retyped string) {
	if !selectionUsable(text) {
		return nil, nil, text
	}

	bestCoverage := -1
	for _, candidate := range a.layouts {
		coverage := candidate.Coverage(text)
		if coverage > bestCoverage || (coverage == bestCoverage && candidate.HKL == current.HKL) {
			from, bestCoverage = candidate, coverage
		}
	}
	if from == nil {
		return nil, nil, text
	}

	detector, _ := a.detectorUntil(time.Now().Add(selectionCheckBudget))
	bestScore := math.Inf(-1)
	for _, candidate := range a.layouts {
		if candidate.HKL == from.HKL {
			continue
		}
		converted := candidate.Retype(text, from)
		if converted == text {
			continue
		}
		if score := averageWordScore(detector, candidate.Lang, converted); score > bestScore {
			to, retyped, bestScore = candidate, converted, score
		}
	}
	return from, to, retyped
}

func averageWordScore(detector *detect.Detector, lang, text string) float64 {
	words := detect.Words(text)
	if len(words) == 0 {
		return 0
	}
	var total float64
	for _, word := range words {
		total += wordScore(detector, lang, word)
	}
	return total / float64(len(words))
}
