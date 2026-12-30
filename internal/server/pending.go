package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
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
		Args: string(args), Summary: pre.text, ExpiresAt: a.now().Add(pendingLife),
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

// push sends w to the ntfy topic. A text that does not fit gets no Approve
// button: the Owner opens the page and sees all of it first.
func (a *Approvals) push(ctx context.Context, w *store.PendingWrite, token string) error {
	page := strings.TrimRight(a.cfg.PublicURL, "/") + "/approvals/" + token
	text, cut := w.Summary, false
	if len(text) > pushText {
		// A character has at most four bytes.
		text, _ = tools.Cut(text, pushText/4)
		text, cut = text+"\n\n[cut: open the page to read all of it]", true
	}
	actions := []ntfyAction{{Action: "view", Label: "Open", URL: page}}
	if !cut {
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
	return t.run(ctx, g, raw)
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

//go:embed approval.html
var approvalHTML string

var approvalPage = template.Must(template.New("approval").Parse(approvalHTML))

// register adds the page of the Owner to mux. GET changes nothing, because a
// link preview fetches it too.
func (a *Approvals) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /approvals/{token}", func(w http.ResponseWriter, r *http.Request) {
		pw, err := a.db.PendingWriteByToken(r.Context(), tokenHash(r.PathValue("token")), a.now())
		a.render(w, r, http.StatusOK, pw, err)
	})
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

func (a *Approvals) render(w http.ResponseWriter, r *http.Request, status int, pw *store.PendingWrite, err error) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	switch {
	case errors.Is(err, store.ErrNoWrite):
		http.Error(w, "no such write", http.StatusNotFound)
		return
	case err != nil:
		a.logger.LogAttrs(r.Context(), slog.LevelError, "approval page failed", slog.String("error", err.Error()))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := approvalPage.Execute(w, map[string]any{
		"Write": pw, "Pending": pw.Status == store.WritePending, "Token": r.PathValue("token"),
	}); err != nil {
		a.logger.LogAttrs(r.Context(), slog.LevelWarn, "approval page not sent", slog.String("error", err.Error()))
	}
}
