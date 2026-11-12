package config

import (
	"os"
	"strings"
	"testing"
)

func TestREADMEExampleParses(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(readme), "\n## Config\n")
	if !ok {
		t.Fatal("README has no Config section")
	}
	_, block, ok := strings.Cut(section, "```yaml\n")
	if !ok {
		t.Fatal("Config section has no yaml block")
	}
	block, _, ok = strings.Cut(block, "```")
	if !ok {
		t.Fatal("yaml block is not closed")
	}
	c, err := Parse(strings.NewReader(block))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Clients) != 3 {
		t.Errorf("clients = %d, want 3", len(c.Clients))
	}
	if c.Mail == nil || len(c.Mail.Accounts) != 1 {
		t.Fatalf("mail = %+v, want one Account", c.Mail)
	}
	if a := c.Mail.Accounts[0]; a.Name != "agents" || a.Address != "agents@example.test" {
		t.Errorf("mail Account = %+v, want agents with address agents@example.test", a)
	}
	if c.Limits != DefaultLimits {
		t.Errorf("limits = %+v, want the defaults %+v", c.Limits, DefaultLimits)
	}
}
