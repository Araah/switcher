//go:build windows

package layout

import (
	"sync"
	"unicode"

	"lsw/internal/w32"
)

const (
	firstPrintableScan = 0x02
	lastPrintableScan  = 0x39
	isoExtraKeyScan    = 0x56
	abntSlashKeyScan   = 0x73
	langIDMask         = 0xFFFF
)

func printableScans() []uint16 {
	var scans []uint16
	for scan := uint16(firstPrintableScan); scan <= lastPrintableScan; scan++ {
		scans = append(scans, scan)
	}
	return append(scans, isoExtraKeyScan, abntSlashKeyScan)
}

type Layout struct {
	HKL  uintptr
	Lang string
	Tag  string
	Name string

	mutex   sync.Mutex
	cache   map[Key]keyText
	reverse map[rune]Key
}

type keyText struct {
	text string
	dead bool
}

func New(hkl uintptr) *Layout {
	langID := uint16(hkl & langIDMask)
	tag := w32.LocaleName(langID)
	return &Layout{
		HKL:   hkl,
		Lang:  Lang(langID, tag),
		Tag:   tag,
		Name:  w32.LocaleLanguageName(langID),
		cache: map[Key]keyText{},
	}
}

func (l *Layout) Key(key Key) (string, bool) {
	if key.Scan != 0 {
		if vk := w32.VKFromScan(uint32(key.Scan), l.HKL); vk != 0 {
			key.VK = uint16(vk)
		}
	}
	cacheKey := Key{VK: key.VK, Shift: key.Shift, Caps: key.Caps, AltGr: key.AltGr}

	l.mutex.Lock()
	cached, found := l.cache[cacheKey]
	l.mutex.Unlock()
	if found {
		return cached.text, cached.dead
	}

	text, dead := w32.KeyText(uint32(key.VK), l.HKL, key.Shift, key.Caps, key.AltGr)
	if len(text) == 1 && text[0] < ' ' {
		text = ""
	}

	l.mutex.Lock()
	l.cache[cacheKey] = keyText{text, dead}
	l.mutex.Unlock()
	return text, dead
}

func (l *Layout) Script() string {
	text, _ := l.Key(Key{VK: 'Q'})
	for _, char := range text {
		switch {
		case unicode.In(char, unicode.Latin):
			return "latin"
		case unicode.In(char, unicode.Cyrillic):
			return "cyrillic"
		}
	}
	return "other:" + l.Lang
}

func (l *Layout) Reverse(char rune) (Key, bool) {
	l.mutex.Lock()
	reverse := l.reverse
	l.mutex.Unlock()

	if reverse == nil {
		reverse = l.buildReverse()
		l.mutex.Lock()
		l.reverse = reverse
		l.mutex.Unlock()
	}

	key, ok := reverse[char]
	return key, ok
}

func (l *Layout) buildReverse() map[rune]Key {
	reverse := map[rune]Key{}
	modifiers := []Key{{}, {Shift: true}, {AltGr: true}, {AltGr: true, Shift: true}}

	scans := printableScans()
	for _, modifier := range modifiers {
		for _, scan := range scans {
			vk := uint16(w32.VKFromScan(uint32(scan), l.HKL))
			if vk == 0 {
				continue
			}
			key := Key{VK: vk, Scan: scan, Shift: modifier.Shift, AltGr: modifier.AltGr}
			text, dead := l.Key(key)
			runes := []rune(text)
			if dead || len(runes) != 1 {
				continue
			}
			if _, taken := reverse[runes[0]]; !taken {
				reverse[runes[0]] = key
			}
		}
	}
	return reverse
}

func (l *Layout) Coverage(text string) int {
	typeable := 0
	for _, char := range text {
		if _, ok := l.Reverse(char); ok {
			typeable++
		}
	}
	return typeable
}

func (l *Layout) Retype(text string, from *Layout) string {
	result := make([]rune, 0, len(text))
	for _, char := range text {
		result = append(result, l.retypeChar(char, from))
	}
	return string(result)
}

func (l *Layout) retypeChar(char rune, from *Layout) rune {
	switch char {
	case ' ', '\n', '\r', '\t':
		return char
	}
	key, ok := from.Reverse(char)
	if !ok {
		return char
	}
	text, dead := l.Key(key)
	runes := []rune(text)
	if dead || len(runes) != 1 {
		return char
	}
	return runes[0]
}
