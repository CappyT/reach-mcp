package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	// pendingLife is how long a Pending write waits for the Owner.
	pendingLife = 24 * time.Hour

	// pushText is how much of a write fits in a push. ntfy turns a message
	// above 4096 bytes into an attachment.
	pushText = 3000

	pushTimeout = 10 * time.Second

	statusTool = "reach_get_pending_write"
)

// Approvals keeps the Pending writes and lets the Owner decide on them from a
// push. The push holds a link with a random token, and whoever has the link
// can decide, so the token goes to the push only and never to a Client.
type Approvals struct {
	db     *store.DB
	cfg    config.Approvals
	token  string
	http   *http.Client
	logger *slog.Logger
	now    func() time.Time
	grants map[string]*access.Grant
	tools  map[string]Tool
}

// NewApprovals builds the Approvals of clients. ntfyToken may be empty. A write
// that ran when the last server stopped gets the outcome failed.
func NewApprovals(ctx context.Context, db *store.DB, cfg config.Approvals, ntfyToken string, clients []config.Client, all []Tool, logger *slog.Logger) (*Approvals, error) {
	a := &Approvals{
		db: db, cfg: cfg, token: ntfyToken, logger: logger, now: time.Now,
		http:   &http.Client{Timeout: pushTimeout},
		grants: map[string]*access.Grant{},
		tools:  map[string]Tool{},
	}
	for _, c := range clients {
		a.grants[c.Name] = access.NewGrant(c)
	}
	for _, t := range all {
		if t.NeedsApproval {
			a.tools[t.Name] = t
		}
	}
	err := db.FailRunningWrites(ctx, tools.CodeInternal+": the server stopped during the write: it may have happened, so check before a retry")
	return a, err
}

// pictureCheck is the longest time between two looks at the clock, which can jump
// or stop while the machine sleeps.
const pictureCheck = time.Minute

// DropExpiredPictures deletes the pictures of each Pending write when it expires,
// until ctx ends. It also runs for a config without approvals, because the
// database can hold pictures from before.
func DropExpiredPictures(ctx context.Context, db *store.DB, logger *slog.Logger) {
	for {
		wait := pictureCheck
		next, err := db.DropExpiredPictures(ctx, time.Now())
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			logger.LogAttrs(ctx, slog.LevelError, "expired pictures not deleted", slog.String("error", err.Error()))
		case !next.IsZero():
			wait = min(wait, time.Until(next))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// pendingOut is the state of a Pending write as a Client sees it.
type pendingOut struct {
	ID        string          `json:"id"`
	Tool      string          `json:"tool"`
	Account   string          `json:"account"`
	Status    string          `json:"status"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	ExpiresAt string          `json:"expires_at"`
	Note      string          `json:"note,omitempty"`
}

func newPendingOut(w *store.PendingWrite) pendingOut {
	out := pendingOut{ID: w.ID, Tool: w.Tool, Account: w.Account, Status: w.Status, ExpiresAt: tools.TimeString(w.ExpiresAt)}
	switch w.Status {
	case store.WriteDone:
		out.Result = json.RawMessage(w.Result)
	case store.WriteFailed:
		out.Error = w.Result
	}
	return out
}

// submit stores the call as a Pending write and tells the Owner. A repeated
// call returns the write that already waits, without a second push.
func (a *Approvals) submit(ctx context.Context, client string, t Tool, pre preview, args json.RawMessage) (*mcp.CallToolResult, error) {
	args, err := canonical(args)
	if err != nil {
		return nil, tools.Invalid(err.Error())
	}
	internal := func(err error) error {
		return &tools.Error{Code: tools.CodeInternal, Msg: "the write could not wait for an Approval", Err: err}
	}
	token := rand.Text()
	w, added, err := a.db.AddPendingWrite(ctx, store.PendingWrite{
		ID: rand.Text()[:12], Client: client, Tool: t.Name, Account: pre.account,
		Args: string(args), Summary: pre.text, Pin: string(pre.pin), JPEGs: pre.pictures, ExpiresAt: a.now().Add(pendingLife),
	}, tokenHash(token), a.now())
	if err != nil {
		return nil, internal(err)
	}
	if added {
		if err := a.push(ctx, w, token); err != nil {
			logWrite(ctx, a.logger, "approval push failed", client, t.Name, pre.account, w.ID, err)
			if err := a.db.DropPendingWrite(context.WithoutCancel(ctx), w.ID); err != nil {
				return nil, internal(err)
			}
			return nil, &tools.Error{Code: tools.CodeUpstream, Msg: "the Owner could not be asked for an Approval: the push failed", Err: err}
		}
		logWrite(ctx, a.logger, "write waits for an approval", client, t.Name, pre.account, w.ID, nil)
	}
	out := newPendingOut(w)
	out.Note = "Not done yet: the Owner got a push to approve it. Do not repeat the call. " + statusTool + " gives the outcome."
	text, err := json.Marshal(out)
	if err != nil {
		return nil, internal(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}, StructuredContent: json.RawMessage(text)}, nil
}

// canonical makes two equal argument objects equal as text.
func canonical(args json.RawMessage) (json.RawMessage, error) {
	if len(args) == 0 {
		return json.RawMessage("{}"), nil
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

type ntfyAction struct {
	Action string `json:"action"`
	Label  string `json:"label"`
	URL    string `json:"url"`
	Method string `json:"method,omitempty"`
	Clear  bool   `json:"clear,omitempty"`
}

// push sends w to the ntfy topic. A write with pictures, or with a text that does
// not fit, gets no Approve button: the Owner opens the page and sees all of it
// first.
func (a *Approvals) push(ctx context.Context, w *store.PendingWrite, token string) error {
	page := strings.TrimRight(a.cfg.PublicURL, "/") + "/approvals/" + token
	text, cut := w.Summary, false
	if len(text) > pushText {
		// A character has at most four bytes.
		text, _ = tools.Cut(text, pushText/4)
		text, cut = text+"\n\n[cut: open the page to read all of it]", true
	}
	actions := []ntfyAction{{Action: "view", Label: "Open", URL: page}}
	if !cut && w.Pictures == 0 {
		actions = append(actions, ntfyAction{Action: "http", Label: "Approve", URL: page + "/approve", Method: http.MethodPost, Clear: true})
	}
	actions = append(actions, ntfyAction{Action: "http", Label: "Reject", URL: page + "/reject", Method: http.MethodPost, Clear: true})
	body, err := json.Marshal(map[string]any{
		"topic":   a.cfg.Ntfy.Topic,
		"title":   w.Client + " wants to write as " + w.Account,
		"message": text,
		"click":   page,
		"actions": actions,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Ntfy.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ntfy answered HTTP %d", resp.StatusCode)
	}
	return nil
}

// decide ends the Pending write of token. An approved write runs before decide
// returns, with the grant that the Client has now.
func (a *Approvals) decide(ctx context.Context, token string, approve bool) (*store.PendingWrite, error) {
	// The write must not stop halfway when the phone drops the connection.
	ctx = context.WithoutCancel(ctx)
	w, err := a.db.ClaimPendingWrite(ctx, tokenHash(token), a.now())
	if err != nil {
		return nil, err
	}
	var runErr error
	status, result := store.WriteRejected, ""
	if approve {
		var out any
		out, runErr = a.runWrite(ctx, w)
		var text []byte
		if runErr == nil {
			text, runErr = json.Marshal(out)
		}
		if status, result = store.WriteDone, string(text); runErr != nil {
			status, result = store.WriteFailed, runErr.Error()
		}
	}
	logWrite(ctx, a.logger, "write "+status, w.Client, w.Tool, w.Account, w.ID, runErr)
	w.Status, w.Result = status, result
	return w, a.db.FinishPendingWrite(ctx, w.ID, status, result)
}

func (a *Approvals) runWrite(ctx context.Context, w *store.PendingWrite) (any, error) {
	g, t := a.grants[w.Client], a.tools[w.Tool]
	if g == nil || t.run == nil || !g.AllowsTool(t.Tool) {
		return nil, fmt.Errorf("%w: the config no longer lets client %s use %s", access.ErrOutsideGrant, w.Client, w.Tool)
	}
	// The default Account of the Client can change while the write waits, and
	// the Owner approved this one.
	var args map[string]json.RawMessage
	if err := json.Unmarshal([]byte(w.Args), &args); err != nil {
		return nil, err
	}
	account, err := json.Marshal(w.Account)
	if err != nil {
		return nil, err
	}
	args["account"] = account
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	return t.run(ctx, g, raw, json.RawMessage(w.Pin))
}

type statusIn struct {
	ID string `json:"id" jsonschema:"id that the write tool returned"`
}

func (a *Approvals) addStatusTool(s *mcp.Server, client string) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        statusTool,
		Description: "Get the state of a write that waits for the Owner's Approval: pending, running, done with its result, failed with its error, rejected or expired.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in statusIn) (*mcp.CallToolResult, any, error) {
		w, err := a.db.PendingWriteOf(ctx, client, in.ID, a.now())
		if errors.Is(err, store.ErrNoWrite) {
			return nil, nil, &tools.Error{Code: tools.CodeNotFound, Msg: "no pending write with this id"}
		}
		if err != nil {
			return nil, nil, &tools.Error{Code: tools.CodeInternal, Msg: "pending writes not readable", Err: err}
		}
		return nil, newPendingOut(w), nil
	})
}

const approvalStyle = `<style>
body { font: 1rem/1.5 system-ui, sans-serif; max-width: 40rem; margin: 2rem auto; padding: 0 1rem }
pre { white-space: pre-wrap; overflow-wrap: anywhere; font: inherit; border: 1px solid; border-radius: .5rem; padding: 1rem }
form { display: inline }
button { font: inherit; padding: .6rem 1.4rem; margin-right: .5rem }
</style>
`

// approvalPage builds the page by hand, because html/template makes the linker
// keep every exported method of every reachable type. Each value of w goes
// through escapeText, and token through escapeSegment.
func approvalPage(w *store.PendingWrite, token string) string {
	status := escapeText(w.Status)
	detail := ""
	switch w.Status {
	case store.WritePending:
		action := escapeSegment(token)
		detail = `
<pre>` + escapeText(w.Summary) + `</pre>
` + pictureTags(w.Pictures, action) + `<form method="post" action="` + action + `/approve"><button>Approve</button></form>
<form method="post" action="` + action + `/reject"><button>Reject</button></form>
`
	case store.WriteFailed:
		detail = `
<pre>` + escapeText(w.Result) + `</pre>
`
	}
	return `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
<meta name="color-scheme" content="light dark">
<title>reach-mcp: ` + status + `</title>
` + approvalStyle + `<h1>` + escapeText(w.Client) + `: ` + escapeText(w.Tool) + `</h1>
<p>Account ` + escapeText(w.Account) + `. Status: ` + status + `.</p>
` + detail + `
</html>
`
}

// pictureTags shows n pictures below base, an escaped path segment.
func pictureTags(n int, base string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, `<p><img src="%s/pictures/%d" alt="Picture %d" style="max-width: 100%%; height: auto"></p>`+"\n", base, i, i)
	}
	return b.String()
}

// escapeText escapes s for a text node or a quoted attribute. A browser drops a
// NUL from text, so the Owner would not see it: U+FFFD shows it.
func escapeText(s string) string {
	return strings.ReplaceAll(html.EscapeString(s), "\x00", "\uFFFD")
}

// escapeSegment escapes s for the first path segment of a relative URL in a
// quoted attribute. url.PathEscape keeps the colon, which would end a scheme.
func escapeSegment(s string) string {
	return html.EscapeString(strings.ReplaceAll(url.PathEscape(s), ":", "%3A"))
}

// register adds the page of the Owner to mux. GET changes nothing, because a
// link preview fetches it too.
func (a *Approvals) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /approvals/{token}", func(w http.ResponseWriter, r *http.Request) {
		pw, err := a.db.PendingWriteByToken(r.Context(), tokenHash(r.PathValue("token")), a.now())
		a.render(w, r, http.StatusOK, pw, err)
	})
	mux.HandleFunc("GET /approvals/{token}/pictures/{number}", a.picture)
	for path, approve := range map[string]bool{"approve": true, "reject": false} {
		mux.HandleFunc("POST /approvals/{token}/"+path, func(w http.ResponseWriter, r *http.Request) {
			// ntfy shows a failed button only for an error status.
			status := http.StatusOK
			pw, err := a.decide(r.Context(), r.PathValue("token"), approve)
			switch {
			case errors.Is(err, store.ErrNoWrite):
				// Decided before, or expired: show the state it has.
				status = http.StatusConflict
				pw, err = a.db.PendingWriteByToken(r.Context(), tokenHash(r.PathValue("token")), a.now())
			case err == nil && pw.Status == store.WriteFailed:
				status = http.StatusBadGateway
			}
			a.render(w, r, status, pw, err)
		})
	}
}

// picture sends one picture of a Pending write that still waits.
func (a *Approvals) picture(w http.ResponseWriter, r *http.Request) {
	setPageHeaders(w)
	var jpeg []byte
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		err = store.ErrNoWrite
	} else {
		jpeg, err = a.db.PendingPicture(r.Context(), tokenHash(r.PathValue("token")), number, a.now())
	}
	if a.refused(w, r, err) {
		return
	}
	// A file that starts as a JPEG can hold HTML too.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "image/jpeg")
	if _, err := w.Write(jpeg); err != nil {
		a.logger.LogAttrs(r.Context(), slog.LevelWarn, "approval picture not sent", slog.String("error", err.Error()))
	}
}

const pagePolicy = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'"

func setPageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", pagePolicy)
}

// refused answers a request that failed with err, and reports whether it did.
func (a *Approvals) refused(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNoWrite):
		http.Error(w, "no such write", http.StatusNotFound)
	default:
		a.logger.LogAttrs(r.Context(), slog.LevelError, "approval page failed", slog.String("error", err.Error()))
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
	return true
}

func (a *Approvals) render(w http.ResponseWriter, r *http.Request, status int, pw *store.PendingWrite, err error) {
	setPageHeaders(w)
	if a.refused(w, r, err) {
		return
	}
	h := w.Header()
	if pw.Status == store.WritePending && pw.Pictures > 0 {
		h.Set("Content-Security-Policy", pagePolicy+"; img-src 'self'")
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := io.WriteString(w, approvalPage(pw, r.PathValue("token"))); err != nil {
		a.logger.LogAttrs(r.Context(), slog.LevelWarn, "approval page not sent", slog.String("error", err.Error()))
	}
}
