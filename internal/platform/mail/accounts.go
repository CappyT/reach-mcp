package mail

import (
	"context"
	"net/http"

	"github.com/CappyT/reach-mcp/internal/server"
)

var _ server.AccountAdmin = (*Adapter)(nil)

// ImportAccount implements server.AccountAdmin. A mail API key comes from the
// environment, so an import is always refused.
func (a *Adapter) ImportAccount(context.Context, string, string) (string, error) {
	return "", &server.AdminError{Status: http.StatusMethodNotAllowed, Msg: "mail accounts take their API key from the environment"}
}

// ListAccounts implements server.AccountAdmin. DeadSince is the time Stalwart
// rejected the API key of the Account.
func (a *Adapter) ListAccounts(context.Context) ([]server.Account, error) {
	out := make([]server.Account, 0, len(a.names))
	for _, name := range a.names {
		row := server.Account{Platform: platform, Name: name}
		if at := a.accounts[name].rejected.Load(); at != nil {
			row.DeadSince = new(*at)
		}
		out = append(out, row)
	}
	return out, nil
}
