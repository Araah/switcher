//go:build windows

package spell

import (
	"strings"
	"sync"
	"time"
	"unsafe"

	"lsw/internal/w32"
)

var (
	clsidSpellCheckerFactory = w32.GUID{Data1: 0x7AB36653, Data2: 0x1796, Data3: 0x484B,
		Data4: [8]byte{0xBD, 0xFA, 0xE7, 0x4F, 0x1D, 0xB7, 0xC1, 0xDC}}
	iidISpellCheckerFactory = w32.GUID{Data1: 0x8E018A9D, Data2: 0x2415, Data3: 0x4677,
		Data4: [8]byte{0xBF, 0x08, 0x79, 0x4E, 0xA6, 0x1F, 0x94, 0xBB}}
)

// номера в vtable из spellcheck.h
const (
	factoryIsSupported        = 4
	factoryCreateSpellChecker = 5
	checkerCheck              = 4
	checkerSuggest            = 5
	enumNext                  = 3
)

const (
	S_OK    = 0
	S_FALSE = 1

	openTimeout  = 5 * time.Second
	checkTimeout = 80 * time.Millisecond
	maxCacheSize = 50000
)

type Checker struct {
	com      *w32.COM
	mutex    sync.Mutex
	langs    map[string]bool
	cache    map[string]bool
	checkers map[string]uintptr
}

type answer struct {
	value bool
	ok    bool
}

func Start() (*Checker, error) {
	com, err := w32.StartCOM(&clsidSpellCheckerFactory, &iidISpellCheckerFactory)
	if err != nil {
		return nil, err
	}
	return &Checker{
		com:      com,
		langs:    map[string]bool{},
		cache:    map[string]bool{},
		checkers: map[string]uintptr{},
	}, nil
}

func (c *Checker) ask(timeout time.Duration, job func(factory uintptr) answer) answer {
	reply := make(chan answer, 1)
	queued := c.com.Go(func(factory uintptr) {
		reply <- job(factory)
	})
	if !queued {
		return answer{}
	}
	select {
	case result := <-reply:
		return result
	case <-time.After(timeout):
		return answer{}
	}
}

func (c *Checker) languageChecker(factory uintptr, lang string) uintptr {
	if existing, ok := c.checkers[lang]; ok {
		return existing
	}

	tag := w32.U16(lang)
	var supported int32
	var created uintptr
	w32.VCall(factory, factoryIsSupported, uintptr(unsafe.Pointer(tag)), uintptr(unsafe.Pointer(&supported)))
	if supported != 0 {
		hr := w32.VCall(factory, factoryCreateSpellChecker, uintptr(unsafe.Pointer(tag)), uintptr(unsafe.Pointer(&created)))
		if hr < 0 {
			created = 0
		}
	}
	c.checkers[lang] = created
	return created
}

func (c *Checker) Open(lang string) bool {
	if available, cached := c.lookup(c.langs, lang); cached {
		return available
	}
	result := c.ask(openTimeout, func(factory uintptr) answer {
		return answer{value: c.languageChecker(factory, lang) != 0, ok: true}
	})
	if result.ok {
		c.remember(c.langs, lang, result.value)
	}
	return result.value
}

var fallbackTags = map[string][]string{
	"en": {"en-US"},
	"pt": {"pt-BR"},
	"es": {"es-ES"},
	"ru": {"ru-RU"},
}

func (c *Checker) OpenFor(tag, lang string) string {
	var tags []string
	if tag != "" {
		tags = append(tags, tag)
	}
	for _, candidate := range append(tags, fallbackTags[lang]...) {
		if c.Open(candidate) {
			c.Known(candidate, "warmup") // первая проверка в словаре медленная, пусть будет не на живом слове
			return candidate
		}
	}
	return ""
}

func (c *Checker) Has(lang string) bool {
	available, _ := c.lookup(c.langs, lang)
	return available
}

func (c *Checker) Known(lang, word string) (known, ok bool) {
	return c.KnownWithin(lang, word, checkTimeout)
}

func (c *Checker) KnownWithin(lang, word string, timeout time.Duration) (known, ok bool) {
	if word == "" || !c.Has(lang) {
		return false, false
	}
	cacheKey := lang + "\x00" + word
	if known, cached := c.lookup(c.cache, cacheKey); cached {
		return known, true
	}

	// запоминаем в самой задаче: если ответ опоздал, в следующий раз он уже будет
	result := c.ask(min(timeout, checkTimeout), func(factory uintptr) answer {
		checked := checkWord(c.languageChecker(factory, lang), word)
		if checked.ok {
			c.remember(c.cache, cacheKey, checked.value)
		}
		return checked
	})
	return result.value, result.ok
}

func checkWord(languageChecker uintptr, word string) answer {
	var errors uintptr
	hr := w32.VCall(languageChecker, checkerCheck,
		uintptr(unsafe.Pointer(w32.U16(word))), uintptr(unsafe.Pointer(&errors)))
	if hr < 0 || errors == 0 {
		return answer{}
	}
	defer w32.Release(errors)

	var firstError uintptr
	hr = w32.VCall(errors, enumNext, uintptr(unsafe.Pointer(&firstError)))
	if firstError != 0 {
		w32.Release(firstError)
	}
	switch hr {
	case S_FALSE:
		return answer{value: true, ok: true}
	case S_OK:
		return answer{value: suggestsSameWord(languageChecker, word), ok: true}
	}
	return answer{}
}

func suggestsSameWord(languageChecker uintptr, word string) bool {
	var suggestions uintptr
	hr := w32.VCall(languageChecker, checkerSuggest,
		uintptr(unsafe.Pointer(w32.U16(word))), uintptr(unsafe.Pointer(&suggestions)))
	if hr != S_OK || suggestions == 0 {
		return false
	}
	defer w32.Release(suggestions)

	for range 10 {
		var text uintptr
		var fetched uint32
		hr = w32.VCall(suggestions, enumNext, 1,
			uintptr(unsafe.Pointer(&text)), uintptr(unsafe.Pointer(&fetched)))
		if hr != S_OK || fetched == 0 {
			return false
		}
		suggestion := w32.StringAt(text)
		w32.CoTaskMemFree(text)
		if strings.EqualFold(suggestion, word) {
			return true
		}
	}
	return false
}

func (c *Checker) lookup(table map[string]bool, key string) (bool, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	value, found := table[key]
	return value, found
}

func (c *Checker) remember(table map[string]bool, key string, value bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if len(table) > maxCacheSize {
		clear(table)
	}
	table[key] = value
}
