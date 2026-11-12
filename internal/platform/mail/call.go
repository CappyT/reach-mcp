package mail

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/CappyT/go-jmap/jmap"
	"github.com/CappyT/go-jmap/stalwart"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// call is one tool call as one Account. A tool handler runs its JMAP
// requests, one run each, one after the other.
type call struct {
	a      *Adapter
	acct   *account
	client string
	op     string
}

// target is what a request function learns from the session: the JMAP account
// id of the capability that run was asked for, and the session itself.
type target struct {
	AccountID string
	Session   *jmap.Session
}

// run sends one JMAP request through the Account's throttle. fn must call
// d.Do once. The order is: throttle token, cached session, address check,
// JMAP account id of capability, a free connection slot, fn.
func (c *call) run(ctx context.Context, capability string, fn func(ctx context.Context, t target, d stalwart.Doer) error) error {
	acct := c.acct
	if err := acct.rejectedError(); err != nil {
		return err
	}
	return c.a.throttle.Do(ctx, acct.name, func(ctx context.Context) (err error) {
		defer func() { c.logCall(ctx, err) }()
		// A call that waited for its token or its slot may start after another
		// call got the 401, so it checks the mark again before it sends.
		if err := acct.rejectedError(); err != nil {
			return err
		}
		err = c.send(ctx, capability, fn)
		c.markIfRejected(ctx, err)
		return err
	})
}

// markIfRejected sets the rejected-key mark when err is the 401 of Stalwart.
func (c *call) markIfRejected(ctx context.Context, err error) {
	if errors.Is(err, jmap.ErrUnauthorized) {
		c.a.markRejected(ctx, c.acct)
	}
}

// send runs the steps of run that follow the throttle token. It sets the mark
// before it frees the slot, so the next call in line sees it.
func (c *call) send(ctx context.Context, capability string, fn func(ctx context.Context, t target, d stalwart.Doer) error) error {
	acct := c.acct
	sess, err := acct.client.Session(ctx)
	if err != nil {
		return err
	}
	if !strings.EqualFold(sess.Username, acct.address) {
		return &tools.Error{Code: tools.CodeInternal, Msg: fmt.Sprintf("mail account %q has a key of %s", acct.name, sess.Username)}
	}
	id := sess.PrimaryAccounts[capability]
	if id == "" {
		return &tools.Error{Code: tools.CodeInternal, Msg: fmt.Sprintf("mail account %q: the session offers no %s", acct.name, capability)}
	}
	if err := acct.slots.acquire(ctx, sess.Core.MaxConcurrentRequests); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return &tools.Error{Code: tools.CodeRateLimited, Msg: "the call deadline ended while waiting for a free Stalwart connection", Err: err}
		}
		return err
	}
	defer acct.slots.release()
	if err := acct.rejectedError(); err != nil {
		return err
	}
	err = fn(ctx, target{AccountID: id, Session: sess}, acct.client)
	c.markIfRejected(ctx, err)
	return err
}

// logCall writes the debug line of one request, for the tuning week to count
// requests per window. It holds no message data.
func (c *call) logCall(ctx context.Context, err error) {
	if !c.a.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	c.a.logger.LogAttrs(ctx, slog.LevelDebug, "mail call",
		slog.String("account", c.acct.name),
		slog.String("op", c.op),
		slog.Bool("ok", err == nil),
		slog.Bool("rate_limited", jmap.IsRateLimited(err)))
}
