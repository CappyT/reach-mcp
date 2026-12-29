package linkedin

import (
	"testing"

	"github.com/CappyT/go-linkedin/model"
	"github.com/CappyT/go-linkedin/profile"
	"github.com/CappyT/go-linkedin/social"
)

func TestLongTextIsCut(t *testing.T) {
	post := newPost(model.Post{Text: "0123456789", Reshared: &model.Post{Text: "0123"}}, 4)
	if post.Text != "0123" || !post.TextTruncated || post.Reshared.Text != "0123" || post.Reshared.TextTruncated {
		t.Errorf("post = %+v, reshared %+v", post.PostFields, post.Reshared)
	}
	c := newComment(social.Comment{Text: "0123", Replies: []social.Comment{{Text: "01234"}}}, 4)
	if c.TextTruncated || c.Replies[0].Text != "0123" || !c.Replies[0].TextTruncated {
		t.Errorf("comment = %+v", c)
	}
	p := newProfile(&profile.Profile{Summary: "01234", Positions: []profile.Position{{Description: "01234"}}}, 4)
	if p.Summary != "0123" || !p.SummaryTruncated || p.Positions[0].Description != "0123" || !p.Positions[0].DescriptionTruncated {
		t.Errorf("profile = %+v", p)
	}
}

func TestDateString(t *testing.T) {
	for want, d := range map[string]*profile.Date{
		"":        nil,
		"2020":    {Year: 2020},
		"2020-03": {Year: 2020, Month: 3},
	} {
		if got := dateString(d); got != want {
			t.Errorf("dateString(%+v) = %q, want %q", d, got, want)
		}
	}
}
