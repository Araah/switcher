package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	defaultDoubleShiftMs = 400
	minDoubleShiftMs     = 150
	maxDoubleShiftMs     = 1500
)

type Config struct {
	Auto           bool
	DoubleShift    bool
	DoubleShiftMs  int
	AutoSameScript bool
	ExcludeApps    []string
}

func Dir() (string, error) {
	userConfig, err := os.UserConfigDir()
	return filepath.Join(userConfig, "LayoutSwitcher"), err
}

func Path(dir string) string {
	return filepath.Join(dir, "config.ini")
}

const byteOrderMark = "\ufeff"

var ErrBadLines = errors.New("bad lines in config.ini")

func readText(path string) (string, error) {
	content, err := os.ReadFile(path)
	return strings.TrimPrefix(string(content), byteOrderMark), err
}

func writeText(path string, lines []string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func Load(path string) (Config, error) {
	settings := Config{Auto: true, DoubleShift: true, DoubleShiftMs: defaultDoubleShiftMs}
	content, err := readText(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, Save(path, settings)
	}
	if err != nil {
		return settings, err
	}

	var bad []string
	for _, line := range strings.Split(content, "\n") {
		if isComment(line) {
			continue
		}
		name, value, hasValue := strings.Cut(line, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !hasValue || !settings.set(name, value) {
			bad = append(bad, strings.TrimSpace(line))
		}
	}
	if len(bad) > 0 {
		return settings, fmt.Errorf("%w: %s", ErrBadLines, strings.Join(bad, "; "))
	}
	return settings, nil
}

func (c *Config) set(name, value string) bool {
	switch name {
	case "auto":
		return setBool(&c.Auto, value)
	case "double_shift":
		return setBool(&c.DoubleShift, value)
	case "double_shift_ms":
		ms, err := strconv.Atoi(value)
		if err != nil || ms < minDoubleShiftMs || ms > maxDoubleShiftMs {
			return false
		}
		c.DoubleShiftMs = ms
	case "auto_same_script":
		return setBool(&c.AutoSameScript, value)
	case "exclude_apps":
		c.ExcludeApps = nil
		for _, app := range strings.Split(strings.ToLower(value), ",") {
			if app = strings.TrimSpace(app); app != "" {
				c.ExcludeApps = append(c.ExcludeApps, app)
			}
		}
	default:
		return false
	}
	return true
}

func setBool(target *bool, value string) bool {
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false
	}
	*target = parsed
	return true
}

func existingLines(path string) []string {
	content, _ := readText(path)
	content = strings.TrimRight(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if content == "" {
		return nil
	}
	return strings.Split(content, "\n")
}

func isComment(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed == "" || trimmed[0] == '#' || trimmed[0] == ';'
}

func Save(path string, settings Config) error {
	names := []string{"auto", "double_shift", "double_shift_ms", "auto_same_script", "exclude_apps"}
	values := map[string]string{
		"auto":             strconv.FormatBool(settings.Auto),
		"double_shift":     strconv.FormatBool(settings.DoubleShift),
		"double_shift_ms":  strconv.Itoa(settings.DoubleShiftMs),
		"auto_same_script": strconv.FormatBool(settings.AutoSameScript),
		"exclude_apps":     strings.Join(settings.ExcludeApps, ", "),
	}

	var lines []string
	written := map[string]bool{}
	for _, line := range existingLines(path) {
		name, _, _ := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		value, known := values[name]
		if isComment(line) || !known {
			lines = append(lines, line)
			continue
		}
		lines = append(lines, name+" = "+value)
		written[name] = true
	}
	for _, name := range names {
		if !written[name] {
			lines = append(lines, name+" = "+values[name])
		}
	}
	return writeText(path, lines)
}

func LoadExceptions(path string) map[string]bool {
	exceptions := map[string]bool{}
	content, _ := readText(path)
	for _, line := range strings.Split(content, "\n") {
		word := strings.ToLower(strings.TrimSpace(line))
		if word != "" && word[0] != '#' {
			exceptions[word] = true
		}
	}
	return exceptions
}

func SaveExceptions(path string, exceptions map[string]bool) error {
	var comments []string
	for _, line := range existingLines(path) {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			comments = append(comments, line)
		}
	}
	words := make([]string, 0, len(exceptions))
	for word := range exceptions {
		words = append(words, word)
	}
	slices.Sort(words)
	return writeText(path, append(comments, words...))
}
