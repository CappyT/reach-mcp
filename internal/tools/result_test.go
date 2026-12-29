package tools

import (
	"errors"
	"strings"
	"testing"
)

func TestCut(t *testing.T) {
	tests := []struct {
		in      string
		n       int
		want    string
		wantCut bool
	}{
		{"hello", 10, "hello", false},
		{"hello", 5, "hello", false},
		{"hello", 3, "hel", true},
		{"àèìòù", 2, "àè", true},
		{"anything", 0, "anything", false},
	}
	for _, tc := range tests {
		got, cut := Cut(tc.in, tc.n)
		if got != tc.want || cut != tc.wantCut {
			t.Errorf("Cut(%q, %d) = %q, %v; want %q, %v", tc.in, tc.n, got, cut, tc.want, tc.wantCut)
		}
	}
}

func TestSkip(t *testing.T) {
	tests := []struct {
		in   string
		n    int
		want string
	}{
		{"hello", 0, "hello"},
		{"hello", 3, "lo"},
		{"àèìòù", 2, "ìòù"},
		{"hello", 5, ""},
		{"hello", 9, ""},
	}
	for _, tc := range tests {
		if got := Skip(tc.in, tc.n); got != tc.want {
			t.Errorf("Skip(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestPercent(t *testing.T) {
	for name, tc := range map[string]struct{ fraction, want float64 }{
		"zero":       {0, 0},
		"rounded":    {0.3289831109011456, 32.9},
		"two digits": {0.3333, 33.33},
		"whole":      {1, 100},
	} {
		if got := Percent(tc.fraction); got != tc.want {
			t.Errorf("%s: Percent(%v) = %v, want %v", name, tc.fraction, got, tc.want)
		}
	}
}

func TestPageTokenRoundTrip(t *testing.T) {
	type page struct {
		After string `json:"a"`
	}
	tok := EncodePageToken(page{After: "t3_abc"})
	if strings.ContainsAny(tok, "+/=") {
		t.Errorf("token %q is not base64url without padding", tok)
	}
	var got page
	if err := DecodePageToken(tok, &got); err != nil {
		t.Fatal(err)
	}
	if got.After != "t3_abc" {
		t.Errorf("round trip = %+v", got)
	}
}

func TestBadPageTokenIsInvalidArgument(t *testing.T) {
	var v struct{}
	for _, tok := range []string{"!!!", "bm90IGpzb24"} {
		err := DecodePageToken(tok, &v)
		e, ok := errors.AsType[*Error](err)
		if !ok || e.Code != CodeInvalidArgument {
			t.Errorf("DecodePageToken(%q) = %v, want invalid_argument", tok, err)
		}
	}
}
