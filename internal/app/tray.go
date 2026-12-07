//go:build windows

package app

import (
	"strings"

	"lsw/internal/layout"
	"lsw/internal/w32"
	"lsw/internal/xlog"
)

const (
	defaultBadgeColor = 0x666670

	autostartKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	autostartName = "LayoutSwitcher"
)

var badgeColors = map[string]uint32{
	"RU": 0xCC3833,
	"EN": 0x266BD9,
	"PT": 0x1A8C4D,
	"ES": 0xD98C1A,
}

const (
	menuAuto = 1001 + iota
	menuDoubleShift
	menuSameScript
	menuExceptions
	menuSettingsFolder
	menuAutostart
	menuExit
)

func (a *App) updateTray(force bool) {
	foreground := w32.GetForegroundWindow()
	hkl := a.shownLayout
	if foreground != 0 && foreground != a.window {
		hkl = a.currentLayout(foreground)
	}
	if !force && hkl == a.shownLayout && a.settings.Auto == a.shownAuto {
		return
	}
	a.shownLayout = hkl
	a.shownAuto = a.settings.Auto

	label := "??"
	tip := appTitle
	if keyboardLayout := a.layoutByHKL(hkl); keyboardLayout != nil {
		if keyboardLayout.Lang != "" {
			label = strings.ToUpper(keyboardLayout.Lang)
		}
		if keyboardLayout.Name != "" {
			tip = keyboardLayout.Name
		}
	}
	if !a.settings.Auto || a.deps.UIA == nil {
		tip += " (авто выкл.)"
	}

	color, known := badgeColors[label]
	if !known {
		color = defaultBadgeColor
	}
	a.tray.Set(label, color, tip)
}

func (a *App) showMenu() {
	menu := w32.NewMenu()
	menu.Add(menuAuto, "Автоисправление", a.settings.Auto)
	menu.Add(menuDoubleShift, "Двойной Shift", a.settings.DoubleShift)
	menu.Add(menuSameScript, "Авто между раскладками с одним алфавитом", a.settings.AutoSameScript)
	menu.Separator()
	for _, keyboardLayout := range a.layouts {
		menu.Label(a.layoutStatus(keyboardLayout))
	}
	menu.Separator()
	menu.Add(menuExceptions, "Исключения", false)
	menu.Add(menuSettingsFolder, "Папка настроек", false)
	menu.Add(menuAutostart, "Автозапуск", autostartEnabled())
	menu.Separator()
	menu.Add(menuExit, "Выход", false)

	switch menu.Show(a.window) {
	case menuAuto:
		a.settings.Auto = !a.settings.Auto
		a.saveSettings()
		a.updateTray(true)
	case menuDoubleShift:
		a.settings.DoubleShift = !a.settings.DoubleShift
		a.saveSettings()
	case menuSameScript:
		a.settings.AutoSameScript = !a.settings.AutoSameScript
		a.saveSettings()
	case menuExceptions:
		w32.ShellOpen("notepad.exe", a.exceptionsPath)
	case menuSettingsFolder:
		w32.ShellOpen("explorer.exe", a.deps.Dir)
	case menuAutostart:
		if !setAutostart(!autostartEnabled()) {
			xlog.Print("ERROR: autostart")
		}
	case menuExit:
		w32.DestroyWindow(a.window)
	}
}

func (a *App) layoutStatus(keyboardLayout *layout.Layout) string {
	name := keyboardLayout.Name
	if name == "" {
		name = keyboardLayout.Tag
	}
	hasLanguage := keyboardLayout.Lang != ""
	hasDictionary := hasLanguage && a.detector.DictTag(keyboardLayout.Lang) != ""
	hasModel := hasLanguage && a.detector.HasModel(keyboardLayout.Lang)

	switch {
	case hasDictionary && hasModel:
		return name + ": словарь и статистика"
	case hasDictionary:
		return name + ": словарь"
	case hasModel:
		return name + ": статистика"
	}
	return name + ": только вручную"
}

func autostartEnabled() bool {
	value, found := w32.RegGetString(autostartKey, autostartName)
	return found && strings.EqualFold(strings.Trim(value, `"`), w32.ExePath())
}

func setAutostart(enabled bool) bool {
	if enabled {
		return w32.RegSetString(autostartKey, autostartName, `"`+w32.ExePath()+`"`)
	}
	return w32.RegDelete(autostartKey, autostartName)
}
