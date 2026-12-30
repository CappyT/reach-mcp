package linkedin

import (
	"context"

	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/model"
	"github.com/CappyT/go-linkedin/profile"

	"github.com/CappyT/reach-mcp/internal/server"
)

const memberPostsTool = "linkedin_get_member_posts"

type profileIn struct {
	Common
	Member string `json:"member,omitempty" jsonschema:"public id, profile URL or profile_id; defaults to the Account's own member"`
}

type profileOut struct {
	Untrusted bool `json:"untrusted"`
	Profile
}

type memberPostsIn struct {
	Common
	Member    string `json:"member,omitempty" jsonschema:"public id, profile URL or profile_id; defaults to the Account's own member"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

func (a *Adapter) profileTool() server.Tool {
	return addTool(a, "linkedin_get_profile", profileDescription, nil, getProfile)
}

func (a *Adapter) memberPostsTool() server.Tool {
	return addTool(a, memberPostsTool, memberPostsDescription, nil, getMemberPosts)
}

func getProfile(ctx context.Context, c *call, in profileIn) (profileOut, error) {
	member, err := c.member(ctx, in.Member)
	if err != nil {
		return profileOut{}, err
	}
	p, err := c.profile(ctx, member)
	if err != nil {
		return profileOut{}, err
	}
	return profileOut{Untrusted: true, Profile: newProfile(p, c.a.limits.BodyCut)}, nil
}

func (c *call) profile(ctx context.Context, member string) (*profile.Profile, error) {
	var p *profile.Profile
	err := c.do(ctx, "profile.Profile", func(ctx context.Context, gc *gql.Client) (err error) {
		p, err = profile.New(gc).Profile(ctx, member)
		return err
	})
	return p, err
}

func getMemberPosts(ctx context.Context, c *call, in memberPostsIn) (postsOut, error) {
	member, err := c.member(ctx, in.Member)
	if err != nil {
		return postsOut{}, err
	}
	tok, err := readPageToken(in.PageToken, memberPostsTool, member)
	if err != nil {
		return postsOut{}, err
	}
	var page *model.PostPage
	err = c.do(ctx, "profile.Posts", func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = profile.New(gc).Posts(ctx, member, tok.options())
		return err
	})
	if err != nil {
		return postsOut{}, err
	}
	return postsOut{Untrusted: true, Posts: newPosts(page.Posts, c.a.limits.BodyCut), NextPageToken: tok.next(page.Next)}, nil
}
