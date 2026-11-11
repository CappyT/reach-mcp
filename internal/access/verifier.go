// Package access authenticates Clients and checks what their grants allow.
package access

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

type client struct {
	name   string
	digest []byte
}

// NewVerifier returns a bearer verifier that maps a token to the Client whose
// configured digest it matches. TokenInfo.UserID is the Client name.
func NewVerifier(clients []config.Client) (auth.TokenVerifier, error) {
	known := make([]client, 0, len(clients))
	for _, c := range clients {
		d, err := hex.DecodeString(c.TokenSHA256)
		if err != nil || len(d) != sha256.Size {
			return nil, fmt.Errorf("client %q: token_sha256 is not a SHA-256 hex digest", c.Name)
		}
		known = append(known, client{name: c.Name, digest: d})
	}
	return func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		sum := sha256.Sum256([]byte(token))
		var match string
		for _, c := range known {
			if subtle.ConstantTimeCompare(sum[:], c.digest) == 1 {
				match = c.name
			}
		}
		if match == "" {
			return nil, fmt.Errorf("%w: unknown token", auth.ErrInvalidToken)
		}
		// RequireBearerToken refuses a zero Expiration, and Client tokens do not expire.
		return &auth.TokenInfo{UserID: match, Expiration: time.Now().AddDate(100, 0, 0)}, nil
	}, nil
}
