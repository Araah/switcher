package detect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	usKeys = "`qwertyuiop[]asdfghjkl;'zxcvbnm,./"
	ruKeys = "ёйцукенгшщзхъфывапролджэячсмитьбю."
)

func retype(text, fromKeys, toKeys string) string {
	from, to := []rune(fromKeys), []rune(toKeys)
	mapping := map[rune]rune{}
	for i := range from {
		mapping[from[i]] = to[i]
	}
	var result strings.Builder
	for _, char := range strings.ToLower(text) {
		if mapped, ok := mapping[char]; ok {
			char = mapped
		}
		result.WriteRune(char)
	}
	return result.String()
}

func unseenWords(t *testing.T, detector *Detector, lang string) []string {
	text, err := os.ReadFile(filepath.Join("testdata", lang+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	model := detector.models[lang]
	seen := map[string]bool{}
	var words []string
	for _, word := range Words(strings.ToLower(string(text))) {
		if seen[word] || model.HasWord(word) {
			continue
		}
		seen[word] = true
		words = append(words, word)
	}
	return words
}

type sample struct {
	language, typedAs string
	fromKeys, toKeys  string
}

func TestStatsOnly(t *testing.T) {
	checkSamples(t, New(nil), 70)
}

func TestUnknownToDicts(t *testing.T) {
	detector := New(fakeDict{})
	detector.SetDictTag("ru", "ru-RU")
	detector.SetDictTag("en", "en-US")
	checkSamples(t, detector, 50)
}

func checkSamples(t *testing.T, detector *Detector, minFixedPercent int) {
	samples := []sample{
		{"ru", "en", ruKeys, usKeys},
		{"en", "ru", usKeys, ruKeys},
	}

	fixed, total, falseFixes := 0, 0, 0
	var missed, wronglyFixed []string
	for _, sample := range samples {
		for _, word := range unseenWords(t, detector, sample.language) {
			if len([]rune(word)) < minLetters {
				continue
			}
			retyped := retype(word, sample.fromKeys, sample.toKeys)
			total++

			choice := detector.Choose(typed(sample.typedAs, retyped), []Candidate{typed(sample.language, word)})
			if choice.Index == 0 {
				fixed++
			} else {
				missed = append(missed, retyped+"->"+word)
			}

			choice = detector.Choose(typed(sample.language, word), []Candidate{typed(sample.typedAs, retyped)})
			if choice.Index >= 0 {
				falseFixes++
				wronglyFixed = append(wronglyFixed, word)
			}
		}
	}

	t.Logf("fixed %d of %d (%.0f%%), false fixes %d", fixed, total, 100*float64(fixed)/float64(total), falseFixes)
	t.Logf("missed: %v", missed)
	t.Logf("wrongly fixed: %v", wronglyFixed)
	if falseFixes > total/100 {
		t.Errorf("too many false fixes: %d", falseFixes)
	}
	if fixed < total*minFixedPercent/100 {
		t.Errorf("too few fixes: %d of %d", fixed, total)
	}
}

type fakeDict map[string]bool

func (dict fakeDict) Known(lang, word string) (bool, bool) {
	if lang != "ru-RU" && lang != "en-US" && lang != "de-DE" {
		return false, false
	}
	return dict[lang+":"+strings.ToLower(word)], true
}

func typed(lang, text string) Candidate {
	return Candidate{Lang: lang, Text: text}
}

func keptTail(lang, text string) Candidate {
	return Candidate{Lang: lang, Text: text, DictOnly: true}
}

func TestDictionary(t *testing.T) {
	dict := fakeDict{
		"ru-RU:привет": true, "ru-RU:да": true, "ru-RU:мы": true,
		"en-US:hello": true, "en-US:vs": true, "en-US:ofc": true, "en-US:github": true,
		"de-DE:hallo": true,
	}
	detector := New(dict)
	detector.SetDictTag("ru", "ru-RU")
	detector.SetDictTag("en", "en-US")
	detector.SetDictTag("de", "de-DE")

	cases := []struct {
		source       Candidate
		alternatives []Candidate
		want         int
	}{
		{typed("en", "ghbdtn"), []Candidate{typed("ru", "привет")}, 0},
		{typed("en", "Ghbdtn"), []Candidate{typed("ru", "Привет")}, 0},
		{typed("ru", "руддщ"), []Candidate{typed("en", "hello")}, 0},
		{typed("ru", "привет"), []Candidate{typed("en", "ghbdtn")}, -1},
		{typed("en", "hello"), []Candidate{typed("ru", "руддщ")}, -1},
		{typed("en", "lf"), []Candidate{typed("ru", "да")}, 0},
		{typed("en", "vs"), []Candidate{typed("ru", "мы")}, -1},
		{typed("en", "z"), []Candidate{typed("ru", "я")}, -1},
		{typed("en", "ab12"), []Candidate{typed("ru", "фи12")}, -1},
		{typed("ru", "нщгегиу"), []Candidate{typed("en", "youtube")}, 0},
		{typed("ru", "щас"), []Candidate{typed("en", "ofc")}, -1},
		{typed("ru", "пшергиюсщь"), []Candidate{typed("en", "github.com")}, 0},
		{typed("en", "github.com"), []Candidate{typed("ru", "пшергиюсщь")}, -1},
		{typed("ru", "руддщюкг"), []Candidate{typed("en", "hello.ru")}, 0},
		{typed("ru", "ghbdtnюсщь"), []Candidate{typed("en", "ghbdtn.com")}, -1},
		{typed("en", "ytpyf."), []Candidate{typed("ru", "незнаю")}, 0},
		{typed("ru", "незнаю"), []Candidate{typed("en", "ytpyf.")}, -1},
		{typed("en", "ytpyf."), []Candidate{typed("ru", "незнаю"), keptTail("ru", "незна.")}, 0},
		{typed("en", "ytpyf./"), []Candidate{typed("ru", "незнаю."), keptTail("ru", "незна./")}, 0},
		{typed("en", "ghbdtn,"), []Candidate{typed("ru", "приветб"), keptTail("ru", "привет,")}, 1},
		{typed("de", "ghbdtn"), []Candidate{typed("ru", "привет")}, 0},
		{typed("de", "hallo"), []Candidate{typed("ru", "рфддщ")}, -1},
		{typed("fr", "ghbdtn"), []Candidate{typed("ru", "привет")}, -1},
		{typed("fr", "ob"), []Candidate{typed("ru", "щи")}, -1},
	}
	for _, testCase := range cases {
		got := detector.Choose(testCase.source, testCase.alternatives)
		if got.Index != testCase.want {
			t.Errorf("%q: got %d (%s), want %d", testCase.source.Text, got.Index, got.Reason, testCase.want)
		}
	}
}
