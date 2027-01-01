package twitter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	gotwitter "github.com/CappyT/go-twitter"
	"github.com/CappyT/go-twitter/api"
	"github.com/CappyT/go-twitter/model"
	"github.com/CappyT/go-twitter/posts"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	userPostsTool = "x_get_user_posts"

	filterAll       = "all"
	filterOriginals = "originals"
	filterReplies   = "replies"
)

type profileIn struct {
	Common
	User string `json:"user,omitempty" jsonschema:"handle or profile URL; default the Account itself"`
}

type profileOut struct {
	Untrusted bool `json:"untrusted"`
	Profile
}

func (a *Adapter) profileTool() server.Tool {
	return addTool(a, "x_get_profile", profileDescription, nil,
		func(ctx context.Context, c *call, in profileIn) (profileOut, error) {
			var u *model.User
			var err error
			if in.User == "" {
				u, err = c.self(ctx)
			} else {
				u, err = c.user(ctx, "user", in.User)
			}
			if err != nil {
				return profileOut{}, err
			}
			return profileOut{Untrusted: true, Profile: newProfile(*u, a.limits.BodyCut)}, nil
		})
}

// user reads the user that the argument arg names.
func (c *call) user(ctx context.Context, arg, ref string) (*model.User, error) {
	handle, err := parseHandle(arg, ref)
	if err != nil {
		return nil, err
	}
	return get(ctx, c, opProfile, func(ctx context.Context, sess *gotwitter.Session) (*model.User, error) {
		return sess.Users().ByHandle(ctx, handle)
	})
}

// self reads the profile of the Account.
func (c *call) self(ctx context.Context) (*model.User, error) {
	sess, err := c.a.sessions.session(ctx, c.account)
	if err != nil {
		return nil, err
	}
	isOwn := func(u *model.User) bool { return u.ID == sess.UserID() }
	u, err := readOwn(ctx, c, sess.Handle(), func(handle string) (*model.User, error) {
		return c.user(ctx, "user", handle)
	}, isOwn)
	if err == nil && !isOwn(u) {
		return nil, &tools.Error{Code: tools.CodeUpstream, Msg: fmt.Sprintf("x sent another user for the handle of account %q", c.account)}
	}
	return u, err
}

// readOwn runs read with handle, the last known one of the Account: X reads a
// profile and its posts by the handle only. After a rename nobody or another user
// has that handle. When X finds nothing, or a result that is not isOwn, readOwn asks
// X for the handle of the Account and runs read again with a new one.
func readOwn[T any](ctx context.Context, c *call, handle string, read func(handle string) (T, error), isOwn func(T) bool) (T, error) {
	out, err := read(handle)
	if err != nil && !errors.Is(err, api.ErrNotFound) || err == nil && isOwn(out) {
		return out, err
	}
	me, meErr := get(ctx, c, opMe, func(ctx context.Context, sess *gotwitter.Session) (*model.User, error) {
		return sess.Users().Me(ctx)
	})
	switch {
	case meErr != nil:
		return out, meErr
	case me.Handle == handle:
		return out, err
	}
	return read(me.Handle)
}

func parseHandle(arg, ref string) (string, error) {
	handle, err := model.ParseHandle(ref)
	if err != nil {
		return "", tools.Invalid(arg + " is not a handle or a profile URL")
	}
	return handle, nil
}

type userPostsIn struct {
	Common
	User      string `json:"user,omitempty" jsonschema:"handle or profile URL; default the Account itself"`
	Filter    string `json:"filter,omitempty" jsonschema:"all (default) includes reposts and replies, originals has neither, replies has only replies"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type postsOut struct {
	Untrusted     bool   `json:"untrusted"`
	Posts         []Post `json:"posts"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

func (a *Adapter) userPostsTool() server.Tool {
	return addTool(a, userPostsTool, userPostsDescription,
		map[string][]any{"filter": {filterAll, filterOriginals, filterReplies}}, getUserPosts)
}

func getUserPosts(ctx context.Context, c *call, in userPostsIn) (postsOut, error) {
	sess, err := c.a.sessions.session(ctx, c.account)
	if err != nil {
		return postsOut{}, err
	}
	var user string
	if in.User != "" {
		if user, err = parseHandle("user", in.User); err != nil {
			return postsOut{}, err
		}
	}
	filter := cmp.Or(in.Filter, filterAll)
	tok, err := readPageToken(in.PageToken, userPostsTool, strings.ToLower(user), filter)
	if err != nil {
		return postsOut{}, err
	}
	read := func(handle string) (*model.PostPage, error) {
		return get(ctx, c, opUserPosts, func(ctx context.Context, sess *gotwitter.Session) (*model.PostPage, error) {
			read := map[string]func(*posts.Client, context.Context, string, model.PageOptions) (*model.PostPage, error){
				filterAll: (*posts.Client).ByUser, filterOriginals: (*posts.Client).OriginalsByUser, filterReplies: (*posts.Client).RepliesByUser,
			}[filter]
			return read(sess.Posts(), ctx, handle, model.PageOptions{Cursor: tok.Cursor})
		})
	}
	byUser := func(p model.Post) bool {
		if user == "" {
			return p.Author.ID == sess.UserID()
		}
		return strings.EqualFold(p.Author.Handle, user)
	}
	var page *model.PostPage
	if user == "" {
		page, err = readOwn(ctx, c, sess.Handle(), read, func(page *model.PostPage) bool {
			return slices.ContainsFunc(page.Posts, byUser)
		})
	} else {
		page, err = read(user)
	}
	if err != nil {
		return postsOut{}, err
	}
	out := postsOut{Untrusted: true, Posts: []Post{}, NextPageToken: tok.next(page.Next)}
	for _, p := range page.Posts {
		// X puts the posts that a reply answers before it. A post without an author is
		// one that X hides or that go-twitter cannot read.
		if byUser(p) || p.Author.ID == "" {
			out.Posts = append(out.Posts, newPost(p, c.a.limits.BodyCut))
		}
	}
	return out, nil
}
