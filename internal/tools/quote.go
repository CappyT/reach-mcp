package tools

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// hidden holds the ranges of the characters that an app does not show, and of
// the controls that reorder the text around them.
var hidden = [][2]rune{
	{0x00, 0x08}, {0x0e, 0x1f}, {0x7f, 0x9f}, {0xad, 0xad}, {0x34f, 0x34f}, {0x61c, 0x61c},
	{0x115f, 0x1160}, {0x17b4, 0x17b5}, {0x180b, 0x180f},
	{0x200b, 0x200b}, {0x200e, 0x200f}, {0x202a, 0x202e}, {0x2060, 0x206f}, {0x2800, 0x2800}, {0x3164, 0x3164},
	{0xfe00, 0xfe0d}, {0xfeff, 0xfeff}, {0xffa0, 0xffa0}, {0xfff9, 0xfffb}, {0xe0000, 0xe007f}, {0xe0100, 0xe01ef},
}

const (
	zwnj          = '\u200c'
	zwj           = '\u200d'
	textStyle     = '\ufe0e'
	emojiStyle    = '\ufe0f'
	tagFlag       = "\U0001f3f4"
	tagOffset     = 0xe0000
	tagTerminator = "\U000e007f"
)

// flags are the emoji that need tag characters: England, Scotland and Wales. In
// any other place these can carry a hidden text.
var flags = []string{tagged("gbeng"), tagged("gbsct"), tagged("gbwls")}

// tagged returns the flag emoji of a region.
func tagged(region string) string {
	return tagFlag + strings.Map(func(r rune) rune { return tagOffset + r }, region) + tagTerminator
}

// lineBreaks turns every character that a browser or an app shows as a line
// break into \n.
var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// Visible returns text for an Approval. Every line break is \n, and a character
// that hides or that changes the order of the text is an escape. Emoji and some
// scripts need joiners and style selectors, so one of them stays behind a
// character that shows, and a joiner behind the emoji style. A longer run can
// encode a text.
func Visible(text string) string {
	text = lineBreaks.Replace(text)
	var b strings.Builder
	// shown is the last character that stays, or 0 when nothing shows before.
	var shown rune
	for len(text) > 0 {
		if i := slices.IndexFunc(flags, func(f string) bool { return strings.HasPrefix(text, f) }); i >= 0 {
			b.WriteString(flags[i])
			text, shown = text[len(flags[i]):], 'x'
			continue
		}
		r, size := utf8.DecodeRuneInString(text)
		keep := !slices.ContainsFunc(hidden, func(span [2]rune) bool { return span[0] <= r && r <= span[1] })
		if isJoiner(r) {
			keep = shown != 0 && !isJoiner(shown) || r == zwj && shown == emojiStyle
		}
		switch {
		case keep:
			b.WriteString(text[:size])
		case r > 0xffff:
			fmt.Fprintf(&b, `\U%08x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		if shown = r; !keep || unicode.IsSpace(r) {
			shown = 0
		}
		text = text[size:]
	}
	return b.String()
}

func isJoiner(r rune) bool { return r == zwnj || r == zwj || r == textStyle || r == emojiStyle }

// Quote returns a text of another person for an Approval, cut to n characters,
// or whole when n is 0. Each line starts with "> ", so the text cannot pass for
// a part of the question. For a name or a title use %q, which keeps it on one
// line and shows where it ends.
func Quote(text string, n int) string {
	if text == "" {
		return ""
	}
	text, cut := Cut(Visible(text), n)
	if cut {
		text += " ..."
	}
	return "> " + strings.ReplaceAll(text, "\n", "\n> ")
}
