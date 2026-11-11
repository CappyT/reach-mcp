package reddit

import (
	"cmp"
	"context"
	"fmt"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/users"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type userIn struct {
	Common
	Name string `json:"name" jsonschema:"username, with or without the u/ prefix"`
}

// UserResult is the person plus the profile's title and description.
type UserResult struct {
	Person
	Title string `json:"title" reddit:"Redditor.Profile.Title"`
	// The profile document selects the description as rich text only, so this
	// is the short public blurb unless a markdown body came back.
	Description string `json:"description" reddit:"Redditor.Profile.Description.Markdown,Redditor.Profile.PublicDescriptionText"`
}

func (a *Adapter) userTool() server.Tool {
	return addTool(a, "reddit_get_user",
		"Get a user's public profile: name, creation time, karma, title and description.",
		nil, getUser)
}

func getUser(ctx context.Context, c *call, in userIn) (UserResult, error) {
	var r *model.Redditor
	err := c.do(ctx, "UserProfile", func(ctx context.Context, gc *gql.Client) (err error) {
		r, err = users.Profile(ctx, gc, in.Name)
		return err
	})
	if err != nil {
		return UserResult{}, err
	}
	p := newPerson(*r)
	if p.NSFW && !c.nsfw {
		return UserResult{}, &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("redditor %q not found", in.Name)}
	}
	out := UserResult{Person: p}
	if r.Profile != nil {
		out.Title = r.Profile.Title
		out.Description = cmp.Or(markdown(r.Profile.Description), r.Profile.PublicDescriptionText)
	}
	return out, nil
}
