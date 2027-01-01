// Package twittertest answers the requests of go-twitter for the adapter tests.
// It never reaches the network. All names, ids and texts are invented.
package twittertest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	gotwitter "github.com/CappyT/go-twitter"
)

// Home is the operation of the home page, which go-twitter reads for the key
// that signs its requests.
const Home = "home"

// Reply is one answer of the fake X. The zero Status is 200.
type Reply struct {
	Status int
	Header http.Header
	Body   string
	// Before, when not nil, runs before the answer.
	Before func()
	// Err, when not nil, fails the request without an answer.
	Err error
}

// Request is one API request that reached the fake X.
type Request struct {
	// Op is the GraphQL operation, the REST path, or the command of an upload.
	Op string
	// Variables are the variables of a GraphQL operation or the JSON body of a
	// REST call.
	Variables map[string]any
	// Form is the form of a REST call.
	Form   url.Values
	Cookie string
	// UserAgent is the User-Agent header.
	UserAgent string
}

// Fake is the RoundTripper behind a go-twitter client. It is safe for concurrent
// use.
type Fake struct {
	t testing.TB

	mu       sync.Mutex
	replies  map[string][]Reply
	requests []Request
}

// New returns a Fake that serves the home page and its scripts only.
func New(t testing.TB) *Fake {
	return &Fake{t: t, replies: map[string][]Reply{Home: {{Body: homePage()}}}}
}

// Options points a go-twitter client at f.
func (f *Fake) Options() []gotwitter.Option {
	return []gotwitter.Option{gotwitter.WithHTTPClient(&http.Client{Transport: f})}
}

// On answers op with replies in order, and repeats the last one.
func (f *Fake) On(op string, replies ...Reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[op] = replies
}

// Sent returns the API requests. The home page and its scripts are not among
// them.
func (f *Fake) Sent() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// RoundTrip implements http.RoundTripper.
func (f *Fake) RoundTrip(r *http.Request) (*http.Response, error) {
	if script, ok := strings.CutPrefix(r.URL.Path, "/assets/"); ok {
		return answer(r, Reply{Body: scripts[script]}), nil
	}
	req := Request{Op: Home, Cookie: r.Header.Get("Cookie"), UserAgent: r.Header.Get("User-Agent")}
	if r.URL.Path != "/home" && r.URL.Path != "/" {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if err := req.read(r, body); err != nil {
			return nil, err
		}
	}
	next := f.record(req)
	if next.Before != nil {
		next.Before()
	}
	if next.Err != nil {
		return nil, next.Err
	}
	return answer(r, next), nil
}

// read takes the operation and its arguments from r.
func (req *Request) read(r *http.Request, body []byte) (err error) {
	req.Op = strings.TrimPrefix(r.URL.Path, "/i/api")
	switch {
	case strings.HasPrefix(req.Op, "/graphql/"):
		req.Op = path.Base(req.Op)
		if r.Method == http.MethodGet {
			return json.Unmarshal([]byte(r.URL.Query().Get("variables")), &req.Variables)
		}
		var in struct {
			Variables map[string]any `json:"variables"`
		}
		err = json.Unmarshal(body, &in)
		req.Variables = in.Variables
	case r.URL.Query().Has("command"):
		req.Op = r.URL.Query().Get("command")
	case r.Header.Get("Content-Type") == "application/json":
		err = json.Unmarshal(body, &req.Variables)
	default:
		req.Form, err = url.ParseQuery(string(body))
	}
	return err
}

func (f *Fake) record(req Request) Reply {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.Op != Home {
		f.requests = append(f.requests, req)
	}
	left := f.replies[req.Op]
	if len(left) == 0 {
		f.t.Errorf("unexpected request %s", req.Op)
		return Reply{Status: http.StatusBadRequest}
	}
	if len(left) > 1 {
		f.replies[req.Op] = left[1:]
	}
	return left[0]
}

func answer(r *http.Request, a Reply) *http.Response {
	if a.Status == 0 {
		a.Status = http.StatusOK
	}
	if a.Header == nil {
		a.Header = http.Header{}
	}
	return &http.Response{StatusCode: a.Status, Header: a.Header, Body: io.NopCloser(strings.NewReader(a.Body)), Request: r}
}

// scripts lead to the signing key the way the ones of X do.
var scripts = map[string]string{
	"entry-client-app.js": `import{a}from"./headers.js";`,
	"headers.js":          "h[`x-client-transaction-id`]=await import(`./signer.js`).then(e=>e.default())",
	"signer.js":           `f(k[2],16),f(k[11],16)*f(k[23],16)*f(k[41],16)`,
}

func homePage() string {
	key := make([]byte, 48)
	for i := range key {
		key[i] = byte(i*37 + 11)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<html><head><meta name="twitter-site-verification" content="%s"/>`, base64.StdEncoding.EncodeToString(key))
	b.WriteString(`<script type="module" src="https://abs.twimg.com/assets/entry-client-app.js"></script></head><body>`)
	for frame := range 4 {
		fmt.Fprintf(&b, `<svg id="loading-x-anim-%d"><g><path d="M 0,0"></path><path d="M 10,30 C`, frame)
		for row := range 16 {
			if row > 0 {
				b.WriteString(" C")
			}
			for n := range 11 {
				fmt.Fprintf(&b, " %d", (frame*53+row*17+n*29)%256)
			}
		}
		b.WriteString(`"></path></g></svg>`)
	}
	b.WriteString("</body></html>")
	return b.String()
}
