package mail

import (
	"testing"
	"time"

	"github.com/CappyT/go-jmap/jmaptest"
)

func newAddressesFixture(t *testing.T) *mcpFixture {
	t.Helper()
	return newMCPFixture(t, nil, "read", "addresses")
}

func TestListAddressesCountsEnabledAndDisabled(t *testing.T) {
	f := newAddressesFixture(t)
	expires := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	f.srv.AddMasked(jmaptest.Masked{Email: "a.1@example.test", Description: "[watcher] shop", ForDomain: "https://shop.example", Enable: true, ExpiresAt: &expires})
	f.srv.AddMasked(jmaptest.Masked{Email: "b.2@example.test", Description: "[opencode] news", Enable: false})
	f.srv.AddMasked(jmaptest.Masked{Email: "c.3@example.test", Description: "[watcher] other", Enable: true})
	out := callOK[listAddressesOut](t, f, "mail_list_addresses", nil)
	if out.OwnAddress != "agents@example.test" || out.PlusAddress != "agents+<tag>@example.test" {
		t.Errorf("own %q, plus %q", out.OwnAddress, out.PlusAddress)
	}
	if out.Enabled != 2 || out.Disabled != 1 || out.Max != 50 || len(out.Addresses) != 3 {
		t.Fatalf("out = %+v", out)
	}
	first := out.Addresses[0]
	if first.Email != "a.1@example.test" || !first.Enabled || first.Description != "[watcher] shop" ||
		first.ForDomain != "https://shop.example" || first.ExpiresAt != "2027-01-01T00:00:00Z" || first.CreatedAt == "" || first.ID == "" {
		t.Errorf("first = %+v", first)
	}
	if second := out.Addresses[1]; second.Enabled || second.ExpiresAt != "" {
		t.Errorf("second = %+v", second)
	}
}

func TestListAddressesOfAnAccountWithoutAddresses(t *testing.T) {
	f := newAddressesFixture(t)
	out := callOK[listAddressesOut](t, f, "mail_list_addresses", nil)
	if out.Enabled != 0 || out.Disabled != 0 || out.Addresses == nil {
		t.Fatalf("out = %+v", out)
	}
}
