package tools

import (
	"strings"
	"testing"
)

func TestQuoteMarksEveryLine(t *testing.T) {
	for _, br := range []string{"\n", "\r", "\r\n", "\v", "\f", "\u0085", "\u2028", "\u2029"} {
		if got := Quote("one"+br+"Text, new:", 0); got != "> one\n> Text, new:" {
			t.Errorf("Quote with %q = %q", br, got)
		}
	}
	for text, want := range map[string]string{
		"":             "",
		"\n\r\n":       "> \n> \n> ",
		"a\u202eb":     `> a\u202eb`,
		"\u2066\u2069": `> \u2066\u2069`,
		"\u05d0\u200f": "> \u05d0\\u200f",
	} {
		if got := Quote(text, 0); got != want {
			t.Errorf("Quote(%q) = %q, want %q", text, got, want)
		}
	}
	if got := Quote(strings.Repeat("\u00e8", 5)+"\rx", 5); got != "> "+strings.Repeat("\u00e8", 5)+" ..." {
		t.Errorf("cut = %q", got)
	}
}

func TestVisibleEscapesHiddenCharacters(t *testing.T) {
	for text, want := range map[string]string{
		"a\x00b\x1b\x7f":                   `a\u0000b\u001b\u007f`,
		"\u0080\u009f\u00ad":               `\u0080\u009f\u00ad`,
		"\u200b\u200e\u200f\u061c\ufeff":   `\u200b\u200e\u200f\u061c\ufeff`,
		"\u2060\u2064":                     `\u2060\u2064`,
		"\u034f\u17b4\u17b5\u2065\u2800":   `\u034f\u17b4\u17b5\u2065\u2800`,
		"\u180b\u180d\u180e\u180f":         `\u180b\u180d\u180e\u180f`,
		"\U000e0000\U000e0041\U000e007f":   `\U000e0000\U000e0041\U000e007f`,
		"a\tb\nc":                          "a\tb\nc",
		"\U0001f468\u200d\U0001f469\u200c": "\U0001f468\u200d\U0001f469\u200c",
	} {
		if got := Visible(text); got != want {
			t.Errorf("Visible(%+q) = %+q, want %+q", text, got, want)
		}
	}
}

func TestVisibleKeepsOnlyTheFlagsThatExist(t *testing.T) {
	for _, region := range []string{"gbeng", "gbsct", "gbwls"} {
		if flag := tagged(region); Visible(flag) != flag || Quote(flag, 0) != "> "+flag {
			t.Errorf("the flag %s became %+q", region, Visible(flag))
		}
	}
	scotland := tagged("gbsct")
	for name, text := range map[string]string{
		"another region":  tagged("ustx"),
		"hidden text":     tagged("send it"),
		"no end":          strings.TrimSuffix(scotland, tagTerminator),
		"text after flag": scotland + strings.TrimPrefix(tagged("x"), tagFlag),
		"no black flag":   strings.TrimPrefix(scotland, tagFlag),
	} {
		if got := Visible(text); !strings.Contains(got, `\U000e00`) {
			t.Errorf("%s: Visible = %+q", name, got)
		}
	}
}

func TestVisibleKeepsOneJoinerWhereItHasAUse(t *testing.T) {
	const rainbow = "\U0001f3f3\ufe0f\u200d\U0001f308"
	for name, text := range map[string]string{
		"rainbow flag": rainbow,
		"family":       "\U0001f468\u200d\U0001f469\u200d\U0001f467",
		"heart":        "\u2764\ufe0f",
		"text style":   "\u2764\ufe0e",
		"persian":      "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645",
	} {
		if got := Visible(text); got != text {
			t.Errorf("%s = %+q, want %+q", name, got, text)
		}
	}
	for text, want := range map[string]string{
		"\U0001f600\ufe00\ufe0d\U000e0100\U000e01ef":       "\U0001f600" + `\ufe00\ufe0d\U000e0100\U000e01ef`,
		"\u2764\ufe0f\ufe0f\ufe0e\u200dx":                  "\u2764\ufe0f" + `\ufe0f\ufe0e\u200dx`,
		"a\u200c\u200d\u200c\u200cb":                       "a\u200c" + `\u200d\u200c\u200cb`,
		rainbow[:len("\U0001f3f3\ufe0f\u200d")] + "\u200d": "\U0001f3f3\ufe0f\u200d" + `\u200d`,
		"\u200d \u200d\n\ufe0f":                            `\u200d \u200d` + "\n" + `\ufe0f`,
		"\u200b\u200d":                                     `\u200b\u200d`,
		"\u180e\u115f\u1160\u3164\uffa0":                   `\u180e\u115f\u1160\u3164\uffa0`,
		"\u206a\u206f\ufff9\ufffb":                         `\u206a\u206f\ufff9\ufffb`,
	} {
		got := Visible(text)
		if got != want {
			t.Errorf("Visible(%+q) = %+q, want %+q", text, got, want)
		}
		if again := Visible(got); again != got {
			t.Errorf("a second Visible turns %+q into %+q", got, again)
		}
	}
}
