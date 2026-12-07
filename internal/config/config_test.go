package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFiles(t *testing.T) {
	tests := []struct {
		name       string
		settings   string
		exceptions string
		check      func(t *testing.T, settingsPath, exceptionsPath string)
	}{
		{"bom", "\ufeffauto = false\n", "\ufeffgithub\n", func(t *testing.T, settingsPath, exceptionsPath string) {
			settings, err := Load(settingsPath)
			if err != nil || settings.Auto {
				t.Errorf("auto=%v, err=%v", settings.Auto, err)
			}
			if !LoadExceptions(exceptionsPath)["github"] {
				t.Error("first word lost")
			}
		}},
		{"line without value", "auto\n", "", func(t *testing.T, settingsPath, _ string) {
			if _, err := Load(settingsPath); err == nil {
				t.Error("line without = accepted")
			}
		}},
		{"bad value", "auto = yes\ndouble_shift_ms = 5000\n", "", func(t *testing.T, settingsPath, _ string) {
			settings, err := Load(settingsPath)
			if !errors.Is(err, ErrBadLines) {
				t.Errorf("bad values accepted silently: %v", err)
			}
			if !settings.Auto || settings.DoubleShiftMs != defaultDoubleShiftMs {
				t.Errorf("defaults changed: %+v", settings)
			}
		}},
		{"duplicate key", "auto = true\nauto = true\n", "", func(t *testing.T, settingsPath, _ string) {
			if err := Save(settingsPath, Config{DoubleShiftMs: 300}); err != nil {
				t.Fatal(err)
			}
			if settings, _ := Load(settingsPath); settings.Auto {
				t.Error("second auto line was not saved")
			}
		}},
		{"save keeps comments", "# мои настройки\nauto = true\nlegacy = 1\n", "# мои слова\ngithub\n", func(t *testing.T, settingsPath, exceptionsPath string) {
			if err := Save(settingsPath, Config{DoubleShiftMs: 300}); err != nil {
				t.Fatal(err)
			}
			saved, _ := os.ReadFile(settingsPath)
			for _, want := range []string{"# мои настройки\n", "auto = false\n", "legacy = 1\n", "double_shift_ms = 300\n"} {
				if !strings.Contains(string(saved), want) {
					t.Errorf("config.ini lost %q:\n%s", want, saved)
				}
			}
			if err := SaveExceptions(exceptionsPath, map[string]bool{"github": true, "figma": true}); err != nil {
				t.Fatal(err)
			}
			saved, _ = os.ReadFile(exceptionsPath)
			if string(saved) != "# мои слова\nfigma\ngithub\n" {
				t.Errorf("exceptions.txt: %q", saved)
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			settingsPath := filepath.Join(dir, "config.ini")
			exceptionsPath := filepath.Join(dir, "exceptions.txt")
			if err := os.WriteFile(settingsPath, []byte(test.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(exceptionsPath, []byte(test.exceptions), 0o600); err != nil {
				t.Fatal(err)
			}
			test.check(t, settingsPath, exceptionsPath)
		})
	}
}
