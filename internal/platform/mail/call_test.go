package mail

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CappyT/go-jmap/jmap"
	"github.com/CappyT/go-jmap/jmaptest"
	"github.com/CappyT/go-jmap/mail"
	"github.com/CappyT/go-jmap/stalwart"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// mailboxes sends one Mailbox/get through run and returns the role names.
func mailboxes(ctx context.Context, c *call) ([]string, error) {
	var roles []string
	err := c.run(ctx, mail.Capability, func(ctx context.Context, tg target, d stalwart.Doer) error {
		r := &jmap.Request{}
		id := mail.AddMailboxGet(r, tg.AccountID)
		resp, err := d.Do(ctx, r)
		if err != nil {
			return err
		}
		var out mail.MailboxGetResult
		if err := resp.Decode(id, &out); err != nil {
			return err
		}
		for _, m := range out.List {
			roles = append(roles, m.Role)
		}
		return nil
	})
	return roles, err
}

func TestRunSendsOneRequest(t *testing.T) {
	f := newFixture(t, nil, nil)
	roles, err := mailboxes(t.Context(), f.call("mail_search"))
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 3 {
		t.Fatalf("roles = %v", roles)
	}
	if f.srv.SessionRequests() != 1 || f.srv.APIRequests() != 1 {
		t.Fatalf("session requests %d, api requests %d", f.srv.SessionRequests(), f.srv.APIRequests())
	}
	if _, err := mailboxes(t.Context(), f.call("mail_search")); err != nil {
		t.Fatal(err)
	}
	if f.srv.SessionRequests() != 1 {
		t.Fatalf("the second run fetched the session again: %d", f.srv.SessionRequests())
	}
}

func TestRunRefusesAKeyOfAnotherStalwartAccount(t *testing.T) {
	f := newFixture(t, nil, nil)
	f.srv.UpdateSession(func(c *jmaptest.SessionConfig) { c.Username = "owner@example.test" })
	for range 2 {
		_, err := mailboxes(t.Context(), f.call("mail_search"))
		te, ok := errors.AsType[*tools.Error](err)
		if !ok || te.Code != tools.CodeInternal {
			t.Fatalf("err = %v", err)
		}
		want := `internal: mail account "agents" has a key of owner@example.test`
		if te.Error() != want {
			t.Fatalf("err = %q, want %q", te.Error(), want)
		}
	}
	if f.srv.APIRequests() != 0 {
		t.Fatalf("api requests = %d", f.srv.APIRequests())
	}
}

func TestRunComparesTheAddressIgnoringCase(t *testing.T) {
	f := newFixture(t, nil, nil)
	f.srv.UpdateSession(func(c *jmaptest.SessionConfig) { c.Username = strings.ToUpper(jmaptest.DefaultUsername) })
	if _, err := mailboxes(t.Context(), f.call("mail_search")); err != nil {
		t.Fatal(err)
	}
}

func TestRunFailsWhenTheSessionLacksTheCapability(t *testing.T) {
	f := newFixture(t, nil, nil)
	f.srv.UpdateSession(func(c *jmaptest.SessionConfig) { c.Capabilities = []string{jmaptest.CapMail} })
	err := f.call("mail_list_addresses").run(t.Context(), stalwart.Capability, func(context.Context, target, stalwart.Doer) error {
		t.Fatal("fn ran")
		return nil
	})
	if te, ok := errors.AsType[*tools.Error](err); !ok || te.Code != tools.CodeInternal {
		t.Fatalf("err = %v", err)
	}
}

func TestRunWaitForASlotEndsAtTheDeadline(t *testing.T) {
	f := newFixture(t, nil, nil)
	f.srv.UpdateSession(func(c *jmaptest.SessionConfig) { c.MaxConcurrentRequests = 1 })
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- f.call("mail_search").run(t.Context(), mail.Capability, func(context.Context, target, stalwart.Doer) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := f.call("mail_search").run(ctx, mail.Capability, func(context.Context, target, stalwart.Doer) error {
		t.Fatal("fn ran without a slot")
		return nil
	})
	te, ok := errors.AsType[*tools.Error](err)
	if !ok || te.Error() != "rate_limited: the call deadline ended while waiting for a free Stalwart connection" {
		t.Fatalf("err = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := mailboxes(t.Context(), f.call("mail_search")); err != nil {
		t.Fatalf("the slot was not released: %v", err)
	}
}

func TestRunWritesOneDebugLine(t *testing.T) {
	f := newFixture(t, nil, nil)
	if _, err := mailboxes(t.Context(), f.call("mail_search")); err != nil {
		t.Fatal(err)
	}
	f.srv.FailNext(429, "5")
	if _, err := mailboxes(t.Context(), f.call("mail_get_messages")); err == nil {
		t.Fatal("no error")
	}
	var lines []map[string]any
	for _, rec := range logRecords(t, f.logs) {
		if rec["msg"] == "mail call" {
			lines = append(lines, rec)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("%d mail call lines: %v", len(lines), lines)
	}
	check := func(rec map[string]any, op string, ok, limited bool) {
		t.Helper()
		if rec["level"] != "DEBUG" || rec["account"] != "agents" || rec["op"] != op || rec["ok"] != ok || rec["rate_limited"] != limited {
			t.Errorf("line = %v", rec)
		}
		if len(rec) != 7 {
			t.Errorf("line has extra fields: %v", rec)
		}
	}
	check(lines[0], "mail_search", true, false)
	check(lines[1], "mail_get_messages", false, true)
	if strings.Contains(f.logs.String(), jmaptest.DefaultToken) {
		t.Error("the log holds the API key")
	}
}

func TestNewAdapterRefusesAMissingKey(t *testing.T) {
	srv := jmaptest.New(t)
	_, err := NewAdapter(testMail(srv), testLimits(), map[string]string{testAccount: ""}, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), `"agents"`) || !strings.Contains(err.Error(), "MAIL_API_KEY") {
		t.Fatalf("err = %v", err)
	}
}

type countingTransport struct{ n atomic.Int64 }

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return http.DefaultTransport.RoundTrip(r)
}

func TestRejectedKeySendsOneRequestWhenCallsAreQueued(t *testing.T) {
	for name, tc := range map[string]struct {
		burst int
		slots int
	}{
		"waiting for a token": {burst: 1, slots: 4},
		"waiting for a slot":  {burst: 100, slots: 1},
	} {
		t.Run(name, func(t *testing.T) {
			srv := jmaptest.New(t)
			srv.UpdateSession(func(c *jmaptest.SessionConfig) { c.MaxConcurrentRequests = tc.slots })
			limits := testLimits()
			limits.RatePerMinute, limits.Burst, limits.MaxWait = 600, tc.burst, 10*time.Second
			transport := &countingTransport{}
			a, err := NewAdapter(testMail(srv), limits, map[string]string{testAccount: jmaptest.DefaultToken},
				&http.Client{Transport: transport}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			newCall := func() *call { return &call{a: a, acct: a.accounts[testAccount], client: testClient, op: "mail_search"} }
			if _, err := mailboxes(t.Context(), newCall()); err != nil {
				t.Fatal(err)
			}
			srv.SetToken("revoked")
			before := transport.n.Load()
			var wg sync.WaitGroup
			errs := make([]error, 4)
			for i := range errs {
				wg.Go(func() { _, errs[i] = mailboxes(t.Context(), newCall()) })
			}
			wg.Wait()
			if n := transport.n.Load() - before; n != 1 {
				t.Errorf("%d requests reached the server after the key was revoked, want 1", n)
			}
			rejected := 0
			for i, err := range errs {
				if errors.Is(err, jmap.ErrUnauthorized) {
					rejected++
				} else if te, ok := errors.AsType[*tools.Error](err); !ok || te.Code != tools.CodeNeedsImport {
					t.Errorf("call %d: err = %v", i, err)
				}
			}
			if rejected != 1 {
				t.Errorf("%d calls got the 401, want 1", rejected)
			}
		})
	}
}

func TestRunWaitForASlotEndsWithTheContextErrorOnCancel(t *testing.T) {
	f := newFixture(t, nil, nil)
	f.srv.UpdateSession(func(c *jmaptest.SessionConfig) { c.MaxConcurrentRequests = 1 })
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- f.call("mail_search").run(t.Context(), mail.Capability, func(context.Context, target, stalwart.Doer) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := f.call("mail_search").run(ctx, mail.Capability, func(context.Context, target, stalwart.Doer) error {
		t.Fatal("fn ran without a slot")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := errors.AsType[*tools.Error](err); ok {
		t.Fatalf("a cancel got a coded error: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
