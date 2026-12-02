package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const amazonSection = `amazon:
  accounts:
    - name: it
      marketplace: IT`

func TestServeWithAmazonListsTheToolsAndTheAccount(t *testing.T) {
	h := startServeWith(t, serveSetup{amazon: amazonSection, accounts: "[amazon/it]"})
	res, err := h.connect(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if want := []string{"amazon_get_product", "amazon_search"}; !slices.Equal(names, want) {
		t.Errorf("tools/list = %v, want %v", names, want)
	}

	var out strings.Builder
	if err := runAccountList(t.Context(), accountListOptions{AdminSocket: h.socket}, &out); err != nil {
		t.Fatal(err)
	}
	var rows []struct{ Platform, Name string }
	if err := json.Unmarshal([]byte(out.String()), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Platform != "amazon" || rows[0].Name != "it" {
		t.Errorf("account list = %s", out.String())
	}
}

func TestServeWithoutAmazonBuildsNoAmazonAdapter(t *testing.T) {
	h := startServe(t)
	var out strings.Builder
	if err := runAccountList(t.Context(), accountListOptions{AdminSocket: h.socket}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "amazon") {
		t.Errorf("account list shows an amazon row:\n%s", out.String())
	}
	res, err := h.connect(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if strings.HasPrefix(tool.Name, "amazon_") {
			t.Errorf("tools/list holds %s", tool.Name)
		}
	}
}
