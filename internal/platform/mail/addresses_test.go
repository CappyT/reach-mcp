package mail

import (
	"encoding/json"
	"slices"
	"strings"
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

func TestCreateAddressStoresTheClientInTheDescription(t *testing.T) {
	f := newAddressesFixture(t)
	got := callOK[MaskedAddress](t, f, "mail_create_address", map[string]any{
		"description": "newsletter signup", "for_domain": "https://example.com",
		"prefix": "golang", "expires_at": "2027-01-01T00:00:00Z",
	})
	stored := f.srv.Masked()
	if len(stored) != 1 {
		t.Fatalf("stored = %+v", stored)
	}
	if stored[0].Description != "[watcher] newsletter signup" || stored[0].ForDomain != "https://example.com" || !stored[0].Enable {
		t.Errorf("stored = %+v", stored[0])
	}
	if got.Description != "[watcher] newsletter signup" || got.ID != stored[0].ID || got.Email != stored[0].Email ||
		!got.Enabled || got.ForDomain != "https://example.com" || got.ExpiresAt != "2027-01-01T00:00:00Z" {
		t.Errorf("got = %+v", got)
	}
	if !strings.HasPrefix(got.Email, "golang.") || !strings.HasSuffix(got.Email, "@example.test") {
		t.Errorf("email = %q", got.Email)
	}
	if f.srv.APIRequests() != 1 {
		t.Errorf("%d requests", f.srv.APIRequests())
	}
}

func TestCreateAddressNamesTheCallingClient(t *testing.T) {
	f := newAddressesFixture(t)
	f.connect(t, "opencode", "addresses")
	got := callOK[MaskedAddress](t, f, "mail_create_address", map[string]any{"description": "shop"})
	if got.Description != "[opencode] shop" {
		t.Errorf("description = %q", got.Description)
	}
}

func TestCreateAddressFailsOverQuota(t *testing.T) {
	f := newAddressesFixture(t)
	f.srv.SetMaskedQuota(1)
	f.srv.AddMasked(jmaptest.Masked{Email: "x.1@example.test", Description: "old", Enable: false})
	text, failed := f.callTool(t, "mail_create_address", map[string]any{"description": "new"})
	want := "upstream: masked address quota reached; disabled addresses still count. The Owner removes old ones in the Stalwart WebUI."
	if !failed || text != want {
		t.Fatalf("got %v %q", failed, text)
	}
	if len(f.srv.Masked()) != 1 {
		t.Fatal("an address was created")
	}
}

func TestCreateAddressRefusesABadPrefix(t *testing.T) {
	f := newAddressesFixture(t)
	for _, prefix := range []string{"_x", "has space", "dot.ted", "ünï", strings.Repeat("a", 65)} {
		text, failed := f.callTool(t, "mail_create_address", map[string]any{"description": "x", "prefix": prefix})
		if !failed {
			t.Errorf("prefix %q: no error, text %q", prefix, text)
		}
		_, err := f.a.createAddress(t.Context(), f.call("mail_create_address"), createAddressIn{Description: "x", Prefix: prefix})
		want := "invalid_argument: prefix must be 1 to 64 letters, digits or underscores, not starting with an underscore"
		if err == nil || err.Error() != want {
			t.Errorf("prefix %q: handler error %v", prefix, err)
		}
	}
	if f.srv.APIRequests() != 0 {
		t.Errorf("a bad prefix sent %d requests", f.srv.APIRequests())
	}
	callOK[MaskedAddress](t, f, "mail_create_address", map[string]any{"description": "x", "prefix": "A_1"})
	callOK[MaskedAddress](t, f, "mail_create_address", map[string]any{"description": "x", "prefix": strings.Repeat("a", 64)})
}

func TestCreateAddressRefusesBadArguments(t *testing.T) {
	f := newAddressesFixture(t)
	for name, args := range map[string]map[string]any{
		"no description":    {},
		"blank description": {"description": "  "},
		"bad expiry":        {"description": "x", "expires_at": "next week"},
	} {
		text, failed := f.callTool(t, "mail_create_address", args)
		if !failed {
			t.Errorf("%s: no error, text %q", name, text)
		}
	}
	_, err := f.a.createAddress(t.Context(), f.call("mail_create_address"), createAddressIn{Description: "x", ExpiresAt: "next week"})
	if err == nil || !strings.HasPrefix(err.Error(), "invalid_argument: expires_at must be an RFC 3339 time") {
		t.Errorf("err = %v", err)
	}
}

func TestCreateAddressToolSchemaAndGuidance(t *testing.T) {
	f := newAddressesFixture(t)
	res, err := f.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range res.Tools {
		if tool.Name != "mail_create_address" {
			continue
		}
		found = true
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(schema), `"pattern":"^[A-Za-z0-9][A-Za-z0-9_]{0,63}$"`) || !strings.Contains(string(schema), `"required":["description"]`) {
			t.Errorf("schema = %s", schema)
		}
		a := tool.Annotations
		if a.ReadOnlyHint || a.DestructiveHint == nil || *a.DestructiveHint || a.IdempotentHint || a.OpenWorldHint == nil || !*a.OpenWorldHint {
			t.Errorf("annotations = %+v", a)
		}
		for _, want := range []string{"mail_list_addresses", "reuse an address that you made for the same site", "Masked address for a site that you do not trust", "Plus address with the site name as tag"} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("the description lacks %q:\n%s", want, tool.Description)
			}
		}
	}
	if !found {
		t.Fatal("tools/list lacks mail_create_address")
	}
}

func TestDisableAddressOfTheCallingClient(t *testing.T) {
	f := newAddressesFixture(t)
	created := callOK[MaskedAddress](t, f, "mail_create_address", map[string]any{"description": "shop"})
	before := f.srv.APIRequests()
	got := callOK[MaskedAddress](t, f, "mail_disable_address", map[string]any{"id": created.ID})
	if got.ID != created.ID || got.Enabled || got.Email != created.Email {
		t.Errorf("got = %+v", got)
	}
	if stored := f.srv.Masked(); len(stored) != 1 || stored[0].Enable {
		t.Errorf("stored = %+v", stored)
	}
	if n := f.srv.APIRequests() - before; n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
	list := callOK[listAddressesOut](t, f, "mail_list_addresses", nil)
	if list.Enabled != 0 || list.Disabled != 1 || list.Addresses[0].Enabled {
		t.Errorf("list = %+v", list)
	}
}

func TestDisableAddressOfAnotherClientChangesNothing(t *testing.T) {
	f := newAddressesFixture(t)
	id := f.srv.AddMasked(jmaptest.Masked{Email: "a.1@example.test", Description: "[watcher] shop", Enable: true})
	f.connect(t, "opencode", "addresses")
	before := f.srv.APIRequests()
	text, failed := f.callTool(t, "mail_disable_address", map[string]any{"id": id})
	if !failed || text != "outside_grant: address "+id+" belongs to another Client" {
		t.Fatalf("got %v %q", failed, text)
	}
	if !f.srv.Masked()[0].Enable {
		t.Error("the address was disabled")
	}
	if n := f.srv.APIRequests() - before; n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestDisableAddressDoesNotConfuseClientNames(t *testing.T) {
	f := newAddressesFixture(t)
	id := f.srv.AddMasked(jmaptest.Masked{Email: "a.1@example.test", Description: "[watcher-two] shop", Enable: true})
	text, failed := f.callTool(t, "mail_disable_address", map[string]any{"id": id})
	if !failed || !strings.HasPrefix(text, "outside_grant: ") {
		t.Fatalf("got %v %q", failed, text)
	}
}

func TestDisableAddressThatIsAlreadyDisabled(t *testing.T) {
	f := newAddressesFixture(t)
	id := f.srv.AddMasked(jmaptest.Masked{Email: "a.1@example.test", Description: "[watcher] shop", Enable: false})
	got := callOK[MaskedAddress](t, f, "mail_disable_address", map[string]any{"id": id})
	if got.Enabled || f.srv.Masked()[0].Enable {
		t.Errorf("got = %+v", got)
	}
}

func TestDisableAddressWithAnUnknownID(t *testing.T) {
	f := newAddressesFixture(t)
	f.srv.AddMasked(jmaptest.Masked{Email: "a.1@example.test", Description: "[watcher] shop", Enable: true})
	text, failed := f.callTool(t, "mail_disable_address", map[string]any{"id": "nope"})
	if !failed || text != "not_found: address nope" {
		t.Fatalf("got %v %q", failed, text)
	}
	if text, failed := f.callTool(t, "mail_disable_address", map[string]any{}); !failed {
		t.Fatalf("no error without an id: %q", text)
	}
}

func TestDisableAddressAnnotations(t *testing.T) {
	f := newAddressesFixture(t)
	res, err := f.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		a := tool.Annotations
		switch tool.Name {
		case "mail_disable_address":
			if a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint || !a.IdempotentHint || a.OpenWorldHint == nil || !*a.OpenWorldHint {
				t.Errorf("mail_disable_address annotations = %+v", a)
			}
		case "mail_list_addresses", "mail_search", "mail_get_messages":
			if !a.ReadOnlyHint || a.OpenWorldHint == nil || !*a.OpenWorldHint {
				t.Errorf("%s annotations = %+v", tool.Name, a)
			}
		}
	}
}

func TestAddressToolsNeedTheAddressesToolset(t *testing.T) {
	names := func(f *mcpFixture) []string {
		res, err := f.cs.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, tool := range res.Tools {
			out = append(out, tool.Name)
		}
		slices.Sort(out)
		return out
	}
	readOnly := newMCPFixture(t, nil, "read")
	if got, want := names(readOnly), []string{"mail_get_messages", "mail_search"}; !slices.Equal(got, want) {
		t.Errorf("read only: tools = %v, want %v", got, want)
	}
	both := newAddressesFixture(t)
	want := []string{"mail_create_address", "mail_disable_address", "mail_get_messages", "mail_list_addresses", "mail_search"}
	if got := names(both); !slices.Equal(got, want) {
		t.Errorf("read and addresses: tools = %v, want %v", got, want)
	}
	only := newMCPFixture(t, nil, "addresses")
	if got, want := names(only), []string{"mail_create_address", "mail_disable_address", "mail_list_addresses"}; !slices.Equal(got, want) {
		t.Errorf("addresses only: tools = %v, want %v", got, want)
	}
}
