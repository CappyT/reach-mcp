package mail

import (
	"context"
	"strings"
	"time"

	"github.com/CappyT/go-jmap/stalwart"
	"github.com/CappyT/reach-mcp/internal/server"
)

// MaskedAddress is one Masked address of the Account. Description is the
// stored address description, with the name of the Client that created it.
type MaskedAddress struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	Enabled     bool   `json:"enabled"`
	Description string `json:"description"`
	ForDomain   string `json:"for_domain,omitempty"`
	CreatedAt   string `json:"created_at"`
	ExpiresAt   string `json:"expires_at,omitempty"`
}

func newMaskedAddress(m stalwart.MaskedEmail) MaskedAddress {
	a := MaskedAddress{
		ID: m.ID, Email: m.Email, Enabled: m.Enable, Description: m.Description,
		ForDomain: m.ForDomain, CreatedAt: m.CreatedAt.UTC().Format(time.RFC3339),
	}
	if m.ExpiresAt != nil {
		a.ExpiresAt = m.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return a
}

type listAddressesOut struct {
	OwnAddress  string          `json:"own_address"`
	PlusAddress string          `json:"plus_address"`
	Enabled     int             `json:"enabled"`
	Disabled    int             `json:"disabled"`
	Max         int             `json:"max"`
	Addresses   []MaskedAddress `json:"addresses"`
}

func (a *Adapter) listAddressesTool() server.Tool {
	spec := server.ToolSpec{
		Name:        "mail_list_addresses",
		Description: listAddressesDescription,
		Toolset:     toolsetAddresses,
	}
	return addTool(a, spec, a.listAddresses)
}

func (a *Adapter) listAddresses(ctx context.Context, c *call, _ Common) (listAddressesOut, error) {
	out := listAddressesOut{Max: c.acct.maskedQuota, Addresses: []MaskedAddress{}}
	err := c.run(ctx, stalwart.Capability, func(ctx context.Context, t target, d stalwart.Doer) error {
		list, err := stalwart.GetAll(ctx, d, t.AccountID)
		if err != nil {
			return inMethod("x:MaskedEmail/get", err)
		}
		out.OwnAddress, out.PlusAddress = t.Session.Username, plusAddress(t.Session.Username)
		for _, m := range list {
			out.Addresses = append(out.Addresses, newMaskedAddress(m))
			if m.Enable {
				out.Enabled++
			} else {
				out.Disabled++
			}
		}
		return nil
	})
	return out, err
}

// plusAddress turns agents@example.net into the form agents+<tag>@example.net.
func plusAddress(address string) string {
	i := strings.LastIndex(address, "@")
	if i < 0 {
		return ""
	}
	return address[:i] + "+<tag>" + address[i:]
}
