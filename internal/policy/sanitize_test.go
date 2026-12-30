package policy

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func TestSanitizeKeepsHarmlessText(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"",
		"Rozkład awaryjny: zażółć gęślą jaźń.",
		"See <https://example.com/a?b=1> and <crew@example.com>.",
		"<https://example.com/onboarding> and <https://one.example/on/off?on=1#on>",
		"<https://example.com/onsale?x=1> `<https://example.com/onboarding>`",
		"if a < b && c > d, or a<b, or 1<2",
		"&lt;script&gt; &amp; &copy; &#60;",
		"<DIV Class='a'  id=b\n title=\"x > y\">text</DIV ><br/><img src=a.png alt=''>",
		"<p data-on=1 lon=2 title=onclick class=\"onload onclick=x\">",
		"<!-- a comment --><!doctype html><?xml version='1.0'?></>",
		"<scripts><script-x><noscript></noscript>",
		"a stray </script> end tag",
		"<b", "<", "</", "<!--", "<a title=\"",
		"a <script", "<img src=x onerror=y", // no tag without a ">"
		"if a<b then only one",
		"```go\nfor i := 0; i<n; i++ { one(i) }\n```\n",
		"```sh\ncat > a.conf <<EOF\nlisten on 80\nEOF\n```\n",
		"broken \xff\xfe UTF-8 and a NUL \x00 <b>",
		"`<b>` and ``a ` b`` and\n\n```html\n<img src=a>\n```\n",
	} {
		if got := sanitizeHTML(text); got != text {
			t.Errorf("sanitizeHTML(%q) = %q, want no change", text, got)
		}
	}
}

func TestSanitize(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, in, want string }{
		// Script elements in prose.
		{"script", "a <script>alert(1)</script> b", "a  b"},
		{"script with attributes and case", "a <ScRiPt\n src='x>y' async>1</sCrIpT\t> b", "a  b"},
		{"script with slash", "a<script/src=x></script>b", "ab"},
		{"script with markup inside", "a<script>if (a<b) { s = \"<b>\" }</script>b", "ab"},
		{"script with code marks inside", "Now <script>let a = `x`; let b = `y`</script> done", "Now  done"},
		{"script block with empty lines", "Text\n\n<script>\nlet a = `\n\n    b\n\n```\n</script>\n\nMore", "Text\n\n\n\nMore"},
		{"script in block quote", "> <script>x</script>\n> kept", "> \n> kept"},
		{"unclosed script loses only its tag", "a <script> b\n\nc", "a  b\n\nc"},
		{"many unclosed scripts", "<script><script>a<script>", "a"},
		{"unfinished close tag", "a <script> b </script", "a  b </script"},
		{"close tag in code does not close", "The <script> tag ends with `</script>`.", "The  tag ends with `</script>`."},
		{"self-closing script in svg", `<svg><script href="a"/><text>b</text></svg> c <script>x</script>`, `<svg><text>b</text></svg> c `},
		{"self-closing script keeps code below", "<script src=\"a\"/>\n\n`<b onclick=x>`\n\n<script>x</script>", "\n\n`&lt;b onclick=x>`\n\n"},
		{"self-closing script in a list", "- <script src=\"a\"/>\n\n`<b onclick=x>` <script>x</script>", "- \n\n`&lt;b onclick=x>` "},
		{"script in svg", "<svg><script>x</script></svg>", "<svg></svg>"},

		// Attributes in prose.
		{"attribute", `<img src="x" onerror="alert(1)">`, `<img src="x">`},
		{"attribute in the middle", `<a href=x onclick=y title='z'>t</a>`, `<a href=x title='z'>t</a>`},
		{"any case", `<b OnClIcK=x>`, `<b>`},
		{"slash separator", `<svg/onload=x>`, `<svg>`},
		{"slash on both sides", `<img/src=y/onerror=x/alt=z>`, `<img/src=y/onerror=x/alt=z>`},
		{"slash after quotes", `<img/src="y"/onerror="x"/alt=z>`, `<img/src="y"//alt=z>`},
		{"line breaks", "<img\nsrc=x\r\n\tonerror\n=\n'a\nb'\n>", "<img\nsrc=x\n>"},
		{"missing value", `<b onclick>`, `<b>`},
		{"missing value before another", `<b onclick title=x>`, `<b title=x>`},
		{"empty value", `<b onclick= >`, `<b>`},
		{"no space after quotes", `<a title="x"onclick="y"href=z>`, `<a title="x"href=z>`},
		{"no space after handler", `<a onclick="y"href=z>`, `<a href=z>`},
		{"self closing", `<br class=a onclick="x"/>`, `<br class=a />`},
		{"duplicate names", `<b onclick=1 onclick=2 onfocus=3>`, `<b>`},
		{"angle bracket in value", `<b onclick="a>b" id=c>`, `<b id=c>`},
		{"unknown handler and element", `<x-y onanything=1>`, `<x-y>`},
		{"in prose of a sentence", "Text with <b onclick=x>bold</b> words, a < b.", "Text with <b>bold</b> words, a < b."},
		{"backtick in an attribute", "<a title=\"`\" onclick=x> and ` b", "<a title=\"`\"> and ` b"},

		// A link loses nothing. One that HTML could run becomes inert.
		{"script like a mail address", "<script/src=x@example.com>a</script>b", "b"},
		{"script like a mail address in code", "`<script/src=x@example.com>`", "`&lt;script/src=x@example.com>`"},
		{"mail address", "Ask <crew/one@example.com>.", "Ask &lt;crew/one@example.com>."},
		{"handler like a mail address", "<img/onerror=x@example.com>", "&lt;img/onerror=x@example.com>"},
		{"handler in a link", "<https:/onclick=x>", "&lt;https:/onclick=x>"},
		{"handler after quotes in a link", `<https:/a="b"ONCLICK=x>`, `&lt;https:/a="b"ONCLICK=x>`},
		{"handler after a link in quotes", `<https:/a="b>" onclick=x>`, `<https:/a="b>">`},

		// Markdown sees no tag, so no word is lost.
		{"blank line in a tag", "Stop when speed <v0. Open only one gate.\n \n> Crew: keep clear.", "Stop when speed &lt;v0. Open only one gate.\n \n> Crew: keep clear."},
		{"escaped angle", "For v \\<go1.22 depart only when the ramp is up -> dock", "For v \\&lt;go1.22 depart only when the ramp is up -> dock"},
		{"escaped script", "Write \\<script> first and \\</script> last", "Write \\&lt;script> first and \\</script> last"},
		{"escaped raw text element", "\\<title> <b onclick=x>", "\\<title> <b>"},
		{"escaped backslash", "\\\\<b onclick=x>", "\\\\<b>"},
		{"blank line in a script tag", "<script\n\nsrc=x>y</script>z", "z"},

		// Code stays readable.
		{"code span", "Use `<script>` and ``<b onclick=x> ` ``.", "Use `&lt;script>` and ``&lt;b onclick=x> ` ``."},
		{"code span over two lines", "a `<script>\nx</script>` b", "a `&lt;script>\nx</script>` b"},
		{"backtick fence", "```html\n<script>x</script>\n\n<b title=a>\n```\n<script>x</script>", "```html\n&lt;script>x</script>\n\n<b title=a>\n```\n"},
		{"tilde fence", "~~~\n```\n<svg onload=x>\n~~~\n<svg onload=x>", "~~~\n```\n&lt;svg onload=x>\n~~~\n<svg>"},
		{"longer fence", "````\n```\n<script>\n````\n", "````\n```\n&lt;script>\n````\n"},
		{"unclosed fence", "```\n<script>x</script>", "```\n&lt;script>x</script>"},
		{"fence in block quote", "> ```\n> <script>\n\n<script>x</script>", "> ```\n> &lt;script>\n\n"},
		{"fence in list", "- a\n  ```\n  <script>\n  ```\n- <script>x</script>b", "- a\n  ```\n  &lt;script>\n  ```\n- b"},
		{"fence after list marker", "1. ```\n   <script>\n   ```\n", "1. ```\n   &lt;script>\n   ```\n"},
		{"indented code", "a\n\n    <script>x</script>\n\tb", "a\n\n    &lt;script>x</script>\n\tb"},
		{"indented code after heading", "# H\n    <script>", "# H\n    &lt;script>"},
		{"indented code after setext heading", "Title\n===\n    <script>x</script>", "Title\n===\n    &lt;script>x</script>"},
		{"indented code after thematic break", "a\n\n* * *\n    <script>x</script>", "a\n\n* * *\n    &lt;script>x</script>"},
		{"indented marks do not close a fence", "```\n    ```\n<script>\n```\n", "```\n    ```\n&lt;script>\n```\n"},
		{"indented code in block quote", "> a\n>\n>     <script>", "> a\n>\n>     &lt;script>"},
		{"indent in a paragraph is prose", "a\n    <script>x</script>b", "a\n    b"},
		{"escaped backtick opens nothing", "\\`<script>x</script>`", "\\``"},
		{"code span ends with its paragraph", "a ` b\n\n<b onclick=x> ` c", "a ` b\n\n<b> ` c"},
		{"code span ends before a heading", "a ` b\n# <b onclick=x> ` c", "a ` b\n# <b> ` c"},
		{"tag that starts in a code span", "`<b title=\"` `<script>` \">", "`<b title=\"` `&lt;script>` \">"},
		{"code span ends with its list item", "- a ` b\n- <b onclick=x> ` c", "- a ` b\n- <b> ` c"},

		// The last step.
		{"put together by the input", "<scr<script></script>ipt>", "<scr&lt;script></script>ipt>"},
		{"put together by the removal", "<<script></script>script>alert(1)</script>", "&lt;script>alert(1)</script>"},
		{"put together attribute", "<<script></script>b onclick=x>", "&lt;b onclick=x>"},
		{"comment", "<!-- <script>x</script> -->", "<!-- &lt;script>x</script> -->"},
		{"textarea", "<textarea><img onerror=x></textarea>", "<textarea>&lt;img onerror=x></textarea>"},
		{"code span in a comment", "<!-- Use `async` on <script> -->\n\nKeep.\n\n<script>x</script>", "<!-- Use `async` on &lt;script> -->\n\nKeep.\n\n"},
		{"comment that ends in a code span", "a <!-- `b` <script> `--> c` d <script>x</script>", "a <!-- `b` &lt;script> `--> c` d "},
		{"fence in a comment", "<!--\n```\nx\n```\n<script>\n-->\n\nKeep.\n\n<script>x</script>", "<!--\n```\nx\n```\n&lt;script>\n-->\n\nKeep.\n\n"},
		{"code span in a textarea", "<TextArea>`a` <script></textarea>\n\nKeep.\n\n<script>x</script>", "<TextArea>`a` &lt;script></textarea>\n\nKeep.\n\n"},
		{"code span in a declaration", "<!x `a` <script> Keep.\n\n<script>x</script>", "<!x `a` &lt;script> Keep.\n\n"},
		{"open comment before a code span", "<!-- `a` <b onclick=x>", "<!-- `a` <b>"},
		{"attribute value", `<a title="<script>">`, `<a title="&lt;script>">`},
		{"tag over a code span", "<b `x` onclick=y>", "&lt;b `x` onclick=y>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := sanitizeHTML(tc.in)
			if got != tc.want {
				t.Errorf("sanitizeHTML(%q)\n got %q\nwant %q", tc.in, got, tc.want)
			}
			checkSanitized(t, tc.in, got)
		})
	}
}

// Four times the input takes about 4 times as long, and 16 times with a
// quadratic algorithm. A comparison needs no limit that depends on the machine.
func TestSanitizeIsLinear(t *testing.T) {
	const size = 1 << 20
	small, large := hostile(size/4), hostile(size)
	for name := range large {
		t.Run(name, func(t *testing.T) {
			// Other load on the machine can only add time: keep the best of a few runs.
			short, long := time.Hour, time.Hour
			for range 6 {
				short = min(short, sanitizeTime(t, small[name]))
				long = min(long, sanitizeTime(t, large[name]))
				if long < 8*short {
					return
				}
			}
			t.Errorf("%v for %d bytes, but %v for %d bytes", short, len(small[name]), long, len(large[name]))
		})
	}
}

func sanitizeTime(t *testing.T, text string) time.Duration {
	t.Helper()
	begin := time.Now()
	got := sanitizeHTML(text)
	spent := time.Since(begin)
	if got == text {
		t.Error("the active tag at the end is still there")
	}
	return spent
}

// hostile returns inputs of about size bytes.
func hostile(size int) map[string]string {
	fill := func(s string) string { return strings.Repeat(s, size/len(s)) }
	var growing strings.Builder
	for n := 1; growing.Len() < size; n++ {
		growing.WriteString(strings.Repeat("`", n) + " ")
	}
	inputs := map[string]string{
		"angles":                fill("<"),
		"tag starts":            fill("<a "),
		"tag starts in quotes":  fill(`<a "`),
		"open values":           fill(`<a b="`),
		"handlers":              fill("<b onclick=x>"),
		"handlers in one tag":   "<b " + fill("onclick=x "),
		"open scripts":          fill("<script>"),
		"closed scripts":        fill("<script></script>"),
		"nested scripts":        fill("<script>") + fill("</script>"),
		"unfinished close tags": fill("</script ") + ">",
		"escaped scripts":       fill("<script><!--<script>") + "</script>",
		"split scripts":         fill("<scr<script></script>ipt>"),
		"open comments":         fill("<!--"),
		"declarations":          fill("<!"),
		"open comments, code":   fill("<!-- `a` "),
		"comments, code":        fill("<!-- `a` -->"),
		"raw text, code":        fill("<title>`a`"),
		"backticks":             fill("`"),
		"backtick pairs":        fill("` "),
		"growing backticks":     growing.String(),
		"code spans and tags":   fill("`a`<b>"),
		"escapes":               fill("\\`"),
		"fences":                fill("```\n"),
		"open fences":           fill("```\n\n~~~\n"),
		"nested quotes":         fill(">") + "\n" + fill("> a\n"),
		"nested lists":          fill("- ") + "a\n" + fill("- a\n"),
		"empty lines":           fill("\n"),
		"blank lines in tags":   fill("<b on\n\n>"),
		"blank lines in a tag":  fill("<b \n\n") + ">",
		"escaped tags":          fill("\\<b on>"),
		"rules":                 fill("---\n"),
		"nested elements":       fill("<div>"),
		"large tag, small tags": "<b " + manyNames(size) + ">" + fill("<b a>"),
	}
	for name := range inputs {
		// The last tag makes sure that no input takes the short path for harmless text.
		inputs[name] += "\n\n<b onclick=x>"
	}
	return inputs
}

// manyNames returns different attribute names.
func manyNames(size int) string {
	var b strings.Builder
	name := []byte("aaaaaa")
	for b.Len() < size {
		b.Write(name)
		b.WriteByte(' ')
		for i := range name {
			if name[i]++; name[i] <= 'z' {
				break
			}
			name[i] = 'a'
		}
	}
	return b.String()
}

func FuzzSanitize(f *testing.F) {
	for _, seed := range []string{
		"plain text", "a < b", "<https://example.com/a?b=1>",
		"<scr<script></script>ipt>", "<<script></script>script>",
		"<script>`</script>`", "<img/src=\"x\"/onerror='y'>",
		"```\n<script>\n```\n<b onclick=x>", "> - ~~~\n>   <svg onload=x>\n",
		"<!-- <script> --!><textarea><b onclick=x>", "<!-- `a` <script> --><title>`b` <script></title>", "    <script>\n\n<script\n>x</script >",
		"<https://example.com/onboarding>", "<ab:/onclick=x>", "<script/src=x@example.com>a</script>", "<script:/a>b</script>", "<ab:/a='b'onclick=x>", "<svg><script/>a<script>b</script>",
		"<math><![CDATA[<b onclick=x>]]>", "<a b=`c` onclick=\"`\">`",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		checkSanitized(t, text, sanitizeHTML(text))
	})
}

func checkSanitized(t *testing.T, in, out string) {
	t.Helper()
	if !strings.Contains(in, "<") && out != in {
		t.Errorf("text without %q changed: %q to %q", "<", in, out)
	}
	if again := sanitizeHTML(out); again != out {
		t.Errorf("second pass changed %q to %q", out, again)
	}
	// Each "<" can become the start of the text when a caller cuts it. A reader
	// can also be inside another element there, so test a few of them alone.
	// Nothing is added at the end: without its ">", a "<" starts no tag.
	parts := []string{out}
	for i, n := 0, 0; i < len(out) && n < 20; i++ {
		if out[i] == '<' {
			parts = append(parts, out[i:])
			n++
		}
	}
	for _, part := range parts {
		body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
		nodes, err := html.ParseFragment(strings.NewReader(part), body)
		if err != nil {
			continue // The parser refuses very deep nesting.
		}
		for _, root := range nodes {
			checkInert(t, in, part, root)
			for node := range root.Descendants() {
				checkInert(t, in, part, node)
			}
		}
	}
}

func checkInert(t *testing.T, in, out string, node *html.Node) {
	t.Helper()
	if node.Type != html.ElementNode {
		return
	}
	if strings.EqualFold(node.Data, "script") {
		t.Errorf("script element in %q, from %q", out, in)
	}
	for _, attr := range node.Attr {
		// A link such as <https://example.com/on> has parts that look like attributes. They cannot run anything
		// without a value, or with a name that is not only letters.
		link := autolink.MatchString("<"+node.Data+">") && (attr.Val == "" || strings.ContainsFunc(attr.Key, notLetter))
		if strings.HasPrefix(strings.ToLower(attr.Key), "on") && !link {
			t.Errorf("attribute %s in %q, from %q", attr.Key, out, in)
		}
	}
}

func notLetter(r rune) bool {
	return r < 'A' || r > 'z' || r > 'Z' && r < 'a'
}
