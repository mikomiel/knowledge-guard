package doc_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/doc"
)

func TestWithoutComments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, text, want string }{
		{"no comment", "100% of a %b\n", "100% of a %b\n"},
		{"inline", "a %%x%% b %%y%%.\n", "a  b .\n"},
		{"in a word and bold", "a%%x%%b **c %%y%%**\n", "ab **c **\n"},
		{"in a heading", "## Plan %%x%%\n", "## Plan \n"},
		{"in a list, a quote and a callout", "- a %%x%%\n> [!note] b %%y%%\n> c %%z%%\n", "- a \n> [!note] b \n> c \n"},
		{"block", "a\n\n%%\nx\n\n# y\n- z\n%%\n\nb\n", "a\n\n\n\nb\n"},
		{"block with text at both markers", "%%x\ny%% a\n", " a\n"},
		{"block with a table", "%%\n| x | y |\n%%\na\n", "\na\n"},
		{"open block", "a\n%%\nx\n\n# y\n", "a\n"},
		{"open block after a comment", "%%x%%\n%% y\nz", "\n"},
		{"code span and fence", "`%%a%%` b\n\n```sh\n%%c\n```\n~~~\n%%\n~~~\nd %%x%%\n", "`%%a%%` b\n\n```sh\n%%c\n```\n~~~\n%%\n~~~\nd \n"},
		{"fence with a backtick", "~~~\n`\n%%\n~~~\n", "~~~\n`\n%%\n~~~\n"},
		{"fence in a quote", "> ```\n> %%a\n> ```\n%%x%%\n", "> ```\n> %%a\n> ```\n\n"},
		{"code inside a comment", "%%\nx `y`\n```\nz\n```\n%%\na\n", "\na\n"},
		{"escaped", "\\%\\%b\n\na %%x%%\n", "\\%\\%b\n\na \n"},
		{"wikilinks, embeds, blocks and callouts stay", "> [!tip]- [[A#B|c]]\n> ![[D#^e1]] ^f2\n", "> [!tip]- [[A#B|c]]\n> ![[D#^e1]] ^f2\n"},
		{"front matter is no comment", "\ufeff---\nnote: \"%%\"\n---\na %%x%%\n", "\ufeff---\nnote: \"%%\"\n---\na \n"},
		{"CRLF and CR", "a %%x%%\r\n%%\r\ny\r\n%%\r\nb\r%%z\r%%\rc", "a \r\n\r\nb\r\rc"},
		{"after closed math and links", "$a$, [t](u%20w) [[d|e]] - [ ] https://h/a [i](https://j)%%x%% $\\b c$ [g](h)\n",
			"$a$, [t](u%20w) [[d|e]] - [ ] https://h/a [i](https://j) $\\b c$ [g](h)\n"},
		{"a price and a comparison", "Cost $5 %%x%%\n\n1 < 2 $7 %%y%%\n", "Cost $5 \n\n1 < 2 $7 \n"},
		{"other syntax in another paragraph", "<b a=\">\">f</b> \\$6 [a](<b> \"c\")\n\na %%x%%\n", "<b a=\">\">f</b> \\$6 [a](<b> \"c\")\n\na \n"},
		{"in a cell, with links inside", "| a %%x [[b]]%% | d |\n\n%%see [[e|f]]%% g\n", "| a  | d |\n\n g\n"},
		{"between wikilinks", "[[A]] %%x%% [[B]]\n- ![[A]] %%y%%\n- [[B|c]] `%%`\n", "[[A]]  [[B]]\n- ![[A]] \n- [[B|c]] `%%`\n"},
		{"block and fence after closed tags", "<div a=\"b\">c</div> <https://h> a -> b\n\n~~~\n%%\n~~~\n%%\nx\n%%\n> b %%y%%\n",
			"<div a=\"b\">c</div> <https://h> a -> b\n\n~~~\n%%\n~~~\n\n> b \n"},
		{"line after closed math", "$$\na\n$$\n\n%%x%%b\n", "$$\na\n$$\n\nb\n"},
		{"line after an open tag", "<div\n\n%%x%%b\n", "<div\n\nb\n"},
		{"block around code with spaces", "%%\na\n\n    b\n\n%%\n\n    c\n", "\n\n    c\n"},
		{"dots and an @", "See a.md, @b. 1.5 %%x%% c.%%y%% d@e.f\n", "See a.md, @b. 1.5  c. d@e.f\n"},
		{"block after closed math", "$$\na\n$$\n\n%%\nx\n%%\nb\n", "$$\na\n$$\n\n\nb\n"},
	} {
		got, err := doc.Fields(nil).WithoutComments([]byte(tc.text))
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: %q, error %v, want %q", tc.name, got, err, tc.want)
		}
	}
}

// Each of these has a reading that shows "x" or "SECRET", the text of a comment.
func TestAmbiguousComments(t *testing.T) {
	t.Parallel()
	const enclosed = "%% near math, a link, a table or HTML"
	for _, tc := range []struct{ name, text, want string }{
		{"open inside a line", "up 5%% now\n\n%%\nx\n%%\n", "line 1: a comment that starts inside a line must end on it"},
		{"indented", "- a\n  %%\n  x\n  %%\n", "line 2: a comment that starts inside a line must end on it"},
		{"in a quote", "> %%\n> x\n> %%\n", "line 1: a comment that starts inside a line must end on it"},
		{"end in code", "%%\n`%%` x\n%%\n", "line 2: %% in code inside a comment"},
		{"end in code of both sides", "%% a ` %%x%% ` b %%\n", "line 1: %% in code inside a comment"},
		{"fence inside a comment", "---\nid: a\n---\n%%\n```\n%%\nx\n", "line 6: %% in code inside a comment"},
		{"inline code at the start of a line", "`a\n%%\nb`\nx\n%%\n", "line 2: " + enclosed},
		{"a later line of inline code", "`a %% b\n%%\nc`\nSECRET\n%%\n", "line 1: " + enclosed},
		{"three", "%%%\nx\n%%%\n", "line 1: more than two % in a row"},
		{"four", "%%%%\nx\n%%%%\n", "line 1: more than two % in a row"},
		{"escaped inside a comment", "%% a \\%% x %%\n", `line 1: \ before %%`},
		{"escaped escape", "\\\\%%x%%\n", `line 1: \ before %%`},
		{"in an HTML block", "<pre>\n%%\n</pre>\n\n%%\nx\n%%\n", "line 2: " + enclosed},
		{"in an HTML comment", "a <!--\n%%\n-->\n\n%%\nx\n%%\n", "line 2: " + enclosed},
		{"in math", "$$\n%% a\n$$\n\n%%\nx\n%%\n", "line 2: " + enclosed},
		{"after a stray $$", "a $$ b\n\n$$ c %% d $$ %%SECRET%% $$ e %% f $$\n", "line 3: " + enclosed},
		{"math", "Cost $a %% b$ then %%SECRET%% and $c %% d$ end\n", enclosed},
		{"math after a price", "Cost $5 and $a %% b$ then %%SECRET%% and c %% end\n", enclosed},
		{"math after a $ in a link", "[[a$b]]$c %% d$ %%SECRET%% e %% f\n", enclosed},
		{"math before other math", "%%$%% $a$ %%x%%\n", enclosed},
		{"$$ between math", "$a$$b$\n\n%% c $$ d $$ %%SECRET%% e %%\n", "line 3: " + enclosed},
		{"$ before a block", "a $b\n$$c$$\n\n%% d $$ e $$ %%SECRET%% f %%\n", "line 4: " + enclosed},
		{"math next to $$", "$a$$ $$ b\n\n%% c $$ d $$ %%SECRET%% e %%\n", "line 3: " + enclosed},
		{"tag that ends with \\>", "<b $a\\>$c$ $ %% d $ %%SECRET%% <b> %%\n", enclosed},
		{"math with code", "$`$` $ %%SECRET%% $a$\n", enclosed},
		{"math over $$$$", "a $\n$$$$\n%% b $$ %%SECRET%% c %%\n", "line 3: " + enclosed},
		{"display math", "$$b %%x%%$$\n", enclosed},
		{"after a block of math that can be the end of another", "$$\n\n$$\na\n$$\n%%$a$%% SECRET %%\n", "line 6: " + enclosed},
		{"math that ends in code", "$a `$ %%` SECRET %%\n", enclosed},
		{"HTML comment that ends in code", "<!-- a\n\n`--> %%` SECRET %%\n", "line 3: " + enclosed},
		{"math that ends in code inside a comment", "$$\n\n%%`$$`%% SECRET %%\n", "line 3: " + enclosed},
		{"HTML comment that ends in code inside a comment", "<!-- a\n\n%%`-->`%% SECRET %%\n", "line 3: " + enclosed},
		{"wikilink that starts in math and ends in code", "$[[a$ b`[[%%]]%% SECRET`\n", enclosed},
		{"URL that ends in code", "://`%% a` SECRET %%\n", enclosed},
		{"address of a link", "[t](a%%b) %%SECRET%% [u](c%%d)\n", enclosed},
		{"title of a link", "[t](a \") %% b\") %%SECRET%% [u](c \") %% d\")\n", enclosed},
		{"text of a link", "[a %% b](t) %%SECRET%% [c %% d](u)\n", enclosed},
		{"wikilink", "[[a%%b]] %%SECRET%% [[c%%d]]\n", enclosed},
		{"code that ends a wikilink", "[[$$`](]]`$$ [\n\n%%$$\n", enclosed},
		{"escaped $ before $", "a $$\\$$$x %% b %%SECRET%% c %%\n", enclosed},
		{"URL over a wikilink", "xa\n\n://)[[://$$ [\"]($$]]\n\n%%$$\n", enclosed},
		{"link with an open <", " )[](<ax|$$x)5]]$$[\n\n%%]] $$55\n", enclosed},
		{"brackets in the text of a link", "[[](\n$$]()[$$)\n\n%%$$]]]]\n", enclosed},
		{"math over the start of a link", " ](\n\n %%>$\"\\[[$](://)>]]]]%%]]\n", enclosed},
		{"code that starts in math", "$a `%%$ %%SECRET%% $` b$\n", enclosed},
		{"quote in code in a tag", "%% <a`a\"`>\"\n%%)SECRET>](`$`\n", enclosed},
		{"open wikilink", "[[d %%x%%\n", enclosed},
		{"pair in a wikilink", "[[d%%z%%]]\n", enclosed},
		{"wikilink in a comment", "%% [[a %% b]] SECRET %% c %%\n", enclosed},
		{"tag", "<b title=\"a%%b\">x</b> %%SECRET%% <b title=\"c%%d\">y</b>\n", enclosed},
		{"pair in a tag", "<b title=\"%%x%%\">a</b>\n", enclosed},
		{"tag with > over two lines", "a <b title=\">\nc%%d\"> %%SECRET%% <b title=\"c%%d\">y</b>\n", "line 2: " + enclosed},
		{"HTML comment with a blank line", "<!--\n\na %% b --> %%SECRET%% c %% d\n", "line 3: " + enclosed},
		{"URL", "https://h/a%%b %%SECRET%% https://h/c%%d\n", enclosed},
		{"URL after a ] that ends no link", "a](https://h)%%b %%SECRET%% ://%%\n", enclosed},
		{"URL with [", "https://h/[a\nb](https://j)%%c %%SECRET%% d %%\n", "line 2: " + enclosed},
		{"math in the text of a link", "[[a$$b]] c $$ d\n\n%% e $$ %%SECRET%% $$ %%\n", "line 3: " + enclosed},
		{"table", "| a %% b | %%SECRET%% | c %% d |\n", enclosed},
		{"table without an outer |", "%%a | b\n--|--\n\n%%\nx\n%%\n", enclosed},
		{"end in a table", "%%\na\nb | c %% x %% d %%\n", "line 3: " + enclosed},
		{"open in a table", "%%a | b\n", enclosed},
		{"link in a table", "| %%[[b|c]] %%SECRET%% %% | d |\n", enclosed},
		{"code over cells", "| ` | %%SECRET%% | ` |\n", enclosed},
		{"code that starts in a wikilink", "[[`]] %%SECRET%% [[`]]\n", enclosed},
		{"math that ends in brackets", "$a %% b [x$y$] %%SECRET%% d %% e\n", enclosed},
		{"fence that starts in math", "$$\n~~~\nx\n$$\n\n%%SECRET%%\n", "line 6: " + enclosed},
		{"fence that starts in inline math", "$a\n~~~\n$ %%SECRET%%\n~~~\n", "line 3: " + enclosed},
		{"fence that starts in an HTML comment", "b <!--\n\n~~~\n-->\n\n%%SECRET%%\n", "line 6: " + enclosed},
		{"attribute with a blank line", "<b title=\"a\n\nb%%c\"> %%SECRET%% d %% e\n", "line 3: " + enclosed},
		{"attribute that starts in code", "$`$<b title=\"`\n\nb%%c\"> %%SECRET%% d %% e\n", "line 3: " + enclosed},
		{"after an open <pre>", "a <pre>\n\n%%\n\n</pre>\n\n%%\nSECRET\n%%\n", "line 3: " + enclosed},
		{"fence that starts in a tag", "<a>\n~~~\n\n~~~\n%%SECRET%%\n~~~\n", "line 5: " + enclosed},
		{"fence that starts in code", "a ``b\n```\n``c\n```\n\n```\n%%SECRET%%\n```\n", "line 7: " + enclosed},
		{"block after a fence that starts in a tag", "<a>\n~~~\n\n%%\nx\n%%\n", "line 4: " + enclosed},
		{"URL without a scheme", "example.com/a%%b %%SECRET%% example.com/c%%d\n", enclosed},
		{"domain with a combining mark", "cafe\u0301.com/a%%b %%SECRET%% cafe\u0301.com/c%%d\n", enclosed},
		{"domain of signs", "\u0939\u093f\u0928\u094d\u0926\u0940.\u0301x/a%%b %%SECRET%% \u2603.com/c%%d\n", enclosed},
		{"URL without a dot", "//localhost/a%%b %%SECRET%% //localhost/c%%d\n", enclosed},
		{"email address", "a%%b@example.com %%SECRET%% c%%d@example.com\n", enclosed},
		{"code with spaces before it", "a:\n\n    print(\"%%b%%\")\n", "line 3: " + enclosed},
		{"code with a tab before it", "a:\n\n\tb\n\tprint(\"%%b%%\")\n", "line 4: " + enclosed},
		{"block that ends in such code", "%%\nSECRET\n\n    %%\n", "line 4: " + enclosed},
		{"in a pre element", "<pre>\n\nprint(\"%%b%%\")\n\n</pre>\n", "line 3: " + enclosed},
		{"in a textarea", "a\n\n<textarea>\n\n%%b%%\n\n</textarea>\n", "line 5: " + enclosed},
		{"after a fence of tildes", "~~~text title=\"%%b%%\"\nc\n~~~\n", "line 1: " + enclosed},
		{"after such a fence in a list", "- > ~~~ %%b%%\n", "line 1: " + enclosed},
		{"end after such a fence", "%%\nSECRET\n\n~~~ %%\n", "line 4: " + enclosed},
		{"in math over blank lines", "$$\n\n%%b%%\n\n$$\n", "line 3: " + enclosed},
		{"in an HTML comment over blank lines", "<!--\n\n%%b%%\n\n-->\n", "line 3: " + enclosed},
		{"after a line that can start code", "``` a`b\n\n%%c%%\n", "line 3: " + enclosed},
		{"after a fence that can be text", "    ~~~\n\n%%b%%\n", "line 3: " + enclosed},
		{"URL in brackets", "[https://h]%%b %%SECRET%% c %%\n", enclosed},
		{"title", "---\ntitle: a %%x%%\n---\n", "%% in the id, the title or an alias"},
		{"alias", "---\naliases: [a, \"%%x%%\"]\n---\n", "%% in the id, the title or an alias"},
	} {
		got, err := doc.Fields(nil).WithoutComments([]byte(tc.text))
		if got != nil || !errors.Is(err, doc.ErrComment) || !strings.HasSuffix(err.Error(), ": "+tc.want) {
			t.Errorf("%s: %q, error %v, want %q", tc.name, got, err, tc.want)
		}
	}
	for text, want := range map[string]error{"\xff": doc.ErrEncoding, "---\na: [\n---\n": doc.ErrFrontMatter} {
		if got, err := doc.Fields(nil).WithoutComments([]byte(text)); got != nil || !errors.Is(err, want) {
			t.Errorf("%q: %q, error %v, want %v", text, got, err, want)
		}
	}
}

// Openers without an end must not make the time grow with the square of the length.
func TestWithoutCommentsTime(t *testing.T) {
	t.Parallel()
	for _, unit := range []string{"<!-- a>\n", "[[x](u) ", "$$\na\n", "%%x%%\n\n", "%%\nx\n%%\n"} {
		text := []byte("%%x%%\n" + strings.Repeat(unit, 64<<10/len(unit)))
		start := time.Now()
		_, _ = doc.Fields(nil).WithoutComments(text) // Only the time matters.
		if took := time.Since(start); took > 15*time.Second {
			t.Errorf("%q: %s for 64 KiB", unit, took)
		}
	}
}

// cutOnly tells whether clean is raw without some pieces that start with %% and
// end with the next %% or with the text.
func cutOnly(raw, clean string) bool {
	parts := strings.Split(raw, "%%")
	// The places in clean that the parts so far can reach, outside and in a comment.
	out, in := map[int]bool{}, map[int]bool{}
	if strings.HasPrefix(clean, parts[0]) {
		out[len(parts[0])] = true
	}
	for _, part := range parts[1:] {
		next := map[int]bool{}
		for at := range out {
			if strings.HasPrefix(clean[at:], "%%"+part) {
				next[at+2+len(part)] = true
			}
		}
		for at := range in {
			if strings.HasPrefix(clean[at:], part) {
				next[at+len(part)] = true
			}
		}
		out, in = next, out
	}
	return out[len(clean)] || in[len(clean)]
}

func FuzzWithoutComments(f *testing.F) {
	for _, text := range []string{
		"a %%x%%\n%%\ny\n%%\r\n`%%` \\%% <b>\n$$\n", "---\nid: a\n---\n> ```\r> %%\n", "%%\n<!--\n%%\n-->$$", ">```\n>```%%",
	} {
		f.Add([]byte(text))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		clean, err := doc.Fields(nil).WithoutComments(raw)
		if err != nil {
			return
		}
		if !cutOnly(string(raw), string(clean)) {
			t.Fatalf("%q became %q", raw, clean)
		}
	})
}
