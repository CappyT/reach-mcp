package mail

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/CappyT/go-jmap/stalwart"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// prefixPattern is the form of the prefix argument, which Stalwart checks too.
const prefixPattern = `^[A-Za-z0-9][A-Za-z0-9_]{0,63}$`

var prefixRE = regexp.MustCompile(prefixPattern)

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

type createAddressIn struct {
	Common
	Description string `json:"description" jsonschema:"what the address is for"`
	ForDomain   string `json:"for_domain,omitempty" jsonschema:"the site the address is for, such as https://example.com"`
	Prefix      string `json:"prefix,omitempty" jsonschema:"start of the local part, 1 to 64 letters, digits or underscores; default random"`
	ExpiresAt   string `json:"expires_at,omitempty" jsonschema:"time after which the address stops receiving mail, RFC 3339; default never"`
}

func (a *Adapter) createAddressTool() server.Tool {
	spec := server.ToolSpec{
		Name:        "mail_create_address",
		Description: createAddressDescription,
		Toolset:     toolsetAddresses,
		Write:       true,
		Shape: func(t *mcp.Tool) {
			s := server.SchemaFor[createAddressIn]()
			s.Properties["prefix"].Pattern = prefixPattern
			t.InputSchema = s
		},
	}
	return addTool(a, spec, a.createAddress)
}

func (a *Adapter) createAddress(ctx context.Context, c *call, in createAddressIn) (MaskedAddress, error) {
	var zero MaskedAddress
	description := strings.TrimSpace(in.Description)
	if description == "" {
		return zero, tools.Invalid("description is required")
	}
	if in.Prefix != "" && !prefixRE.MatchString(in.Prefix) {
		return zero, tools.Invalid(prefixMessage)
	}
	m := stalwart.MaskedEmail{
		Description: clientPrefix(c.client) + " " + description,
		ForDomain:   in.ForDomain,
		EmailPrefix: in.Prefix,
	}
	if in.ExpiresAt != "" {
		at, err := time.Parse(time.RFC3339, in.ExpiresAt)
		if err != nil {
			return zero, tools.Invalid("expires_at must be an RFC 3339 time, such as 2027-01-01T00:00:00Z")
		}
		m.ExpiresAt = &at
	}
	var created stalwart.MaskedEmail
	err := c.run(ctx, stalwart.Capability, func(ctx context.Context, t target, d stalwart.Doer) (err error) {
		created, err = stalwart.Create(ctx, d, t.AccountID, m)
		return inMethod("x:MaskedEmail/set", err)
	})
	if err != nil {
		return zero, err
	}
	return newMaskedAddress(created), nil
}

// clientPrefix is the start of the description of an address that the Client
// created. mail_disable_address compares it to find the owner.
func clientPrefix(client string) string { return "[" + client + "]" }

type disableAddressIn struct {
	Common
	ID string `json:"id" jsonschema:"id of a Masked address that your Client created, from mail_list_addresses"`
}

func (a *Adapter) disableAddressTool() server.Tool {
	spec := server.ToolSpec{
		Name:        "mail_disable_address",
		Description: disableAddressDescription,
		Toolset:     toolsetAddresses,
		Write:       true,
		Destructive: true,
		Idempotent:  true,
	}
	return addTool(a, spec, a.disableAddress)
}

// disableAddress gets the addresses first, because it disables only an address
// that the calling Client created.
func (a *Adapter) disableAddress(ctx context.Context, c *call, in disableAddressIn) (MaskedAddress, error) {
	var zero MaskedAddress
	if in.ID == "" {
		return zero, tools.Invalid("id is required")
	}
	var found stalwart.MaskedEmail
	err := c.run(ctx, stalwart.Capability, func(ctx context.Context, t target, d stalwart.Doer) error {
		list, err := stalwart.GetAll(ctx, d, t.AccountID)
		if err != nil {
			return inMethod("x:MaskedEmail/get", err)
		}
		for _, m := range list {
			if m.ID == in.ID {
				found = m
				return nil
			}
		}
		return &tools.Error{Code: tools.CodeNotFound, Msg: "address " + in.ID}
	})
	if err != nil {
		return zero, err
	}
	if !strings.HasPrefix(found.Description, clientPrefix(c.client)) {
		return zero, &tools.Error{Code: tools.CodeOutsideGrant, Msg: fmt.Sprintf("address %s belongs to another Client", in.ID)}
	}
	err = c.run(ctx, stalwart.Capability, func(ctx context.Context, t target, d stalwart.Doer) error {
		return inMethod("x:MaskedEmail/set", stalwart.SetEnable(ctx, d, t.AccountID, in.ID, false))
	})
	if se, ok := errors.AsType[*stalwart.SetError](err); ok && se.Type == "notFound" {
		return zero, &tools.Error{Code: tools.CodeNotFound, Msg: "address " + in.ID, Err: err}
	}
	if err != nil {
		return zero, err
	}
	found.Enable = false
	return newMaskedAddress(found), nil
}
