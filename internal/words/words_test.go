package words_test

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/mikomiel/knowledge-guard/internal/words"
	"golang.org/x/text/unicode/norm"
)

func only(t *testing.T, word string) words.Term {
	t.Helper()
	terms := words.Terms(word)
	if len(terms) != 1 {
		t.Fatalf("Terms(%q) = %v, want one term", word, terms)
	}
	return terms[0]
}

// Each line holds forms of one word, which must have the same stem.
const sameStem = `
przystań przystani przystanią przystaniach przystaniami przystaniom
rozkład rozkładu rozkładem rozkłady rozkładów rozkładach rozkładowi rozkładzie
pasażer pasażera pasażerowie pasażerów pasażerom pasażerami pasażerach
kapitan kapitana kapitanowi kapitanem kapitanowie kapitanie
dyspozytor dyspozytora dyspozytorem dyspozytorzy dyspozytorów
pomost pomostu pomosty pomostów pomostach pomoście
kaseta kasety kasetę kasetą kaset kasetami
latarnia latarni latarnię latarnią latarniach
godzina godziny godzinę godzin godzinach
samochód samochodu samochody samochodem samochodzie
rower roweru rowery rowerów rowerze
adres adresu adresy adresem adresie
proces procesu procesy procesów procesie
temperatura temperatury temperaturę temperaturze
dokument dokumentu dokumenty dokumentów dokumencie
ustawienie ustawienia ustawieniu ustawień ustawieniach
zamknięcie zamknięcia zamknięciu zamknięciem
możliwość możliwości możliwością możliwościami
północny północna północnego północnej północnemu północnymi północnym północnych
znajomy znajoma znajomego znajomemu znajomym znajomych znajomymi znajomi
zachodni zachodnia zachodniego zachodniej zachodnich
szybki szybka szybkiego szybkiej szybkim szybkimi szybko
bilet biletu bilety biletów bilecie
silnik silnika silniki silników silnikiem
konfiguracja konfiguracji konfigurację konfiguracje
karta karty kartę kartami karcie
foka foki fokę foką fokach
lód lodu lodem lodowi
burza burzy burzę burzą
sprawdzać sprawdza sprawdzam sprawdzają sprawdzał sprawdzała sprawdzić sprawdził
instalować instaluje instalują instalował instalowała instalowany
wyłączyć wyłączy wyłączył wyłączyła wyłączyli
system systemu systemowi systemom systemem systemie systemy systemów systemach
poziom poziomu poziomem poziomie poziomy poziomów
reżim reżimu reżimem reżimy
rozmowa rozmowy rozmowę rozmów rozmowie
zapach zapachu zapachem zapachy zapachów
Kraków Krakowa Krakowem Krakowie
ticket tickets
relay relays
ferry ferries
box boxes
policy policies
service services
passenger passengers
pump pumps pumped pumping
repeat repeats repeated repeating
change changes changed changing
stop stops stopped stopping
run runs running
call calls called calling
add adds added adding
miss misses missed missing
process processes processed processing
copy copies copied copying
switch switches switched switching
configure configures configured configuring
file files filed filing
setting settings
warning warnings
window windows
system systems
tomato tomatoes
potato potatoes
hero heroes
echo echoes echoed echoing
veto vetoes vetoed
canoe canoes
shoe shoes
horseshoe horseshoes
toe toes
claim claims claimed claiming
follow follows followed following
approach approaches approached approaching
release releases released releasing
speed speeds speeding
exceed exceeds exceeded exceeding
embed embeds embedded embedding embeddings
grab grabs grabbed grabbing
plug plugs plugged plugging
program programs programmed programming
transfer transfers transferred transferring
submit submits submitted submitting
`

func TestFormsOfOneWordShareAStem(t *testing.T) {
	for line := range strings.Lines(strings.TrimSpace(sameStem)) {
		forms := strings.Fields(line)
		want := only(t, forms[0]).Stem
		for _, form := range forms[1:] {
			if got := only(t, form).Stem; got != want {
				t.Errorf("%s has the stem %q, %s has %q", form, got, forms[0], want)
			}
		}
	}
}

func TestOtherWordsKeepOtherStems(t *testing.T) {
	for _, pair := range [][2]string{
		{"prom", "promień"}, {"kasa", "kasjer"}, {"karta", "karton"}, {"most", "mostek"},
		{"zasada", "zasób"}, {"podstawa", "podstęp"}, {"ustawa", "ustawienie"}, {"statek", "status"},
		{"pożar", "porządek"}, {"rejs", "rejestr"}, {"awaria", "awans"}, {"przystań", "przystawka"},
		{"port", "porter"}, {"passenger", "passage"}, {"string", "strong"}, {"thing", "thin"},
		{"glass", "glad"}, {"status", "station"}, {"repeat", "repair"}, {"relay", "relax"},
		{"command", "comment"}, {"universe", "unit"}, {"need", "new"}, {"top", "topic"}, {"process", "product"},
		{"do", "does"}, {"go", "goes"}, {"shoe", "show"},
	} {
		if a, b := only(t, pair[0]).Stem, only(t, pair[1]).Stem; a == b {
			t.Errorf("%s and %s share the stem %q", pair[0], pair[1], a)
		}
	}
}

func TestStemOfWordsThatStayWhole(t *testing.T) {
	for _, word := range []string{"e4012", "v2", "rules2", "string", "glass", "status", "analysis", "bus", "tak", "привет"} {
		if got := only(t, word); got.Word != word || got.Stem != word {
			t.Errorf("Terms(%q) = %+v", word, got)
		}
	}
}

func TestFolding(t *testing.T) {
	for text, want := range map[string]string{
		"ZAŻÓŁĆ gęślą jaźń":     "zazolc gesla jazn",
		"Łódź lodz":             "lodz lodz",
		"Ångström café Žižek":   "angstrom cafe zizek",
		"KF-PUMP-12":            "kf pump 12",
		"snake_case don't v2.1": "snake case don t v2 1",
		"m² ½ 😀 5":              "m 5",
		"Йод Ёлка Ήλιος 東京 が 한국어 ٣":    "йод ёлка ήλιος 東京 が 한국어 ٣",
		"straße İstanbul \xffab\xc5 c": "straße istanbul ab c",
		"":                             "",
	} {
		for _, input := range []string{text, norm.NFC.String(text), norm.NFD.String(text)} {
			var got []string
			for _, term := range words.Terms(input) {
				got = append(got, term.Word)
			}
			if joined := strings.Join(got, " "); joined != want {
				t.Errorf("Terms(%+q) = %q, want %q", input, joined, want)
			}
		}
	}
}

// unicode61 takes these letters for marks. In a Word they would split it there.
func TestLettersThatTheTokenizerDropsAreNotInWord(t *testing.T) {
	letters := []rune{0x19c8, 0x19c9, 0x1cf2, 0x1cf3}
	for r := rune(0x19b0); r <= 0x19c0; r++ {
		letters = append(letters, r)
	}
	for _, r := range letters {
		if got := only(t, "a"+string(r)+"b").Word; got != "ab" {
			t.Errorf("the Word of a%Ub is %+q", r, got)
		}
	}
}

func TestOffsetsPointAtTheOriginalWord(t *testing.T) {
	// The lower case of "İ" is shorter, and the lower case of "Ⱥ" is longer.
	text := "İİ, Ⱥbc (Łódź) " + norm.NFD.String("Przystań") + "! relays"
	want := []string{"İİ", "Ⱥbc", "Łódź", norm.NFD.String("Przystań"), "relays"}
	var got []string
	for _, term := range words.Terms(text) {
		got = append(got, text[term.Start:term.End])
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestIdentifier(t *testing.T) {
	for input, want := range map[string]string{
		"  ADR-0007\n":                 "adr-0007",
		"Runbook.Signal-Relay":         "runbook.signal-relay",
		"Plan  Sztormowy":              "plan sztormowy",
		norm.NFD.String("ŁÓDŹ/Ćma.md"): "łódź/ćma.md",
		"v2.1.":                        "v2.1.",
		"\u03aa\u0301":                 "\u0390", // composed only in lower case
		" ":                            "",
	} {
		if got := words.Identifier(input); got != want {
			t.Errorf("Identifier(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCandidates(t *testing.T) {
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"", nil},
		{" ?! ", []string{"?!", "?"}},
		{"ADR-0007", []string{"adr-0007"}},
		{"E4012 e4012", []string{"e4012 e4012", "e4012"}},
		{"is E4012?", []string{"is e4012?", "is e4012", "is", "e4012", "e4012?"}},
	} {
		if got := words.Candidates(c.query); !slices.Equal(got, c.want) {
			t.Errorf("Candidates(%q) = %q, want %q", c.query, got, c.want)
		}
	}
	for query, want := range map[string]string{
		"Kiedy działa „Plan sztormowy”, a kiedy nie?": "plan sztormowy",
		"open (handbook/guides/start.md).":            "handbook/guides/start.md",
		"see v2.1, please":                            "v2.1",
		"What is `KF-PUMP-12`?":                       "kf-pump-12",
		"How does printf() work?":                     "printf()",
		"Is it `printf()`?":                           "printf()",
		"why does [WARN] stop it":                     "[warn]",
		"What does “[WARN]” mean?":                    "[warn]",
		"open ('(draft)'), then stop":                 "(draft)",
		"since v2.1.":                                 "v2.1.",
		"the menu (Tools [Beta]).":                    "tools [beta]",
		"where is the dr. no berth plan?":             "dr. no berth plan",
	} {
		if got := words.Candidates(query); !slices.Contains(got, want) {
			t.Errorf("Candidates(%q) = %q, without %q", query, got, want)
		}
	}
	got := words.Candidates(strings.Repeat("a ", 60) + "w61 w62 w63 w64 w65")
	if !slices.Contains(got, "w61 w62 w63 w64") || slices.Contains(got, "w65") {
		t.Errorf("want the words up to number 64, got %q", got)
	}
	if got := words.Candidates("a b c d e f"); !slices.Contains(got, "a b c d") || slices.Contains(got, "a b c d e") {
		t.Errorf("want runs of up to four words, got %q", got)
	}
	if got := len(words.Candidates(strings.Repeat("a b c d e f g ", 10_000))); got > 300 {
		t.Errorf("a long query gives %d candidates", got)
	}
	hostile := strings.Repeat("(((a))) ((b.,. ", 10_000) + strings.Repeat("?", 100_000)
	if got := len(words.Candidates(hostile)); got > 6000 {
		t.Errorf("a query with much punctuation gives %d candidates", got)
	}
}

// Every letter, digit and mark of Unicode goes through the rules once, alone
// and between letters that let Korean parts compose.
func TestTermsOfEveryRune(t *testing.T) {
	for r := range unicode.MaxRune + 1 {
		if unicode.In(r, unicode.L, unicode.M, unicode.Nd) {
			checkTerms(t, string(r))
			checkTerms(t, "\u1100\u0301"+string(r)+"\u0301\u1161Za")
		}
	}
}

func FuzzTerms(f *testing.F) {
	for _, seed := range []string{
		"Łódź, przystaniach (KF-PUMP-12)", "a\u0328\u0301b İ ǅ ΐ", "\u1100\u0301\u1161\u11a8", "\xff\xc5a", "की थी ᦀᦰ", sameStem,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		checkTerms(t, text)
		for _, c := range words.Candidates(text) {
			if c == "" || words.Identifier(c) != c {
				t.Errorf("candidate %+q of %+q is not in normal form: %+q", c, text, words.Identifier(c))
			}
		}
		if words.Identifier(norm.NFC.String(text)) != words.Identifier(norm.NFD.String(text)) {
			t.Errorf("Identifier(%+q) depends on the normal form", text)
		}
	})
}

func checkTerms(t *testing.T, text string) {
	t.Helper()
	terms := words.Terms(text)
	end := 0
	for _, term := range terms {
		if term.Start < end || term.End <= term.Start || term.End > len(text) ||
			!utf8.RuneStart(text[term.Start]) || term.End < len(text) && !utf8.RuneStart(text[term.End]) &&
			utf8.ValidString(text) {
			t.Fatalf("Terms(%+q): bad offsets in %+v", text, term)
		}
		end = term.End
		for _, s := range []string{term.Word, term.Stem} {
			if s == "" || strings.ContainsFunc(s, func(r rune) bool {
				return !unicode.IsLetter(r) && !unicode.IsDigit(r) || unicode.ToLower(r) != r
			}) {
				t.Fatalf("Terms(%+q): %+q is not a term", text, s)
			}
		}
		again := words.Terms(term.Word)
		if len(again) != 1 || again[0].Word != term.Word || again[0].Stem != term.Stem {
			t.Fatalf("Terms(%+q) = %+v, want %+v again", term.Word, again, term)
		}
	}
	sameTerm := func(a, b words.Term) bool { return a.Word == b.Word && a.Stem == b.Stem }
	if c, d := words.Terms(norm.NFC.String(text)), words.Terms(norm.NFD.String(text)); !slices.EqualFunc(c, d, sameTerm) {
		t.Fatalf("%+q: NFC gives %+v, NFD gives %+v", text, c, d)
	}
}

func BenchmarkTerms(b *testing.B) {
	text := strings.Repeat("Dyspozytor sprawdza rozkład awaryjny na przystani Północnej, gdy łączność z promem ustaje. "+
		"The relay program repeats every command until the lamps on the berth confirm it (KF-PUMP-12).\n", 20)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	for b.Loop() {
		words.Terms(text)
	}
}
