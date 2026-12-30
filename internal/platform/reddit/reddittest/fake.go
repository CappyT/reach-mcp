// Package reddittest serves a fake Reddit auth API and GraphQL endpoint for
// the adapter tests. It never reaches the network.
package reddittest

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CappyT/go-reddit"
	"github.com/CappyT/go-reddit/auth"
	"github.com/CappyT/go-reddit/transport"
)

// whoami is the operation users.Whoami sends.
const whoami = "GetRedditorIdAndUsername"

// Response is a canned answer. A zero Status means 200.
type Response struct {
	Status int
	Header http.Header
	Body   string
}

// Fake is a running fake Reddit. Its methods are safe for concurrent use.
type Fake struct {
	srv *httptest.Server

	mu sync.Mutex
	// cookieUsers maps a reddit_session value to its user. Unknown cookies
	// are rejected with HTTP 401.
	cookieUsers map[string]string
	// tokenUsers maps each minted access token to its user.
	tokenUsers map[string]string
	mint       *Response
	subject    string
	ttl        time.Duration
	ops        map[string]Response
	queued     map[string][]Response
	lastVars   map[string]json.RawMessage
	header     http.Header
	requests   int
	mints      int
	opCalls    map[string]int
	lastCookie string
	// chat holds the answers of the chat host, keyed "METHOD path".
	chat     map[string]Response
	chatBody string
}

// New starts a fake Reddit that stops when the test ends.
func New(t testing.TB) *Fake {
	t.Helper()
	f := &Fake{
		cookieUsers: map[string]string{},
		tokenUsers:  map[string]string{},
		subject:     auth.SubjectUser,
		ttl:         24 * time.Hour,
		ops:         map[string]Response{},
		queued:      map[string][]Response{},
		lastVars:    map[string]json.RawMessage{},
		opCalls:     map[string]int{},
		chat:        map[string]Response{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/v2/oauth/access-token/session", f.handleMint)
	mux.HandleFunc("POST /gql", f.handleGQL)
	mux.HandleFunc("/_matrix/", func(w http.ResponseWriter, r *http.Request) {
		f.count()
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		// A sent message ends its path with a random transaction id.
		path := r.URL.Path
		if i := strings.Index(path, "/$local."); i > 0 {
			path = path[:i]
		}
		canned, ok := f.chat[r.Method+" "+path]
		if r.Method == http.MethodPut {
			f.chatBody = string(body)
		}
		f.mu.Unlock()
		if !ok {
			canned = Response{Status: http.StatusForbidden, Body: `{"errcode":"M_FORBIDDEN"}`}
		}
		write(w, canned)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.count()
		t.Errorf("reddittest: unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// Options wires a go-reddit Client to the fake.
func (f *Fake) Options() []reddit.Option {
	return []reddit.Option{
		reddit.WithHTTPClient(&http.Client{Transport: chatRewriter{host: f.srv.Listener.Addr().String(), next: f.srv.Client().Transport}}),
		reddit.WithAuthBaseURL(f.srv.URL + "/auth/"),
		reddit.WithGQLURL(f.srv.URL + "/gql"),
	}
}

// chatRewriter sends the requests of the chat host to the fake.
type chatRewriter struct {
	host string
	next http.RoundTripper
}

func (c chatRewriter) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == transport.MatrixHost {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host, r.Host = "http", c.host, c.host
	}
	return c.next.RoundTrip(r)
}

// SetChat makes the chat host answer r to a request of method on path, where
// path has no transaction id. Any other request gets M_FORBIDDEN.
func (f *Fake) SetChat(method, path string, r Response) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chat[method+" "+path] = r
}

// ChatBody returns the body of the last message that was sent, as sent.
func (f *Fake) ChatBody() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chatBody
}

// SetCookieUser makes the reddit_session value cookie belong to user.
func (f *Fake) SetCookieUser(cookie, user string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cookieUsers[cookie] = user
}

// SetMint makes every token mint answer r. Nil restores the normal mint.
func (f *Fake) SetMint(r *Response) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mint = r
}

// SetSubject sets the JWT sub claim of minted tokens. The default is "user".
func (f *Fake) SetSubject(sub string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subject = sub
}

// SetTokenTTL sets the lifetime of minted tokens. The default is 24 h. A TTL
// under go-reddit's 1 h refresh window makes every Session use mint again.
func (f *Fake) SetTokenTTL(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ttl = d
}

// SetOperation makes the GraphQL operation name answer r. Without a
// response, GetRedditorIdAndUsername answers the user behind the bearer token
// and any other operation answers a GraphQL error.
func (f *Fake) SetOperation(name string, r Response) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops[name] = r
}

// QueueOperation makes the next call of operation name answer r, before any
// response that SetOperation set. Queued responses answer in order, once each.
func (f *Fake) QueueOperation(name string, r Response) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queued[name] = append(f.queued[name], r)
}

// LastVariables returns the GraphQL variables of the last call of operation
// name, as sent.
func (f *Fake) LastVariables(name string) json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastVars[name]
}

// SetHeader adds h, such as x-ratelimit-* headers, to every response.
func (f *Fake) SetHeader(h http.Header) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.header = h.Clone()
}

// Requests returns the number of requests the fake received.
func (f *Fake) Requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

// Mints returns the number of token mints the fake received.
func (f *Fake) Mints() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mints
}

// Calls returns the number of calls of a GraphQL operation.
func (f *Fake) Calls(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opCalls[op]
}

// LastCookie returns the reddit_session value of the last token mint.
func (f *Fake) LastCookie() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastCookie
}

func (f *Fake) count() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
}

func (f *Fake) writeHeader(w http.ResponseWriter, extra http.Header) {
	f.mu.Lock()
	h := f.header
	f.mu.Unlock()
	maps.Copy(w.Header(), h)
	maps.Copy(w.Header(), extra)
}

func write(w http.ResponseWriter, r Response) {
	w.WriteHeader(cmp.Or(r.Status, http.StatusOK))
	io.WriteString(w, r.Body)
}

func (f *Fake) handleMint(w http.ResponseWriter, r *http.Request) {
	cookie, _ := r.Cookie(auth.SessionCookieName)
	f.mu.Lock()
	f.requests++
	f.mints++
	canned, sub, ttl := f.mint, f.subject, f.ttl
	var user string
	if cookie != nil {
		f.lastCookie = cookie.Value
		user = f.cookieUsers[cookie.Value]
	}
	f.mu.Unlock()

	if canned != nil {
		f.writeHeader(w, canned.Header)
		write(w, *canned)
		return
	}
	f.writeHeader(w, nil)
	if user == "" {
		write(w, Response{
			Status: http.StatusUnauthorized,
			Body:   `{"error":{"code":"INVALID_SESSION_COOKIE","message":"session cookie rejected"}}`,
		})
		return
	}
	tok := jwt(sub, ttl)
	f.mu.Lock()
	f.tokenUsers[tok] = user
	f.mu.Unlock()
	w.Header().Set("x-reddit-loid", "user-loid-"+user)
	fmt.Fprintf(w, `{"access_token":%q,"expires_in":%d}`, tok, int(ttl.Seconds()))
}

func (f *Fake) handleGQL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OperationName string          `json:"operationName"`
		Variables     json.RawMessage `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	op := cmp.Or(r.Header.Get("X-APOLLO-OPERATION-NAME"), req.OperationName)

	f.mu.Lock()
	f.requests++
	f.opCalls[op]++
	f.lastVars[op] = req.Variables
	canned, ok := f.ops[op]
	if q := f.queued[op]; len(q) > 0 {
		canned, ok = q[0], true
		f.queued[op] = q[1:]
	}
	user := f.tokenUsers[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	f.mu.Unlock()

	if ok {
		f.writeHeader(w, canned.Header)
		write(w, canned)
		return
	}
	f.writeHeader(w, nil)
	switch {
	case op != whoami:
		fmt.Fprintf(w, `{"errors":[{"message":"reddittest: no response for %s"}]}`, op)
	case user == "":
		write(w, Response{
			Status: http.StatusUnauthorized,
			Body:   `{"errors":[{"message":"not authenticated","extensions":{"code":"NOT_AUTHENTICATED"}}]}`,
		})
	default:
		fmt.Fprintf(w, `{"data":{"identity":{"redditor":{"id":"t2_%s","name":%q}}}}`, strings.ToLower(user), user)
	}
}

var jwtSeq struct {
	sync.Mutex
	n int
}

// jwt returns an unsigned JWT that go-reddit's claim parser accepts. Each
// token is unique, so tokenUsers can tell users apart.
func jwt(sub string, ttl time.Duration) string {
	jwtSeq.Lock()
	jwtSeq.n++
	n := jwtSeq.n
	jwtSeq.Unlock()
	enc := base64.RawURLEncoding.EncodeToString
	payload, _ := json.Marshal(map[string]any{
		"sub": sub,
		"exp": time.Now().Add(ttl).Unix(),
		"iat": time.Now().Unix(),
		"jti": fmt.Sprintf("jti-%d", n),
		"cid": auth.ClientID,
		"aid": "t2_1w72",
	})
	return enc([]byte(`{"alg":"RS256"}`)) + "." + enc(payload) + ".sig"
}
