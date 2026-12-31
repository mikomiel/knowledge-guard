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
		{"script", "a <script>alert(1)</script> b", "a &lt;script>alert(1)</script> b"},
		{"script with attributes and case", "<ScRiPt\n src='x>y' async>1</sCrIpT\t>", "&lt;ScRiPt\n src='x>y' async>1</sCrIpT\t>"},
		{"script with slash", "<script/src=x></script>", "&lt;script/src=x></script>"},
		{"self-closing script", "<svg><script href=a /></svg>", "<svg>&lt;script href=a /></svg>"},
		{"script like a mail address", "<script/src=x@example.com>", "&lt;script/src=x@example.com>"},
		{"blank line in a script tag", "<script\n\nsrc=x>", "&lt;script\n\nsrc=x>"},
		{"unfinished script after a script", "<script> <script src=x", "&lt;script> <script src=x"},

		{"attribute", `<img src="x" onerror="alert(1)">`, `&lt;img src="x" onerror="alert(1)">`},
		{"any case", "<b OnClIcK=x>", "&lt;b OnClIcK=x>"},
		{"slash separator", "<svg/onload=x>", "&lt;svg/onload=x>"},
		{"line breaks", "<img\nsrc=x\r\n\tonerror\n=\n'a\nb'\n>", "&lt;img\nsrc=x\r\n\tonerror\n=\n'a\nb'\n>"},
		{"missing value", "<b onclick>", "&lt;b onclick>"},
		{"no space after quotes", `<a title="x"onclick="y">`, `&lt;a title="x"onclick="y">`},
		{"after an unquoted value", "<a title=x onclick=y>", "&lt;a title=x onclick=y>"},
		{"after spaces around the equals sign", "<a title = 'x>' onclick=y>", "&lt;a title = 'x>' onclick=y>"},
		{"after a name without a value", "<a title onclick=y>", "&lt;a title onclick=y>"},
		{"backtick in an attribute", "<a title=\"`\" onclick=x> and ` b", "&lt;a title=\"`\" onclick=x> and ` b"},
		{"unknown handler and element", "<x-y onanything=1>", "&lt;x-y onanything=1>"},
		{"backslash before the tag", "\\<b onclick=x>", "\\&lt;b onclick=x>"},

		{"mail address", "Ask <crew/one@example.com>.", "Ask &lt;crew/one@example.com>."},
		{"handler in a link", "<https:/onclick=x>", "&lt;https:/onclick=x>"},
		{"handler after quotes in a link", `<https:/a="b"ONCLICK=x>`, `&lt;https:/a="b"ONCLICK=x>`},
		{"handler after a link in quotes", `<https:/a="b>" onclick=x>`, `&lt;https:/a="b>" onclick=x>`},

		{"tag in a tag", "<scr<script></script>ipt>", "<scr&lt;script></script>ipt>"},
		{"tag in an attribute", `<a title="<script>">`, `<a title="&lt;script>">`},
		{"two active tags in one", "<b <script> onclick=x>", "<b &lt;script> onclick=x>"},
		{"active tag in an active tag", `<b title="<script>" onclick=x>`, `&lt;b title="&lt;script>" onclick=x>`},

		// The place makes no difference, and the text around the tag stays.
		{"code span", "Use `<script>` here. Keep. <script>x</script>", "Use `&lt;script>` here. Keep. &lt;script>x</script>"},
		{"fence", "```html\n<script>x</script>\n```\nKeep.", "```html\n&lt;script>x</script>\n```\nKeep."},
		{"comment", "<!-- Use `a` on\n<script> -->\n\nKeep.\n\n<script>x</script>", "<!-- Use `a` on\n&lt;script> -->\n\nKeep.\n\n&lt;script>x</script>"},
		{"textarea", "<textarea>`a` </textarea-x> <script></textarea> Keep. <script>x</script>", "<textarea>`a` </textarea-x> &lt;script></textarea> Keep. &lt;script>x</script>"},
		{"comparison over an empty line", "Speed <v0. Open only one.\n\n> Crew.", "Speed &lt;v0. Open only one.\n\n> Crew."},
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

// 16 times the input takes about 16 times as long, and 256 times with a
// quadratic algorithm. A comparison needs no limit that depends on the machine,
// and 64 leaves room for other load, which slows a long run more than a short one.
func TestSanitizeIsLinear(t *testing.T) {
	const size = 1 << 20
	small, large := hostile(size/16), hostile(size)
	for name := range large {
		t.Run(name, func(t *testing.T) {
			// Other load on the machine can only add time: keep the best of a few runs.
			short, long := time.Hour, time.Hour
			for range 6 {
				short = min(short, sanitizeTime(t, small[name]))
				long = min(long, sanitizeTime(t, large[name]))
				if long < 64*short {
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
	inputs := map[string]string{
		"angles":                fill("<"),
		"tag starts":            fill("<a "),
		"tag starts in quotes":  fill(`<a "`),
		"open values":           fill(`<a b="`),
		"handlers":              fill("<b onclick=x>"),
		"handlers in one tag":   "<b " + fill("onclick=x "),
		"open links":            fill("<ab:/on"),
		"links":                 fill("<ab:/on>"),
		"open scripts":          fill("<script>"),
		"split scripts":         fill("<scr<script></script>ipt>"),
		"blank lines in tags":   fill("<b on\n\n>"),
		"blank lines in a tag":  fill("<b \n\n") + ">",
		"large tag, small tags": "<b " + manyNames(size) + ">" + fill("<b a>"),
	}
	for name := range inputs {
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
	if strings.ReplaceAll(out, "&lt;", "<") != strings.ReplaceAll(in, "&lt;", "<") {
		t.Errorf("more than a %q changed: %q to %q", "<", in, out)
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
