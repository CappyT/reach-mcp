package youtube

import (
	"net/url"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/tools"
)

const siteURL = "https://www.youtube.com/"

func videoURL(id string) string    { return siteURL + "watch?v=" + id }
func channelURL(id string) string  { return siteURL + "channel/" + id }
func playlistURL(id string) string { return siteURL + "playlist?list=" + id }
func postURL(id string) string     { return siteURL + "post/" + id }

func commentURL(video, id string) string {
	return videoURL(video) + "&lc=" + url.QueryEscape(id)
}

// Video is one video of a list.
type Video struct {
	goyoutube.Video
	URL string `json:"url"`
}

// Channel is one channel of a list.
type Channel struct {
	goyoutube.Channel
	URL string `json:"url"`
}

// Playlist is one playlist of a list.
type Playlist struct {
	goyoutube.Playlist
	URL string `json:"url"`
}

func newVideos(items []goyoutube.Video) []Video {
	out := make([]Video, len(items))
	for i, v := range items {
		out[i] = Video{Video: v, URL: videoURL(v.ID)}
	}
	return out
}

func newChannels(items []goyoutube.Channel) []Channel {
	out := make([]Channel, len(items))
	for i, c := range items {
		out[i] = Channel{Channel: c, URL: channelURL(c.ID)}
	}
	return out
}

func newPlaylists(items []goyoutube.Playlist) []Playlist {
	out := make([]Playlist, len(items))
	for i, p := range items {
		out[i] = Playlist{Playlist: p, URL: playlistURL(p.ID)}
	}
	return out
}

// Comment is a comment or a reply.
type Comment struct {
	ID string `json:"id"`
	// ParentID is the comment that a reply answers.
	ParentID       string `json:"parent_id,omitempty"`
	Author         string `json:"author,omitempty"`
	AuthorID       string `json:"author_id,omitempty"`
	AuthorVerified bool   `json:"author_verified,omitzero"`
	// ByCreator is true for the channel of the video.
	ByCreator     bool   `json:"by_creator,omitzero"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	// Published, Likes and Replies are the texts that YouTube shows.
	Published        string `json:"published,omitempty"`
	Likes            string `json:"likes,omitempty"`
	Hearted          bool   `json:"hearted,omitzero"`
	Pinned           bool   `json:"pinned,omitzero"`
	Replies          string `json:"replies,omitempty"`
	RepliesPageToken string `json:"replies_page_token,omitempty"`
}

// newComment converts c. tok is the page token of the list that holds it.
func newComment(c goyoutube.Comment, tok pageToken, bodyCut int) Comment {
	out := Comment{
		ID: c.ID, ParentID: c.ParentID, Author: c.AuthorHandle, AuthorID: c.AuthorID, AuthorVerified: c.AuthorVerified,
		ByCreator: c.ByCreator, Published: c.Published, Likes: c.Likes, Hearted: c.Hearted, Pinned: c.Pinned, Replies: c.Replies,
	}
	out.Text, out.TextTruncated = tools.Cut(c.Text, bodyCut)
	tok.Replies = true
	out.RepliesPageToken = tok.next(c.RepliesPage)
	return out
}
