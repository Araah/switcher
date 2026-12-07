package detect

import (
	"strings"
	"sync"
	"unicode"
)

const (
	defaultBadScore  = -4.0
	defaultGoodScore = -3.8
	defaultMargin    = 1.5
	defaultMinNgram  = 4
	minLetters       = 2

	MaxTypedTail = 2

	unknownToDictsMarginFactor = 1.5
)

type Dict interface {
	Known(lang, word string) (known, ok bool)
}

type dictTags struct {
	mutex  sync.RWMutex
	byLang map[string]string
}

func (t *dictTags) get(lang string) string {
	t.mutex.RLock()
	defer t.mutex.RUnlock()
	return t.byLang[lang]
}

func (t *dictTags) set(lang, tag string) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.byLang[lang] = tag
}

type Detector struct {
	models   map[string]*Model
	dict     Dict
	dictTags *dictTags

	BadScore   float64
	GoodScore  float64
	Margin     float64
	MinNgram   int
	Exceptions map[string]bool
}

func New(dict Dict) *Detector {
	d := &Detector{
		models:     map[string]*Model{},
		dict:       dict,
		dictTags:   &dictTags{byLang: map[string]string{}},
		BadScore:   defaultBadScore,
		GoodScore:  defaultGoodScore,
		Margin:     defaultMargin,
		MinNgram:   defaultMinNgram,
		Exceptions: map[string]bool{},
	}
	for _, lang := range Languages {
		if model := LoadModel(lang); model != nil {
			d.models[lang] = model
		}
	}
	return d
}

func (d *Detector) Using(dict Dict) *Detector {
	copied := *d
	copied.dict = dict
	return &copied
}

func (d *Detector) DictTag(lang string) string {
	return d.dictTags.get(lang)
}

func (d *Detector) SetDictTag(lang, tag string) {
	d.dictTags.set(lang, tag)
}

func (d *Detector) HasModel(lang string) bool {
	return d.models[lang] != nil
}

func Core(text string) string {
	return strings.TrimFunc(text, func(char rune) bool {
		return !unicode.IsLetter(char)
	})
}

type Verdict struct {
	Core     string
	Letters  int
	Known    bool
	DictOK   bool
	DictHit  bool
	Score    float64
	HasModel bool
	Alien    bool
	Bad      bool
}

func (d *Detector) Judge(lang, text string) Verdict {
	verdict := Verdict{Core: Core(text)}
	if name, isDomain := domainName(verdict.Core); isDomain {
		domain := d.Judge(lang, name)
		domain.Core = verdict.Core
		return domain
	}
	for _, char := range verdict.Core {
		if unicode.IsLetter(char) {
			verdict.Letters++
		} else if !isWordJoiner(char) {
			verdict.Bad = true
		}
	}
	if verdict.Letters == 0 || verdict.Bad {
		return verdict
	}

	if model := d.models[lang]; model != nil {
		verdict.HasModel = true
		verdict.Score, verdict.Alien = model.Score(verdict.Core)
		verdict.Known = model.HasWord(verdict.Core)
	}

	tag := d.dictTags.get(lang)
	if d.dict == nil || tag == "" {
		return verdict
	}
	known, ok := d.dict.Known(tag, verdict.Core)
	if lower := strings.ToLower(verdict.Core); ok && !known && lower != verdict.Core {
		known, ok = d.dict.Known(tag, lower)
	}
	if ok {
		verdict.DictOK = true
		verdict.DictHit = known
		if known && verdict.Letters >= minLetters && !verdict.Alien {
			verdict.Known = true
		}
	}
	return verdict
}

type Candidate struct {
	Lang     string
	Text     string
	DictOnly bool
}

type Choice struct {
	Index  int
	Reason string
}

type judged struct {
	index   int
	verdict Verdict
}

func (d *Detector) Choose(source Candidate, alternatives []Candidate) Choice {
	sourceVerdict := d.Judge(source.Lang, source.Text)
	if sourceVerdict.Known {
		return Choice{-1, "source known"}
	}
	if d.Exceptions[strings.ToLower(sourceVerdict.Core)] {
		return Choice{-1, "exception"}
	}

	var known, statistical []judged
	for i, alternative := range alternatives {
		verdict := d.Judge(alternative.Lang, alternative.Text)
		usable := !verdict.Bad && !verdict.Alien && verdict.Letters >= minLetters && verdict.Core != sourceVerdict.Core
		if !usable {
			continue
		}
		if verdict.Known {
			known = append(known, judged{i, verdict})
		} else if !alternative.DictOnly {
			statistical = append(statistical, judged{i, verdict})
		}
	}

	if len(known) > 0 {
		return d.chooseKnown(sourceVerdict, known)
	}
	if len(statistical) > 0 {
		return d.chooseStatistical(sourceVerdict, statistical)
	}
	return Choice{-1, "no candidates"}
}

func (d *Detector) chooseKnown(source Verdict, known []judged) Choice {
	best := known[0]
	for _, candidate := range known[1:] {
		betterDict := candidate.verdict.DictHit && !best.verdict.DictHit
		sameDict := candidate.verdict.DictHit == best.verdict.DictHit
		if betterDict || (sameDict && candidate.verdict.Score > best.verdict.Score) {
			best = candidate
		}
	}

	sourceDoubtful := source.HasModel && (source.Alien || source.Score < d.BadScore)
	clearlyBetter := source.HasModel && best.verdict.HasModel &&
		best.verdict.Score-source.Score > d.Margin/2

	switch {
	case best.verdict.Letters < source.Letters && !(source.DictOK && !source.DictHit && best.verdict.DictHit):
		return Choice{-1, "source has more letters"}
	case source.Bad || best.verdict.Letters > source.Letters:
		return Choice{best.index, "known, source broken"}
	case source.DictOK:
		return Choice{best.index, "dictionary"}
	case sourceDoubtful || clearlyBetter:
		return Choice{best.index, "known + stats"}
	}
	return Choice{-1, "source plausible"}
}

func (d *Detector) bestStatistical(candidates []judged, allowRejected bool) *judged {
	var best *judged
	for i := range candidates {
		candidate := &candidates[i]
		verdict := candidate.verdict
		if !verdict.HasModel || verdict.Letters < d.MinNgram || (verdict.DictOK && !verdict.DictHit) != allowRejected {
			continue
		}
		if best == nil || verdict.Score > best.verdict.Score {
			best = candidate
		}
	}
	return best
}

func (d *Detector) sourceLooksBad(source Verdict) bool {
	return source.HasModel && source.Letters >= d.MinNgram && source.Score < d.BadScore
}

func (d *Detector) chooseStatistical(source Verdict, candidates []judged) Choice {
	best := d.bestStatistical(candidates, false)
	if best == nil && source.DictOK && !source.DictHit {
		return d.chooseUnknownToDicts(source, d.bestStatistical(candidates, true))
	}
	if best == nil || best.verdict.Score < d.GoodScore {
		return Choice{-1, "unsure"}
	}

	if source.Bad || best.verdict.Letters > source.Letters {
		return Choice{best.index, "stats, source broken"}
	}
	if d.sourceLooksBad(source) && best.verdict.Score-source.Score > d.Margin {
		return Choice{best.index, "stats"}
	}
	return Choice{-1, "unsure"}
}

func (d *Detector) chooseUnknownToDicts(source Verdict, best *judged) Choice {
	if best == nil || best.verdict.Score < d.GoodScore || !d.sourceLooksBad(source) {
		return Choice{-1, "unsure"}
	}
	if best.verdict.Score-source.Score > unknownToDictsMarginFactor*d.Margin {
		return Choice{best.index, "stats, unknown to dictionaries"}
	}
	return Choice{-1, "unsure"}
}
