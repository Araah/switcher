package detect

import (
	"embed"
	"math"
	"strings"
	"unicode"
)

//go:embed corpus/*.txt
var corpusFiles embed.FS

const (
	wordStart = '^'
	wordEnd   = '$'

	shortWordWeight = 2
	smoothing       = 0.05
	alienLetterProb = 1e-7
)

var Languages = []string{"ru", "en", "pt", "es"}

type bigram [2]rune

type Model struct {
	alphabet map[rune]bool
	unigrams map[rune]float64
	bigrams  map[bigram]float64
	words    map[string]bool
	symbols  float64
}

func LoadModel(lang string) *Model {
	corpus, err := corpusFiles.ReadFile("corpus/" + lang + ".txt")
	if err != nil {
		return nil
	}
	return train(string(corpus), shortWords[lang])
}

func train(corpus string, extraWords []string) *Model {
	m := &Model{
		alphabet: map[rune]bool{},
		unigrams: map[rune]float64{},
		bigrams:  map[bigram]float64{},
		words:    map[string]bool{},
	}
	for _, word := range Words(strings.ToLower(corpus)) {
		m.addWord(word, 1)
	}
	for _, word := range extraWords {
		m.addWord(strings.ToLower(word), shortWordWeight)
	}
	m.symbols = float64(len(m.alphabet) + 1)
	return m
}

func (m *Model) addWord(word string, weight float64) {
	m.words[word] = true
	previous := rune(wordStart)
	for _, char := range word {
		if isWordJoiner(char) {
			previous = wordStart // как в Score: don't считается как don + t
			continue
		}
		m.alphabet[char] = true
		m.unigrams[previous] += weight
		m.bigrams[bigram{previous, char}] += weight
		previous = char
	}
	m.unigrams[previous] += weight
	m.bigrams[bigram{previous, wordEnd}] += weight
}

func isWordJoiner(char rune) bool {
	return char == '\'' || char == '-' || char == '’'
}

func Words(text string) []string {
	var words []string
	var current []rune
	flush := func() {
		word := strings.TrimFunc(string(current), isWordJoiner)
		if word != "" {
			words = append(words, word)
		}
		current = current[:0]
	}
	for _, char := range text {
		switch {
		case isWordJoiner(char) && len(current) > 0 && isWordJoiner(current[len(current)-1]):
			flush() // «слово--слово» в старых книгах значит тире
		case unicode.IsLetter(char), isWordJoiner(char) && len(current) > 0:
			current = append(current, char)
		default:
			flush()
		}
	}
	flush()
	return words
}

func (m *Model) HasWord(word string) bool {
	return m.words[strings.ToLower(word)]
}

func (m *Model) Score(word string) (score float64, alien bool) {
	var total float64
	steps := 0
	addStep := func(from, to rune) {
		count := m.bigrams[bigram{from, to}]
		total += math.Log((count + smoothing) / (m.unigrams[from] + smoothing*m.symbols))
		steps++
	}

	previous := rune(wordStart)
	for _, char := range strings.ToLower(word) {
		switch {
		case isWordJoiner(char):
			previous = wordStart
		case !m.alphabet[char]:
			alien = true
			total += math.Log(alienLetterProb)
			steps++
			previous = wordStart
		default:
			addStep(previous, char)
			previous = char
		}
	}
	if previous != wordStart {
		addStep(previous, wordEnd)
	}

	if steps == 0 {
		return 0, alien
	}
	return total / float64(steps), alien
}
