package instagram

import (
	"context"
	"strings"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/media"
	"github.com/CappyT/go-instagram/model"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type postIn struct {
	Common
	Post string `json:"post" jsonschema:"permalink, shortcode or media id"`
}

type postOut struct {
	Untrusted bool `json:"untrusted"`
	Post
}

func (a *Adapter) postTool() server.Tool {
	return addTool(a, "instagram_get_post", postDescription, nil, getPost)
}

func getPost(ctx context.Context, c *call, in postIn) (postOut, error) {
	m, err := c.post(ctx, in.Post)
	if err != nil {
		return postOut{}, err
	}
	return postOut{Untrusted: true, Post: newPost(*m, c.a.limits.BodyCut)}, nil
}

// parsePost returns the media id of the post that ref names, without its owner.
func parsePost(ref string) (string, error) {
	id, err := media.ID(ref)
	if err != nil {
		return "", tools.Invalid(err.Error())
	}
	id, _, _ = strings.Cut(id, "_")
	return id, nil
}

func (c *call) post(ctx context.Context, ref string) (*model.Media, error) {
	id, err := parsePost(ref)
	if err != nil {
		return nil, err
	}
	var m *model.Media
	err = c.do(ctx, "media.ByCode", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		m, err = sess.Media().ByCode(ctx, id)
		return err
	})
	return m, err
}
