// Package tools holds what every Platform's tools share: the coded tool
// error, the body cut, the percentage and the opaque page token.
package tools

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// Codes of the failed tool calls. A failed
// tool call returns one text line that starts with one of them.
const (
	CodeOutsideGrant    = "outside_grant"
	CodeNeedsImport     = "needs_import"
	CodeRateLimited     = "rate_limited"
	CodeNotFound        = "not_found"
	CodeUnavailable     = "unavailable"
	CodeInvalidArgument = "invalid_argument"
	CodeUpstream        = "upstream"
	CodeInternal        = "internal"
	CodeNotApproved     = "not_approved"
)

var codes = []string{
	CodeOutsideGrant, CodeNeedsImport, CodeRateLimited, CodeNotFound,
	CodeUnavailable, CodeInvalidArgument, CodeUpstream, CodeInternal, CodeNotApproved,
}

// HasCode reports whether text starts with one of the codes and ": ".
func HasCode(text string) bool {
	for _, c := range codes {
		if strings.HasPrefix(text, c+": ") {
			return true
		}
	}
	return false
}

// Error is a failed call whose text starts with a stable code. Msg never holds
// a response body; Unwrap gives the cause.
type Error struct {
	Code string
	Msg  string
	Err  error
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }
func (e *Error) Unwrap() error { return e.Err }

// Invalid is the refusal of an argument combination that the input schema
// cannot express.
func Invalid(msg string) error {
	return &Error{Code: CodeInvalidArgument, Msg: msg}
}

// NeedsImport is the refusal of a call for an Account without a live session.
func NeedsImport(msg string, err error) error {
	return &Error{Code: CodeNeedsImport, Msg: msg, Err: err}
}

// Cut returns s cut to at most n characters, and whether it cut anything. It
// never splits a UTF-8 sequence.
func Cut(s string, n int) (string, bool) {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s, false
	}
	i := 0
	for range n {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i], true
}

// Skip returns s without its first n characters.
func Skip(s string, n int) string {
	for ; n > 0 && s != ""; n-- {
		_, size := utf8.DecodeRuneInString(s)
		s = s[size:]
	}
	return s
}

// TimeString formats t as RFC 3339 UTC, or "" when unset.
func TimeString(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// Percent turns a fraction into a percentage with two decimals.
func Percent(fraction float64) float64 {
	return math.Round(fraction*10000) / 100
}

// errBadPageToken is the cause of every refused page token.
var errBadPageToken = errors.New("bad page token")

// EncodePageToken returns v as an opaque page token: base64url JSON.
func EncodePageToken(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// The adapters pass plain structs of strings, which always marshal.
		panic("tools: page token: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodePageToken reads a token that EncodePageToken wrote into v. A token
// that does not decode fails with invalid_argument.
func DecodePageToken(token string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		return &Error{Code: CodeInvalidArgument, Msg: "page_token is not a token this tool returned", Err: errBadPageToken}
	}
	return nil
}
