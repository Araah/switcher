//go:build windows

package main

import (
	"fmt"
	"os"
	"unicode"

	"lsw/internal/detect"
	"lsw/internal/layout"
	"lsw/internal/spell"
	"lsw/internal/w32"
)

func main() {
	words := os.Args[1:]
	if len(words) == 0 {
		words = []string{"ghbdtn"}
	}

	var layouts []*layout.Layout
	for _, hkl := range w32.KeyboardLayouts() {
		layouts = append(layouts, layout.New(hkl))
	}

	spellChecker, err := spell.Start()
	if err != nil {
		fmt.Println("spell checker:", err)
	}
	var dictionary detect.Dict
	if spellChecker != nil {
		dictionary = spellChecker
	}
	detector := detect.New(dictionary)
	for _, keyboardLayout := range layouts {
		if spellChecker != nil && keyboardLayout.Lang != "" {
			detector.SetDictTag(keyboardLayout.Lang, spellChecker.OpenFor(keyboardLayout.Tag, keyboardLayout.Lang))
		}
	}

	for _, word := range words {
		checkWord(word, layouts, detector, spellChecker)
	}
}

func checkWord(word string, layouts []*layout.Layout, detector *detect.Detector, spellChecker *spell.Checker) {
	var typedIn *layout.Layout
	for _, keyboardLayout := range layouts {
		if keyboardLayout.Coverage(word) == len([]rune(word)) {
			typedIn = keyboardLayout
			break
		}
	}
	if typedIn == nil {
		fmt.Println(word + ": can't be typed in any layout")
		return
	}

	var alternatives []detect.Candidate
	var alternativeLayouts []*layout.Layout
	for _, keyboardLayout := range layouts {
		retyped := keyboardLayout.Retype(word, typedIn)
		dictionary := "no dictionary"
		if tag := detector.DictTag(keyboardLayout.Lang); tag != "" {
			known, _ := spellChecker.Known(tag, detect.Core(retyped))
			dictionary = fmt.Sprint("known=", known)
		}
		verdict := detector.Judge(keyboardLayout.Lang, retyped)
		fmt.Printf("%-6s %-20s %-14s score=%.2f\n", keyboardLayout.Tag, retyped, dictionary, verdict.Score)

		if keyboardLayout != typedIn && keyboardLayout.Script() != typedIn.Script() {
			alternatives = append(alternatives, detect.Candidate{Lang: keyboardLayout.Lang, Text: retyped})
			alternativeLayouts = append(alternativeLayouts, keyboardLayout)
		}
	}

	runes := []rune(word)
	for tailLength := 1; tailLength <= detect.MaxTypedTail && tailLength < len(runes); tailLength++ {
		tail := runes[len(runes)-tailLength:]
		if unicode.IsLetter(tail[0]) {
			break
		}
		for _, keyboardLayout := range alternativeLayouts {
			retyped := keyboardLayout.Retype(string(runes[:len(runes)-tailLength]), typedIn) + string(tail)
			fmt.Printf("%-6s %-20s typed tail kept\n", keyboardLayout.Tag, retyped)
			alternatives = append(alternatives, detect.Candidate{Lang: keyboardLayout.Lang, Text: retyped, DictOnly: true})
		}
	}

	choice := detector.Choose(detect.Candidate{Lang: typedIn.Lang, Text: word}, alternatives)
	if choice.Index < 0 {
		fmt.Printf("auto: keep %q (%s)\n\n", word, choice.Reason)
		return
	}
	fmt.Printf("auto: %q -> %q (%s)\n\n", word, alternatives[choice.Index].Text, choice.Reason)
}
