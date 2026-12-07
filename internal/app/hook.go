//go:build windows

package app

import (
	"slices"
	"strings"
	"time"

	"lsw/internal/detect"
	"lsw/internal/layout"
	"lsw/internal/spell"
	"lsw/internal/uia"
	"lsw/internal/w32"
	"lsw/internal/xlog"
)

const (
	maxWordLength      = 40
	maxShiftTapLength  = 350 * time.Millisecond
	autoFixBudget      = 220 * time.Millisecond // LowLevelHooksTimeout ~300 мс, дольше Windows снимает хук
	minTimeForRecheck  = 20 * time.Millisecond
	passwordWaitAuto   = 80 * time.Millisecond
	passwordRecheckMax = 60 * time.Millisecond
)

type budgetedDictionary struct {
	checker  *spell.Checker
	deadline time.Time
	missed   bool
}

func (d *budgetedDictionary) Known(lang, word string) (bool, bool) {
	remaining := time.Until(d.deadline)
	if remaining <= 0 {
		d.missed = true
		return false, false
	}
	known, ok := d.checker.KnownWithin(lang, word, remaining)
	if !ok {
		d.missed = true
	}
	return known, ok
}

func (a *App) detectorUntil(deadline time.Time) (*detect.Detector, *budgetedDictionary) {
	dictionary := &budgetedDictionary{checker: a.deps.Spell, deadline: deadline}
	return a.detector.Using(dictionary), dictionary
}

func isModifier(vk uint32) bool {
	switch vk {
	case w32.VK_CONTROL, w32.VK_LCONTROL, w32.VK_RCONTROL,
		w32.VK_MENU, w32.VK_LMENU, w32.VK_RMENU,
		w32.VK_LWIN, w32.VK_RWIN, w32.VK_CAPITAL:
		return true
	}
	return false
}

func (a *App) onKey(msg uint32, event *w32.KBDLLHOOKSTRUCT) bool {
	if event.Flags&w32.LLKHF_INJECTED != 0 {
		return false
	}
	a.forgetClick()
	vk := event.VkCode
	keyDown := msg == w32.WM_KEYDOWN || msg == w32.WM_SYSKEYDOWN
	keyUp := msg == w32.WM_KEYUP || msg == w32.WM_SYSKEYUP

	if vk == w32.VK_SHIFT || vk == w32.VK_LSHIFT || vk == w32.VK_RSHIFT {
		a.onShift(vk, keyDown, keyUp)
		return false
	}
	if a.fixing.Load() {
		return a.queueKey(keyDown, event)
	}
	if !keyDown {
		return false
	}

	a.shiftPresses = 0
	if a.shiftHeld {
		a.shiftTainted = true
	}
	if isModifier(vk) {
		return false
	}

	foreground := w32.GetForegroundWindow()
	if foreground != a.wordWindow {
		a.resetWord()
		a.wordWindow = foreground
		a.expectedLayout = 0
		a.passwordField = false
		a.password = passwordUnknown
	}
	if a.excluded(foreground) || w32.ShortcutHeld() {
		a.resetWord()
		return false
	}

	switch vk {
	case w32.VK_BACK:
		a.onBackspace()
		return false
	case w32.VK_SPACE:
		return a.onSpace(event)
	case w32.VK_RETURN:
		return a.onEnter()
	case w32.VK_TAB, w32.VK_ESCAPE:
		a.resetWord()
		a.passwordField = false
		a.password = passwordUnknown
		return false
	}

	a.onCharacter(a.keyFromEvent(event), foreground)
	return false
}

func (a *App) queueKey(keyDown bool, event *w32.KBDLLHOOKSTRUCT) bool {
	if !keyDown || isModifier(event.VkCode) || w32.ShortcutHeld() {
		return false
	}
	a.queuedKeys = append(a.queuedKeys, a.keyFromEvent(event))
	return true
}

func (a *App) onBackspace() {
	switch {
	case a.trailing != "":
		a.trailing = a.trailing[:len(a.trailing)-1]
	case len(a.word) > 0 && a.wordHasDeadKey():
		a.resetWord()
	case len(a.word) > 0:
		a.word = a.word[:len(a.word)-1]
		a.autoFixedFrom = 0
		if len(a.word) == 0 {
			a.resetWord()
		}
	}
}

func (a *App) onSpace(event *w32.KBDLLHOOKSTRUCT) bool {
	a.skipLongWord = false
	if len(a.word) == 0 {
		return false
	}
	if a.trailing == "" && a.lastKeyIsDead() {
		a.word = append(a.word, a.keyFromEvent(event))
		return false
	}
	if a.trailing == "" && a.settings.Auto && a.tryAutoFix(false, false) {
		return true
	}
	if len(a.trailing) < 4 {
		a.trailing += " "
	} else {
		a.resetWord()
	}
	return false
}

func (a *App) onEnter() bool {
	a.skipLongWord = false
	canFix := len(a.word) > 0 && a.trailing == "" && a.settings.Auto
	if canFix && a.tryAutoFix(true, w32.KeyDown(w32.VK_SHIFT)) {
		return true
	}
	a.resetWord()
	a.passwordField = false
	return false
}

func (a *App) onCharacter(key layout.Key, foreground uintptr) {
	if a.skipLongWord {
		return
	}
	hkl := a.currentLayout(foreground)
	keyboardLayout := a.layoutByHKL(hkl)
	if keyboardLayout == nil {
		return
	}
	if text, dead := keyboardLayout.Key(key); text == "" && !dead {
		a.resetWord()
		return
	}

	if a.trailing != "" || (len(a.word) > 0 && hkl != a.wordLayout) {
		a.resetWord()
	}
	if len(a.word) == 0 {
		a.wordLayout = hkl
		a.startPasswordCheck()
	} else {
		a.pollPasswordCheck()
	}

	switch {
	case a.password == passwordYes:
		a.clearWord()
	case len(a.word) >= maxWordLength:
		a.resetWord()
		a.skipLongWord = true // хвост длинной строки не слово, ждём пробела
	default:
		a.word = append(a.word, key)
		a.autoFixedFrom = 0 // слово дописали, двойной Shift уже не отмена
	}
}

func (a *App) keyFromEvent(event *w32.KBDLLHOOKSTRUCT) layout.Key {
	scan := uint16(event.ScanCode)
	numpad := event.VkCode >= w32.VK_NUMPAD0 && event.VkCode <= w32.VK_DIVIDE
	if numpad || event.Flags&w32.LLKHF_EXTENDED != 0 {
		scan = 0
	}
	return layout.Key{
		VK:    uint16(event.VkCode),
		Scan:  scan,
		Shift: w32.KeyDown(w32.VK_SHIFT),
		Caps:  w32.CapsLockOn(),
		AltGr: w32.KeyDown(w32.VK_RMENU),
	}
}

func (a *App) onShift(vk uint32, keyDown, keyUp bool) {
	now := time.Now()
	if keyDown {
		switch {
		case !a.shiftHeld:
			a.shiftHeld = true
			a.heldShiftKey = vk
			a.shiftDownAt = now
			a.shiftTainted = w32.ShortcutHeld()
		case vk != a.heldShiftKey:
			a.shiftTainted = true
		}
		return
	}
	if !keyUp || vk != a.heldShiftKey {
		return
	}

	a.shiftHeld = false
	tooLong := now.Sub(a.shiftDownAt) > maxShiftTapLength
	if a.shiftTainted || tooLong || !a.settings.DoubleShift {
		a.shiftPresses = 0
		return
	}

	doubleShiftWindow := time.Duration(a.settings.DoubleShiftMs) * time.Millisecond
	if a.shiftPresses == 1 && now.Sub(a.lastShiftUp) <= doubleShiftWindow && !w32.ShortcutHeld() {
		a.shiftPresses = 0
		w32.PostMessage(a.window, wmHotkey, 0, 0)
		return
	}
	a.shiftPresses = 1
	a.lastShiftUp = now
}

func (a *App) focusIsWin32Password() bool {
	_, focus := w32.FocusWindow()
	if w32.IsWin32Password(focus) {
		a.markPasswordField()
		return true
	}
	return false
}

func (a *App) startPasswordCheck() {
	a.password = passwordUnknown
	a.passwordReply = nil
	if a.passwordField {
		a.password = passwordYes
		return
	}
	if a.focusIsWin32Password() {
		return
	}
	if a.deps.UIA == nil {
		a.password = passwordNo
		return
	}
	a.passwordReply = a.deps.UIA.Ask()
}

func (a *App) pollPasswordCheck() {
	if a.password != passwordUnknown || a.passwordReply == nil {
		return
	}
	select {
	case result := <-a.passwordReply:
		a.applyPasswordResult(result)
	default:
	}
}

func (a *App) applyPasswordResult(result uia.Result) {
	a.passwordReply = nil
	switch {
	case result.OK && result.Password:
		a.markPasswordField()
	case result.OK:
		a.password = passwordNo
	default:
		a.password = passwordUnknown
	}
}

func (a *App) surelyNotPassword(timeout time.Duration) bool {
	if a.password == passwordUnknown && a.passwordReply != nil {
		a.applyPasswordResult(uia.Wait(a.passwordReply, timeout))
	}
	return a.password == passwordNo
}

func (a *App) recheckNotPassword(timeout time.Duration) bool {
	if a.focusIsWin32Password() {
		return false
	}
	if a.deps.UIA == nil {
		return true
	}
	result := uia.Wait(a.deps.UIA.Ask(), timeout)
	if result.OK && result.Password {
		a.markPasswordField()
	}
	return result.OK && !result.Password
}

func (a *App) markPasswordField() {
	a.password = passwordYes
	a.passwordField = true
	a.clearWord()
	a.trailing = ""
	a.autoFixedFrom = 0
}

func (a *App) wordHasDeadKey() bool {
	keyboardLayout := a.layoutByHKL(a.wordLayout)
	return keyboardLayout != nil && layout.HasDead(a.word, keyboardLayout)
}

func (a *App) lastKeyIsDead() bool {
	keyboardLayout := a.layoutByHKL(a.wordLayout)
	if keyboardLayout == nil || len(a.word) == 0 {
		return false
	}
	_, dead := keyboardLayout.Key(a.word[len(a.word)-1])
	return dead
}

func (a *App) clearWord() {
	clear(a.word[:cap(a.word)])
	a.word = a.word[:0]
}

type alternative struct {
	layout         *layout.Layout
	text           string
	keepsTypedTail bool
}

func (a *App) alternatives(source *layout.Layout) []alternative {
	var result []alternative
	length := len(a.word)
	for _, candidate := range a.layouts {
		sameScript := candidate.Script() == source.Script()
		if candidate.HKL == source.HKL || (sameScript && !a.settings.AutoSameScript) {
			continue
		}
		for tailLength := 0; tailLength <= detect.MaxTypedTail && tailLength < length; tailLength++ {
			tail := layout.Render(a.word[length-tailLength:], source)
			if tailLength > 0 && detect.Core(tail) != "" {
				break
			}
			option := alternative{
				layout:         candidate,
				text:           layout.Render(a.word[:length-tailLength], candidate) + tail,
				keepsTypedTail: tailLength > 0,
			}
			if !slices.Contains(result, option) {
				result = append(result, option)
			}
		}
	}
	return result
}

func (a *App) tryAutoFix(pressEnter, shiftEnter bool) bool {
	started := time.Now()
	if a.deps.UIA == nil {
		return false
	}
	if len(a.word) < 2 || a.manualCycles > 0 || a.convertingSelection.Load() || isConsole(a.wordWindow) {
		return false
	}
	if !a.surelyNotPassword(passwordWaitAuto) {
		return false
	}
	source := a.layoutByHKL(a.wordLayout)
	if source == nil {
		return false
	}

	typed := layout.Render(a.word, source)
	options := a.alternatives(source)
	candidates := make([]detect.Candidate, len(options))
	for i, option := range options {
		candidates[i] = detect.Candidate{Lang: option.layout.Lang, Text: option.text, DictOnly: option.keepsTypedTail}
	}
	detector, dictionary := a.detectorUntil(started.Add(autoFixBudget - minTimeForRecheck))
	choice := detector.Choose(detect.Candidate{Lang: source.Lang, Text: typed}, candidates)
	if dictionary.missed {
		xlog.Print("auto skipped: dictionary too slow (time ", time.Since(started), ")")
		return false
	}
	if choice.Index < 0 {
		return false
	}
	chosen := options[choice.Index]

	timeLeft := autoFixBudget - time.Since(started)
	if timeLeft < minTimeForRecheck ||
		!a.recheckNotPassword(min(timeLeft, passwordRecheckMax)) ||
		time.Since(started) > autoFixBudget {
		xlog.Print("auto skipped: ", choice.Reason, " (time ", time.Since(started), ")")
		return false
	}
	xlog.Print("auto: ", source.Tag, "->", chosen.layout.Tag, " (", choice.Reason, ", ",
		len([]rune(typed)), " letters, ", time.Since(started), ")")

	boundary := " "
	if pressEnter {
		boundary = ""
	}
	a.pendingFix = &fix{
		backspaces:    len([]rune(typed)),
		text:          chosen.text + boundary,
		pressEnter:    pressEnter,
		shiftEnter:    shiftEnter,
		targetLayout:  chosen.layout.HKL,
		autoFixedFrom: source.HKL,
		trailingAfter: boundary,
	}
	a.fixing.Store(true)
	if !w32.PostMessage(a.window, wmFix, 0, 0) {
		a.pendingFix = nil
		a.fixing.Store(false)
		return false
	}
	return true
}

func (a *App) applyFix() {
	pending := a.pendingFix
	a.pendingFix = nil
	if pending == nil {
		a.fixing.Store(false)
		return
	}

	_, focus := w32.FocusWindow()
	if err := w32.SendKey(w32.VK_BACK, pending.backspaces); err != nil {
		xlog.Print("WARN: send: ", err)
	}
	_ = w32.SendText(pending.text)
	switch {
	case pending.pressEnter && pending.shiftEnter && !w32.KeyDown(w32.VK_SHIFT):
		_ = w32.SendText("\n")
	case pending.pressEnter: // Shift ещё зажат руками, свой Shift up его бы отпустил
		_ = w32.SendKey(w32.VK_RETURN, 1)
	}
	w32.RequestLayout(focus, pending.targetLayout)
	a.expectedLayout = pending.targetLayout
	a.expectedSince = time.Now()

	if pending.pressEnter {
		a.resetWord()
	} else {
		a.wordLayout = pending.targetLayout
		a.trailing = pending.trailingAfter
		a.autoFixedFrom = pending.autoFixedFrom
	}
	a.fixing.Store(false)
	a.replayQueuedKeys()
	a.updateTray(false)
}

func (a *App) replayQueuedKeys() {
	queued := a.queuedKeys
	a.queuedKeys = nil
	for _, key := range queued {
		switch key.VK {
		case w32.VK_BACK:
			_ = w32.SendKey(w32.VK_BACK, 1)
			a.replayBackspace()
			continue
		case w32.VK_SPACE:
			_ = w32.SendText(" ")
			if len(a.word) > 0 {
				a.trailing += " "
			}
			continue
		}
		a.replayCharacter(key)
	}
}

func (a *App) replayBackspace() {
	switch {
	case a.trailing != "":
		a.trailing = a.trailing[:len(a.trailing)-1]
	case len(a.word) > 0:
		a.word = a.word[:len(a.word)-1]
		a.autoFixedFrom = 0
	}
}

func (a *App) replayCharacter(key layout.Key) {
	keyboardLayout := a.layoutByHKL(a.currentLayout(w32.GetForegroundWindow()))
	text := ""
	if keyboardLayout != nil {
		text = layout.Render([]layout.Key{key}, keyboardLayout)
	}
	if text == "" || strings.ContainsAny(text, "\r\n\t") {
		_ = w32.SendKey(key.VK, 1)
		a.resetWord()
		return
	}

	_ = w32.SendText(text)
	if a.trailing != "" {
		a.resetWord()
	}
	if len(a.word) == 0 {
		a.wordLayout = keyboardLayout.HKL
	}
	a.word = append(a.word, key)
	a.autoFixedFrom = 0
}

func (a *App) excluded(window uintptr) bool {
	if len(a.settings.ExcludeApps) == 0 {
		return false
	}
	if excluded, cached := a.excludedWindows[window]; cached {
		return excluded
	}
	if len(a.excludedWindows) > 200 {
		clear(a.excludedWindows)
	}
	processName := w32.ProcessName(w32.WindowPID(window))
	excluded := slices.Contains(a.settings.ExcludeApps, processName)
	a.excludedWindows[window] = excluded
	return excluded
}
