package amazon

import (
	"context"
	"net/http"

	"github.com/CappyT/reach-mcp/internal/server"
)

var _ server.AccountAdmin = (*Adapter)(nil)

// ImportAccount implements server.AccountAdmin. An Amazon Account reads a
// storefront as no one, so an import is always refused.
func (a *Adapter) ImportAccount(context.Context, string, string) (string, error) {
	return "", &server.AdminError{Status: http.StatusMethodNotAllowed, Msg: "amazon accounts are anonymous and take no cookie"}
}

// ListAccounts implements server.AccountAdmin. An anonymous Account has no
// session that can die, so a row holds the platform and the name only.
func (a *Adapter) ListAccounts(context.Context) ([]server.Account, error) {
	out := make([]server.Account, 0, len(a.names))
	for _, name := range a.names {
		out = append(out, server.Account{Platform: platform, Name: name})
	}
	return out, nil
}
