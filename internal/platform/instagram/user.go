package instagram

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/feeds"
	"github.com/CappyT/go-instagram/model"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	userPostsTool = "instagram_get_user_posts"

	// postCount is the page size that ran live.
	postCount = 12
)

type profileIn struct {
	Common
	User string `json:"user,omitempty" jsonschema:"username, profile URL or numeric id; defaults to the Account's own user"`
}

type profileOut struct {
	Untrusted bool `json:"untrusted"`
	Profile
}

type userPostsIn struct {
	Common
	User      string `json:"user,omitempty" jsonschema:"username, profile URL or numeric id; defaults to the Account's own user"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type userPostsOut struct {
	Untrusted     bool   `json:"untrusted"`
	Posts         []Post `json:"posts"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

func (a *Adapter) profileTool() server.Tool {
	return addTool(a, "instagram_get_profile", profileDescription, nil, getProfile)
}

func (a *Adapter) userPostsTool() server.Tool {
	return addTool(a, userPostsTool, userPostsDescription, nil, getUserPosts)
}

func getProfile(ctx context.Context, c *call, in profileIn) (profileOut, error) {
	ref, err := c.user(ctx, in.User)
	if err != nil {
		return profileOut{}, err
	}
	u, err := c.profile(ctx, ref)
	if err != nil {
		return profileOut{}, err
	}
	return profileOut{Untrusted: true, Profile: newProfile(u, c.a.limits.BodyCut)}, nil
}

func getUserPosts(ctx context.Context, c *call, in userPostsIn) (userPostsOut, error) {
	ref, err := c.user(ctx, in.User)
	if err != nil {
		return userPostsOut{}, err
	}
	tok, err := readPageToken(in.PageToken, userPostsTool, ref)
	if err != nil {
		return userPostsOut{}, err
	}
	if tok.UserID == "" {
		tok.UserID = ref
		if !numeric.MatchString(ref) {
			u, err := c.profile(ctx, ref)
			if err != nil {
				return userPostsOut{}, err
			}
			tok.UserID = u.UserID().String()
		}
	}
	var page *feeds.Page
	err = c.do(ctx, "feeds.User", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		page, err = sess.Feeds().User(ctx, tok.UserID, feeds.UserFeedOptions{MaxID: tok.MaxID, Count: postCount})
		return err
	})
	if err != nil {
		return userPostsOut{}, err
	}
	out := userPostsOut{Untrusted: true, Posts: []Post{}}
	if page.MoreAvailable {
		out.NextPageToken = tok.next("", page.NextMaxID)
	}
	for _, m := range page.Items {
		out.Posts = append(out.Posts, newPost(m, c.a.limits.BodyCut))
	}
	return out, nil
}

var (
	username = regexp.MustCompile(`^[A-Za-z0-9._]{1,30}$`)
	numeric  = regexp.MustCompile(`^[0-9]+$`)
)

// user returns the user id or the username that ref names, or the Account's own
// user id for an empty ref. Only digits are an id. It sends nothing.
func (c *call) user(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		return c.ownID(ctx)
	}
	name := strings.TrimPrefix(strings.TrimSpace(ref), "@")
	if u, err := url.Parse(name); err == nil && u.Host != "" {
		if u.Host != "instagram.com" && !strings.HasSuffix(u.Host, ".instagram.com") {
			return "", tools.Invalid("user is a URL of another site")
		}
		name = strings.Trim(u.Path, "/")
	}
	if !username.MatchString(name) {
		return "", tools.Invalid("user is not a username, a profile URL or a numeric id")
	}
	return strings.ToLower(name), nil
}

// profile reads the profile of ref, a username or a user id.
func (c *call) profile(ctx context.Context, ref string) (*model.User, error) {
	op, byID := "users.ByUsername", numeric.MatchString(ref)
	if byID {
		op = "users.ByID"
	}
	var u *model.User
	err := c.do(ctx, op, func(ctx context.Context, sess *goinstagram.Session) (err error) {
		if byID {
			u, err = sess.Users().ByID(ctx, ref)
		} else {
			u, err = sess.Users().ByUsername(ctx, ref)
		}
		return err
	})
	return u, err
}
