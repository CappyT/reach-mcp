package instagram

import (
	"testing"

	"github.com/CappyT/go-instagram/model"
)

func TestPostByEachReference(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPost, fixture(t, "post.json"))
	for _, ref := range []string{"1000", "1000_9001", "AAAAAAAAAPo", "https://www.instagram.com/example.studio/p/AAAAAAAAAPo/?img_index=1", "https://www.instagram.com/reel/AAAAAAAAAPo/"} {
		h.wantJSON(t, "instagram_get_post", map[string]any{"post": ref}, `{
			"untrusted": true, "id": "1000", "url": "https://www.instagram.com/p/AAAAAAAAAPo/", "author": {"username": "example.studio", "name": "Example Studio"},
			"kind": "photo", "text": "Fake caption", "published_at": "2026-09-21T14:13:20Z", "likes": 5, "comments": 3, "reposts": 0
		}`)
	}
	h.refusedUnsent(t, "instagram_get_post", map[string]any{"post": "https://example.com/"})
}

func TestLongTextIsCut(t *testing.T) {
	post := newPost(model.Media{Caption: &model.Caption{Text: "0123456789"}}, 4)
	if post.Text != "0123" || !post.TextTruncated {
		t.Errorf("post = %+v", post)
	}
	c := newComments([]model.Comment{{Text: "0123", PreviewChildComments: []model.Comment{{Text: "01234"}}}}, 4)[0]
	if c.TextTruncated || c.Replies[0].Text != "0123" || !c.Replies[0].TextTruncated {
		t.Errorf("comment = %+v", c)
	}
	if p := newProfile(&model.User{Biography: "01234"}, 4); p.Bio != "0123" || !p.BioTruncated {
		t.Errorf("profile = %+v", p)
	}
	n := newNotification(model.Notification{Args: &model.NotificationArgs{Text: "01234", CommentText: "01234"}}, false, 4)
	if n.Text != "0123" || !n.TextTruncated || n.Comment != "0123" || !n.CommentTruncated {
		t.Errorf("notification = %+v", n)
	}
}
