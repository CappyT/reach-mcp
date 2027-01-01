package server

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// notPinned refuses a write that the Owner approved before the server kept its
// target.
func notPinned(err error) error {
	return &tools.Error{Code: tools.CodeNotApproved, Msg: "the server does not know the target that the Owner approved, as after an update of the server: nothing was sent. Repeat the call to ask again", Err: err}
}

// Change is a field that a write changes. A nil New stays as it is.
type Change struct {
	Label, Old string
	New        *string
}

// Changes are the fields that a write can change.
type Changes []Change

// String returns the part of an Approval that shows the old and the new value of
// each field that changes. Both are quoted, so a value cannot pass for another
// field or for the empty mark.
func (cs Changes) String() string {
	show := func(s string) string { return cmp.Or(tools.Quote(s, 0), "(empty)") }
	var b strings.Builder
	for _, c := range cs {
		if c.New != nil {
			fmt.Fprintf(&b, "\n\n%s, now:\n%s\n%s, new:\n%s", c.Label, show(c.Old), c.Label, show(*c.New))
		}
	}
	return b.String()
}

// Pin returns the digest of the old values that String shows.
func (cs Changes) Pin() string {
	h := sha256.New()
	for _, c := range cs {
		if c.New != nil {
			fmt.Fprintf(h, "%q\n", c.Old)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// CheckOld fails unless the old values are still the ones of pinned, so that a
// write does not replace a text that the Owner changed after the Approval. read
// reads them again from the Platform, and what names the thing for the error.
func CheckOld(pinned, what string, read func() (Changes, error)) error {
	now, err := read()
	if err != nil {
		return BeforeWrite(err)
	}
	if now.Pin() != pinned {
		return ChangedSince(what)
	}
	return nil
}

// ChangedSince refuses a write because what is not as it was at the Approval.
func ChangedSince(what string) error {
	return &tools.Error{Code: tools.CodeNotApproved, Msg: "the " + what + " changed after the Approval: nothing was sent. Repeat the call to ask again"}
}

// BeforeWrite marks the error of a read that a tool does before its write. Without
// it, a read without an answer counts as a write that may have happened.
func BeforeWrite(err error) error { return &beforeWrite{err} }

type beforeWrite struct{ error }

func (e *beforeWrite) Unwrap() error { return e.error }

// picturesKey holds the *[][]byte that collects the pictures of a preview.
type picturesKey struct{}

// PinPicture returns the digest of a JPEG for the pin of a write. The page of a
// Pending write shows each picture that a describe function pins with its ctx.
func PinPicture(ctx context.Context, data []byte) string {
	if kept, ok := ctx.Value(picturesKey{}).(*[][]byte); ok {
		*kept = append(*kept, data)
	}
	return pictureDigest(data)
}

func pictureDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// CheckPicture fails unless pinned is the digest of data. The address of a
// picture can serve another one after the Approval.
func CheckPicture(pinned string, data []byte) error {
	if pinned != pictureDigest(data) {
		return ChangedSince("picture")
	}
	return nil
}
