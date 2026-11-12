package mail

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// maxLinks is the most links a message result lists.
const maxLinks = 50

// blockTags start and end a line.
var blockTags = map[string]bool{
	"p": true, "div": true, "br": true, "li": true, "tr": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"table": true, "blockquote": true, "hr": true, "section": true, "article": true,
}

// linkSet collects distinct http and https URLs in document order. Two URLs
// are the same when they are equal after trailing .,;: is removed.
type linkSet struct {
	seen map[string]bool
	list []string
}

// add records raw when it is an absolute http or https URL, and returns the
// URL with its trailing punctuation removed.
func (l *linkSet) add(raw string) (string, bool) {
	u := strings.TrimRight(strings.TrimSpace(raw), ".,;:")
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", false
	}
	if !l.seen[u] && len(l.list) < maxLinks {
		if l.seen == nil {
			l.seen = map[string]bool{}
		}
		l.seen[u] = true
		l.list = append(l.list, u)
	}
	return u, true
}

// textWriter builds plain text from pieces. Runs of white space become one
// space, and at most one blank line separates two lines.
type textWriter struct {
	b     strings.Builder
	space bool
}

func (w *textWriter) text(s string) {
	for _, r := range s {
		if unicode.IsSpace(r) {
			w.space = true
			continue
		}
		if cur := w.b.String(); w.space && cur != "" && !strings.HasSuffix(cur, "\n") {
			w.b.WriteByte(' ')
		}
		w.space = false
		w.b.WriteRune(r)
	}
}

func (w *textWriter) newline() {
	cur := w.b.String()
	if cur != "" && !strings.HasSuffix(cur, "\n\n") {
		w.b.WriteByte('\n')
	}
	w.space = false
}

// htmlToText converts an HTML document to plain text and lists its links. It
// drops script, style, head and comments, and tolerates a cut document.
func htmlToText(doc string) (string, []string) {
	var (
		w     textWriter
		links linkSet
		skip  int
		href  string
		from  int
	)
	z := html.NewTokenizer(strings.NewReader(doc))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.TextToken:
			if skip == 0 {
				w.text(string(z.Text()))
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			switch tag {
			case "script", "style":
				// The tokenizer reads the content after <script/> as raw text too.
				skip++
			case "head":
				if tt == html.StartTagToken {
					skip++
				}
			case "body":
				skip = 0
			}
			if skip > 0 {
				continue
			}
			if blockTags[tag] {
				w.newline()
			}
			if tag == "td" || tag == "th" {
				w.space = true
			}
			if tag == "a" && hasAttr {
				href = ""
				for {
					key, val, more := z.TagAttr()
					if string(key) == "href" {
						if u, ok := links.add(string(val)); ok {
							href, from = u, w.b.Len()
						}
					}
					if !more {
						break
					}
				}
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			switch tag {
			case "script", "style", "head":
				skip = max(skip-1, 0)
				continue
			}
			if skip > 0 {
				continue
			}
			if tag == "a" && href != "" {
				w.space = w.space || strings.TrimSpace(w.b.String()[from:]) != ""
				w.text("[" + href + "]")
				href = ""
			}
			if blockTags[tag] {
				w.newline()
			}
		}
	}
	return strings.TrimSpace(w.b.String()), links.list
}

var plainURL = regexp.MustCompile(`https?://[^\s<>"']+`)

// textLinks lists the links of a plain text body.
func textLinks(s string) []string {
	var links linkSet
	for _, m := range plainURL.FindAllString(s, -1) {
		links.add(strings.TrimRight(m, ".,;:)]}"))
	}
	return links.list
}
