//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"

	"lsw/internal/app"
	"lsw/internal/config"
	"lsw/internal/spell"
	"lsw/internal/uia"
	"lsw/internal/w32"
	"lsw/internal/xlog"
)

const (
	singleInstanceName = `Local\LayoutSwitcher.SingleInstance`
	messageBoxTitle    = "Layout Switcher"
)

func main() {
	dir, err := config.Dir()
	if err != nil {
		dir = filepath.Dir(w32.ExePath())
	}
	_ = os.MkdirAll(dir, 0o700)
	xlog.Open(filepath.Join(dir, "lsw.log"))

	mutex, first := w32.SingleInstance(singleInstanceName)
	if !first {
		w32.MessageBox("Уже запущен, значок в трее.", messageBoxTitle)
		return
	}
	defer w32.CloseHandle(mutex)

	var warnings []string
	settings, err := config.Load(config.Path(dir))
	if err != nil {
		xlog.Print("ERROR: config: ", err)
		if errors.Is(err, config.ErrBadLines) {
			warnings = append(warnings, "Ошибка в config.ini, неверные строки пропущены")
		} else {
			warnings = append(warnings, "Не открылся config.ini, настройки по умолчанию")
		}
	}

	spellChecker, err := spell.Start()
	if err != nil {
		xlog.Print("WARN: spell checker: ", err)
	}

	automation, err := uia.Start()
	if err != nil {
		xlog.Print("WARN: UI Automation: ", err)
		warnings = append(warnings, "UI Automation недоступен, автоисправление выключено. Двойной Shift только переключает раскладку")
	}

	err = app.Run(app.Deps{
		Dir:      dir,
		Config:   settings,
		Spell:    spellChecker,
		UIA:      automation,
		Warnings: warnings,
	})
	if err != nil {
		xlog.Print("FATAL: ", err)
		w32.MessageBox("Не удалось запустить: "+err.Error(), messageBoxTitle)
	}
}
