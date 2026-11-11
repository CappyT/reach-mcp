package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

func runToken(args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] != "hash" {
		return errors.New("token: the only subcommand is hash")
	}
	fs := newFlagSet("token hash", errOut)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("token hash: takes no arguments; it reads the token from stdin")
	}
	digest, err := hashToken(in)
	if err != nil {
		return fmt.Errorf("token hash: %w", err)
	}
	_, err = fmt.Fprintln(out, digest)
	return err
}

// hashToken returns the SHA-256 hex digest of the token in r, without one
// trailing line ending.
func hashToken(r io.Reader) (string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	b, ok := bytes.CutSuffix(b, []byte("\r\n"))
	if !ok {
		b, _ = bytes.CutSuffix(b, []byte("\n"))
	}
	if len(b) == 0 {
		return "", errors.New("empty token on stdin")
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
