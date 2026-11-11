package reddit

import (
	"testing"

	"github.com/CappyT/go-reddit/model"
)

func TestCommentDepthIsTheNestingLevel(t *testing.T) {
	leaf := &model.CommentNode{Comment: &model.Comment{ID: "t1_c"}, Depth: 5}
	mid := &model.CommentNode{Comment: &model.Comment{ID: "t1_b"}, Depth: 4, Replies: []*model.CommentNode{leaf}}
	// An orphan that comments.Nest moved to the top keeps Reddit's depth 3.
	top := &model.CommentNode{Comment: &model.Comment{ID: "t1_a"}, Depth: 3, Replies: []*model.CommentNode{mid}}

	c, ok := newComment(top, 100, 2)
	if !ok {
		t.Fatal("newComment dropped a real comment")
	}
	if c.Depth != 0 || len(c.Replies) != 1 || c.Replies[0].Depth != 1 {
		t.Fatalf("depths = %d -> %+v, want 0 -> 1", c.Depth, c.Replies)
	}
	if len(c.Replies[0].Replies) != 0 {
		t.Error("max_depth 2 kept a third level")
	}
}
