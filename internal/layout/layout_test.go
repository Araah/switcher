package layout

import "testing"

const (
	vkTilde = 0xDE
	vkAcute = 0xBA
)

type fakeMapper struct{}

func (fakeMapper) Key(key Key) (string, bool) {
	switch key.VK {
	case vkTilde:
		return "~", true
	case vkAcute:
		return "´", true
	case 0x20:
		return " ", false
	}
	if key.VK >= 'A' && key.VK <= 'Z' {
		char := rune(key.VK)
		if !key.Shift {
			char = char - 'A' + 'a'
		}
		return string(char), false
	}
	return "", false
}

func keysFor(text string) []Key {
	var keys []Key
	for _, char := range text {
		switch {
		case char == '~':
			keys = append(keys, Key{VK: vkTilde})
		case char == '\'':
			keys = append(keys, Key{VK: vkAcute})
		case char == ' ':
			keys = append(keys, Key{VK: 0x20})
		case char >= 'A' && char <= 'Z':
			keys = append(keys, Key{VK: uint16(char), Shift: true})
		default:
			keys = append(keys, Key{VK: uint16(char - 'a' + 'A')})
		}
	}
	return keys
}

func TestRender(t *testing.T) {
	cases := map[string]string{
		"n~ao":  "não",
		"'agua": "água",
		"~ ":    "~",
		"~x":    "~x",
		"''":    "´´",
		"Ola":   "Ola",
		"a~":    "a~",
	}
	for input, want := range cases {
		if got := Render(keysFor(input), fakeMapper{}); got != want {
			t.Errorf("%q: got %q, want %q", input, got, want)
		}
	}
}

func TestComposeCedilla(t *testing.T) {
	for base, want := range map[string]string{"c": "ç", "C": "Ç", "e": "é"} {
		if got, ok := Compose("'", base); !ok || got != want {
			t.Errorf("' + %s: got %q, want %q", base, got, want)
		}
	}
}

func TestLang(t *testing.T) {
	cases := []struct {
		langID uint16
		tag    string
		want   string
	}{
		{0x0419, "ru-RU", "ru"},
		{0x0809, "en-GB", "en"},
		{0x0407, "de-DE", "de"},
		{0x0422, "uk-UA", "uk"},
		{0x0000, "", ""},
	}
	for _, testCase := range cases {
		if got := Lang(testCase.langID, testCase.tag); got != testCase.want {
			t.Errorf("Lang(%#x, %q) = %q, want %q", testCase.langID, testCase.tag, got, testCase.want)
		}
	}
}
