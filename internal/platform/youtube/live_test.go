package youtube

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/store"
)

const liveVideo = "dQw4w9WgXcQ"

// newLive returns a function that calls a public tool on YouTube without an
// account and logs the size of the result. The live tests run only with
// REACH_LIVE_YOUTUBE=1.
func newLive(t *testing.T) func(name string, args map[string]any, out any) {
	t.Helper()
	if os.Getenv("REACH_LIVE_YOUTUBE") != "1" {
		t.Skip("set REACH_LIVE_YOUTUBE=1 to call YouTube")
	}
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "reach.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	sessions, err := NewSessions(db, config.DefaultLimits, logger, func(...string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{s: sessions, a: NewAdapter(sessions, config.DefaultLimits, logger)}
	h.cs = h.connect(t, config.AnonymousAccount)
	return func(name string, args map[string]any, out any) {
		t.Helper()
		text, failed := h.callTool(t, name, args)
		if failed {
			t.Errorf("%s = %s", name, text)
			return
		}
		t.Logf("%s: %d bytes", name, len(text))
		h.decode(t, name, text, out)
	}
}

// TestLive sends about 9 requests.
func TestLive(t *testing.T) {
	read := newLive(t)
	var found searchOut
	read(searchTool, map[string]any{"query": "steam engine"}, &found)
	var details videoOut
	read("youtube_get_video", map[string]any{"video": liveVideo}, &details)
	var text transcriptOut
	read(transcriptTool, map[string]any{"video": liveVideo, "language": "en", "timestamps": true}, &text)
	var channel channelOut
	read("youtube_get_channel", map[string]any{"channel": details.ChannelID}, &channel)
	var videos videosOut
	read(channelVideosTool, map[string]any{"channel": details.ChannelID}, &videos)
	var lists searchOut
	read(searchTool, map[string]any{"query": "steam engine", "type": typePlaylists}, &lists)
	if len(lists.Playlists) > 0 {
		var playlist playlistOut
		read(playlistTool, map[string]any{"playlist": lists.Playlists[0].ID}, &playlist)
		if len(playlist.Videos) == 0 {
			t.Error("the playlist is empty")
		}
	}
	if len(found.Videos) == 0 || details.Title == "" || text.Text == "" || channel.Title == "" || len(videos.Videos) == 0 {
		t.Error("a result is empty")
	}
}

// TestLiveComments sends 5 requests.
func TestLiveComments(t *testing.T) {
	read := newLive(t)
	var comments commentsOut
	read(commentsTool, map[string]any{"video": liveVideo}, &comments)
	for _, c := range comments.Comments {
		if c.RepliesPageToken != "" {
			var replies commentsOut
			read(commentsTool, map[string]any{"video": liveVideo, "page_token": c.RepliesPageToken}, &replies)
			if len(replies.Comments) == 0 || replies.Comments[0].ParentID != c.ID {
				t.Error("the replies belong to another comment")
			} else {
				var thread commentsOut
				read(commentsTool, map[string]any{"video": liveVideo, "comment_id": replies.Comments[0].ID}, &thread)
				if len(thread.Comments) < 2 || thread.Comments[0].ID != c.ID || thread.Comments[1].ID != replies.Comments[0].ID {
					t.Error("the thread does not start with the comment and the reply")
				}
			}
			return
		}
	}
	t.Error("no comment has replies")
}
