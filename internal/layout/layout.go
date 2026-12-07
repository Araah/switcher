package layout

import "strings"

type Key struct {
	VK    uint16
	Scan  uint16
	Shift bool
	Caps  bool
	AltGr bool
}

type Mapper interface {
	Key(key Key) (text string, dead bool)
}

func Render(keys []Key, mapper Mapper) string {
	var result strings.Builder
	pendingDead := ""

	for _, key := range keys {
		text, dead := mapper.Key(key)
		if pendingDead == "" {
			if dead {
				pendingDead = text
			} else {
				result.WriteString(text)
			}
			continue
		}

		composed, canCompose := Compose(pendingDead, text)
		switch {
		case dead:
			result.WriteString(pendingDead + text)
		case canCompose:
			result.WriteString(composed)
		case text == " ":
			result.WriteString(pendingDead)
		default:
			result.WriteString(pendingDead + text)
		}
		pendingDead = ""
	}

	result.WriteString(pendingDead)
	return result.String()
}

func HasDead(keys []Key, mapper Mapper) bool {
	for _, key := range keys {
		if _, dead := mapper.Key(key); dead {
			return true
		}
	}
	return false
}

var composeTable = map[string]map[string]string{}

func addComposePairs(deadKey string, pairs string) {
	table := composeTable[deadKey]
	if table == nil {
		table = map[string]string{}
		composeTable[deadKey] = table
	}
	runes := []rune(pairs)
	for i := 0; i+1 < len(runes); i += 2 {
		table[string(runes[i])] = string(runes[i+1])
	}
}

func init() {
	acute := "aáeéiíoóuúAÁEÉIÍOÓUÚ"
	tilde := "aãoõnñAÃOÕNÑ"

	addComposePairs("´", acute)
	addComposePairs("'", acute+"cçCÇ")
	addComposePairs("`", "aàAÀ")
	addComposePairs("^", "aâeêoôAÂEÊOÔ")
	addComposePairs("~", tilde)
	addComposePairs("˜", tilde)
	addComposePairs("¨", "uüUÜ")
	addComposePairs("\"", "uüUÜ")
	addComposePairs("¸", "cçCÇ")
}

func Compose(deadKey, base string) (string, bool) {
	composed, ok := composeTable[deadKey][base]
	return composed, ok
}

const primaryLanguageMask = 0x3FF

var languageCodes = map[uint16]string{
	0x19: "ru",
	0x09: "en",
	0x16: "pt",
	0x0A: "es",
}

func Lang(langID uint16, tag string) string {
	if lang, known := languageCodes[langID&primaryLanguageMask]; known {
		return lang
	}
	lang, _, _ := strings.Cut(strings.ToLower(tag), "-")
	return lang
}
