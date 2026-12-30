package main

import (
	"math/bits"
	"math/rand/v2"
	"slices"
	"strings"
)

const stemsPerLanguage = 2400

// random derives all choices from the raw PCG stream with integers. The stream
// is specified. The methods of rand.Rand can change between Go versions, and
// floating point results can differ between processors.
type random struct{ src *rand.PCG }

func newRandom(stream int) random {
	return random{rand.NewPCG(20260301, uint64(stream))}
}

// below returns a number from 0 to n-1.
func (r random) below(n int) int {
	high, _ := bits.Mul64(r.src.Uint64(), uint64(n))
	return int(high)
}

func (r random) between(low, high int) int { return low + r.below(high-low+1) }

func (r random) percent(p int) bool { return r.below(100) < p }

func (r random) pick(list []string) string { return list[r.below(len(list))] }

func shuffle[T any](r random, list []T) {
	for i := len(list) - 1; i > 0; i-- {
		j := r.below(i + 1)
		list[i], list[j] = list[j], list[i]
	}
}

type language struct {
	common []string
	// inflections holds the forms of each stem.
	inflections [][]string
	// ranked holds all words, the most frequent first: common, then the forms.
	ranked []string
	// cumulative holds the running sum of the weights of ranked.
	cumulative []uint64
	headings   []string
}

// word picks from ranked with a probability of about 1/rank (Zipf).
func (l *language) word(r random) string {
	total := l.cumulative[len(l.cumulative)-1]
	at, _ := bits.Mul64(r.src.Uint64(), total)
	i, _ := slices.BinarySearch(l.cumulative, at+1)
	return l.ranked[i]
}

// content picks like word, but never one of the common words.
func (l *language) content(r random) string {
	for {
		if w := l.word(r); !slices.Contains(l.common, w) {
			return w
		}
	}
}

func newLanguage(r random, common, headings, starts, vowels, ends string, paradigms ...string) *language {
	l := &language{common: strings.Fields(common), headings: strings.Fields(headings)}
	first, middle, last := strings.Fields(starts), strings.Fields(vowels), strings.Fields(ends)
	used := map[string]bool{}
	for _, w := range l.common {
		used[w] = true
	}
	var forms []string
	for len(l.inflections) < stemsPerLanguage {
		stem := r.pick(first) + r.pick(middle)
		if r.percent(20) {
			stem += r.pick(first) + r.pick(middle)
		}
		stem += r.pick(first) + r.pick(middle) + r.pick(last)
		// A known stem would give a list without forms.
		if used[stem] {
			continue
		}
		used[stem] = true
		var own []string
		// "-" stands for the form without an ending.
		for _, ending := range strings.Fields(r.pick(paradigms)) {
			form := stem + strings.TrimPrefix(ending, "-")
			if form == stem || !used[form] {
				used[form] = true
				own = append(own, form)
			}
		}
		l.inflections = append(l.inflections, own)
		forms = append(forms, own...)
	}
	shuffle(r, forms)
	l.ranked = append(slices.Clone(l.common), forms...)
	sum := uint64(0)
	for i := range l.ranked {
		sum += (1 << 40) / uint64(i+2)
		l.cumulative = append(l.cumulative, sum)
	}
	return l
}

// The common words are real, because an index treats them in a special way. All
// other words are invented. No word has a "q", so a query with one has no hit.
func newEnglish(r random) *language {
	return newLanguage(r,
		"the of and to in a is for that on with as by it this from are be or at not when must can if "+
			"which each no more than only after before one has was its their may then",
		"Overview Notes Steps Limits",
		"b bl br c cl cr d dr f fl g gl gr h j k l m n p pl pr r s sh sk sl st t th tr v w",
		"a a e e i i o o u ai ea oa oo",
		"b ck d ft g l lm m n nd nt p r rk rn sk st t v",
		"- s ed ing er ers ly")
}

func newPolish(r random) *language {
	return newLanguage(r,
		"w i na z do się nie to że jest o po od za jak dla tylko przez przed oraz jeśli ale gdy lub ze "+
			"ma może być są ten ta przy czy więc już bez pod nad co który każdy",
		"Opis Uwagi Kroki Zasady",
		"b br c ch cz d dr f g gł gr h j k kr l ł m n p pl pr r rz s sz sł st ś t tr w wł z ż ź",
		"a a a e e i i o o u y y ó ą ę",
		"b ch cz d g k l ł m n ń p r s sz ś ć t w z ż",
		"- u owi em ie y ów om ami ach",
		"- a y ie ę ą o om ami ach")
}
