package main

import (
	"io"
	"strings"
	"testing"
)

// printf tok | sha256sum
const tokDigest = "1a7674eb4ee78df7e1ac439a93c3fa8e3c945784d4dec9fd8e3011738b2f1d62"

func TestTokenHashTrimsOneLineEnding(t *testing.T) {
	for _, in := range []string{"tok", "tok\n", "tok\r\n"} {
		var out strings.Builder
		if err := runToken([]string{"hash"}, strings.NewReader(in), &out, io.Discard); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := strings.TrimSuffix(out.String(), "\n"); got != tokDigest {
			t.Errorf("%q: digest = %s, want %s", in, got, tokDigest)
		}
	}
}

func TestTokenHashKeepsOtherWhitespace(t *testing.T) {
	for _, in := range []string{"tok\n\n", " tok", "tok "} {
		got, err := hashToken(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if got == tokDigest {
			t.Errorf("%q hashes like %q", in, "tok")
		}
	}
}

func TestTokenHashRejectsEmptyInput(t *testing.T) {
	for _, in := range []string{"", "\n"} {
		if _, err := hashToken(strings.NewReader(in)); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
}
