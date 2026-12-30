package reddit

import (
	"context"
	"strings"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/mod"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/users"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type updateProfileIn struct {
	WriteCommon
	DisplayName *string `json:"display_name,omitempty" jsonschema:"new display name; the username cannot change"`
	About       *string `json:"about,omitempty" jsonschema:"new about text; it replaces the whole old text, and an empty one removes it"`
}

type updateProfileOut struct {
	DisplayName string `json:"display_name" reddit:"Subreddit.Title"`
	About       string `json:"about" reddit:"Subreddit.PublicDescriptionText"`
}

func (a *Adapter) updateProfileTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name:        "reddit_update_profile",
		Description: "Change the display name or the about text of the Account's own profile. A field that you leave out stays as it is.",
		Toolset:     toolsetPublish,
		Destructive: true,
		Idempotent:  true,
	},
		func(ctx context.Context, c *call, in updateProfileIn) (string, error) {
			if in.DisplayName == nil && in.About == nil {
				return "", tools.Invalid("give display_name, about, or both")
			}
			p, err := c.ownProfile(ctx)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			b.WriteString("edit the profile")
			server.DescribeChange(&b, "Display name", p.Title, in.DisplayName)
			server.DescribeChange(&b, "About", p.PublicDescriptionText, in.About)
			return b.String(), nil
		},
		func(ctx context.Context, c *call, in updateProfileIn) (updateProfileOut, error) {
			p, err := c.ownProfile(ctx)
			if err != nil {
				return updateProfileOut{}, err
			}
			var got *model.Subreddit
			err = c.do(ctx, "UpdateSubredditSettings", func(ctx context.Context, gc *gql.Client) (err error) {
				got, err = mod.UpdateSettings(ctx, gc, p.ID, mod.Settings{Title: in.DisplayName, PublicDescription: in.About})
				return err
			})
			if err != nil {
				return updateProfileOut{}, err
			}
			if got == nil {
				return updateProfileOut{}, &tools.Error{Code: tools.CodeUpstream, Msg: "reddit accepted the edit and sent no profile back"}
			}
			return updateProfileOut{DisplayName: got.Title, About: got.PublicDescriptionText}, nil
		})
}

func (c *call) ownProfile(ctx context.Context) (*model.Profile, error) {
	var p *model.Profile
	err := c.do(ctx, "ProfileDetailsByName", func(ctx context.Context, gc *gql.Client) (err error) {
		p, err = users.Details(ctx, gc, c.account)
		return err
	})
	return p, err
}
