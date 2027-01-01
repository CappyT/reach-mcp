package youtube

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	searchTool        = "youtube_search"
	transcriptTool    = "youtube_get_transcript"
	commentsTool      = "youtube_get_comments"
	channelVideosTool = "youtube_get_channel_videos"
	playlistTool      = "youtube_get_playlist"

	typeVideos    = "videos"
	typeChannels  = "channels"
	typePlaylists = "playlists"

	sortTop    = "top"
	sortNewest = "newest"

	// transcriptCuts is how many times the body limit one page of a transcript
	// holds: each page downloads the whole transcript again.
	transcriptCuts = 5
)

var (
	commentSorts = map[string]goyoutube.CommentSort{sortTop: goyoutube.SortTop, sortNewest: goyoutube.SortNewest}
	channelTabs  = map[string]goyoutube.ChannelTab{"videos": goyoutube.TabVideos, "shorts": goyoutube.TabShorts, "live": goyoutube.TabLive}
)

type searchIn struct {
	Public
	Query     string `json:"query" jsonschema:"search text"`
	Type      string `json:"type,omitempty" jsonschema:"what to search; default videos"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

// searchOut holds the list of the searched type only.
type searchOut struct {
	Untrusted     bool       `json:"untrusted"`
	Videos        []Video    `json:"videos,omitzero"`
	Channels      []Channel  `json:"channels,omitzero"`
	Playlists     []Playlist `json:"playlists,omitzero"`
	NextPageToken string     `json:"next_page_token,omitempty"`
}

func (a *Adapter) searchTool() server.Tool {
	return addPublicTool(a, searchTool, searchDescription, map[string][]any{"type": {typeVideos, typeChannels, typePlaylists}}, runSearch)
}

func runSearch(ctx context.Context, c *call, in searchIn) (searchOut, error) {
	if strings.TrimSpace(in.Query) == "" {
		return searchOut{}, tools.Invalid("query is blank")
	}
	kind := cmp.Or(in.Type, typeVideos)
	tok, err := readPageToken(in.PageToken, searchTool, kind, in.Query)
	if err != nil {
		return searchOut{}, err
	}
	out := searchOut{Untrusted: true}
	var next string
	switch kind {
	case typeChannels:
		page, err := public(ctx, c, "SearchChannels", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Channel], error) {
			return sess.SearchChannels(ctx, in.Query, tok.Next)
		})
		if err != nil {
			return searchOut{}, err
		}
		out.Channels, next = newChannels(page.Items), page.Next
	case typePlaylists:
		page, err := public(ctx, c, "SearchPlaylists", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Playlist], error) {
			return sess.SearchPlaylists(ctx, in.Query, tok.Next)
		})
		if err != nil {
			return searchOut{}, err
		}
		out.Playlists, next = newPlaylists(page.Items), page.Next
	default:
		page, err := public(ctx, c, "SearchVideos", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Video], error) {
			return sess.SearchVideos(ctx, in.Query, tok.Next)
		})
		if err != nil {
			return searchOut{}, err
		}
		out.Videos, next = newVideos(page.Items), page.Next
	}
	out.NextPageToken = tok.next(next)
	return out, nil
}

type videoIn struct {
	Public
	Video string `json:"video" jsonschema:"video URL or id"`
}

type videoOut struct {
	Untrusted            bool     `json:"untrusted"`
	ID                   string   `json:"id"`
	URL                  string   `json:"url"`
	Title                string   `json:"title"`
	ChannelID            string   `json:"channel_id,omitempty"`
	ChannelName          string   `json:"channel_name,omitempty"`
	Description          string   `json:"description,omitempty"`
	DescriptionTruncated bool     `json:"description_truncated,omitzero"`
	Tags                 []string `json:"tags,omitempty"`
	Category             string   `json:"category,omitempty"`
	PublishedAt          string   `json:"published_at,omitempty"`
	DurationSeconds      int      `json:"duration_seconds,omitzero"`
	Views                int64    `json:"views"`
	// Likes is absent when the channel hides them.
	Likes    *int64 `json:"likes,omitempty"`
	Live     bool   `json:"live,omitzero"`
	Unlisted bool   `json:"unlisted,omitzero"`
}

func (a *Adapter) videoTool() server.Tool {
	return addPublicTool(a, "youtube_get_video", videoDescription, nil, getVideo)
}

func getVideo(ctx context.Context, c *call, in videoIn) (videoOut, error) {
	id, err := goyoutube.VideoID(in.Video)
	if err != nil {
		return videoOut{}, err
	}
	v, err := c.video(ctx, id)
	if err != nil {
		return videoOut{}, err
	}
	out := videoOut{
		Untrusted: true, ID: v.ID, URL: videoURL(v.ID), Title: v.Title, ChannelID: v.ChannelID, ChannelName: v.ChannelName,
		Tags: v.Tags, Category: v.Category, PublishedAt: tools.TimeString(v.Published), DurationSeconds: int(v.Duration.Seconds()),
		Views: v.Views, Likes: v.Likes, Live: v.Live, Unlisted: v.Unlisted,
	}
	out.Description, out.DescriptionTruncated = tools.Cut(v.Description, c.a.limits.BodyCut)
	return out, nil
}

// video reads the video id as the anonymous Account.
func (c *call) video(ctx context.Context, id string) (*goyoutube.VideoDetails, error) {
	return public(ctx, c, "Video", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.VideoDetails, error) {
		return sess.Video(ctx, id)
	})
}

type transcriptIn struct {
	Public
	Video      string `json:"video" jsonschema:"video URL or id"`
	Language   string `json:"language,omitempty" jsonschema:"language code such as en or pt-BR"`
	Timestamps bool   `json:"timestamps,omitempty" jsonschema:"start each line with its time in the video"`
	PageToken  string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type transcriptOut struct {
	Untrusted bool   `json:"untrusted"`
	VideoID   string `json:"video_id"`
	Language  string `json:"language"`
	// Generated is true for the speech recognition of YouTube.
	Generated     bool   `json:"generated"`
	Text          string `json:"text"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

func (a *Adapter) transcriptTool() server.Tool {
	return addPublicTool(a, transcriptTool, transcriptDescription, nil, getTranscript)
}

func getTranscript(ctx context.Context, c *call, in transcriptIn) (transcriptOut, error) {
	id, err := goyoutube.VideoID(in.Video)
	if err != nil {
		return transcriptOut{}, err
	}
	tok, err := readPageToken(in.PageToken, transcriptTool, id, in.Language, strconv.FormatBool(in.Timestamps))
	if err != nil {
		return transcriptOut{}, err
	}
	t, err := public(ctx, c, "Transcript", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Transcript, error) {
		return sess.Transcript(ctx, id, in.Language)
	})
	if err != nil {
		return transcriptOut{}, err
	}
	out := transcriptOut{Untrusted: true, VideoID: id, Language: t.Language.Code, Generated: t.Language.Generated}
	// The token comes from the Client, and the transcript can change.
	first := min(max(tok.Line, 0), len(t.Segments))
	text, count := transcriptPage(t.Segments[first:], in.Timestamps, transcriptCuts*c.a.limits.BodyCut)
	out.Text = text
	if tok.Line = first + count; tok.Line < len(t.Segments) {
		out.NextPageToken = tools.EncodePageToken(tok)
	}
	return out, nil
}

// transcriptPage joins the first lines that fit in limit characters, and at
// least one. It returns the text and the number of lines.
func transcriptPage(lines []goyoutube.Segment, timestamps bool, limit int) (string, int) {
	var b strings.Builder
	size := 0
	for i, line := range lines {
		text, separator := strings.Join(strings.Fields(line.Text), " "), " "
		if timestamps {
			text, separator = "["+clock(line.Start)+"] "+text, "\n"
		}
		n := len([]rune(text)) + 1
		if i > 0 {
			if size+n > limit {
				return b.String(), i
			}
			b.WriteString(separator)
		}
		b.WriteString(text)
		size += n
	}
	return b.String(), len(lines)
}

// clock formats d as YouTube does: 1:05 or 1:02:03.
func clock(d time.Duration) string {
	s := int(d.Seconds())
	if s < 3600 {
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

type commentsIn struct {
	Public
	Video     string `json:"video" jsonschema:"video URL or id"`
	CommentID string `json:"comment_id,omitempty" jsonschema:"id of a comment or reply, such as comment_id of a notification: read only its thread"`
	Sort      string `json:"sort,omitempty" jsonschema:"order of the comments; default top"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token or replies_page_token of an earlier call with the same arguments"`
}

type commentsOut struct {
	Untrusted bool `json:"untrusted"`
	// Total is the text that YouTube shows, on the first page only.
	Total         string    `json:"total,omitempty"`
	Comments      []Comment `json:"comments"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

func (a *Adapter) commentsTool() server.Tool {
	return addPublicTool(a, commentsTool, commentsDescription, map[string][]any{"sort": {sortTop, sortNewest}}, getComments)
}

func getComments(ctx context.Context, c *call, in commentsIn) (commentsOut, error) {
	id, err := goyoutube.VideoID(in.Video)
	if err != nil {
		return commentsOut{}, err
	}
	sort := cmp.Or(in.Sort, sortTop)
	query := []string{id, sort}
	if in.CommentID != "" {
		query = append(query, in.CommentID)
	}
	tok, err := readPageToken(in.PageToken, commentsTool, query...)
	if err != nil {
		return commentsOut{}, err
	}
	out := commentsOut{Untrusted: true, Comments: []Comment{}}
	var page *goyoutube.Page[goyoutube.Comment]
	switch {
	case tok.Replies:
		page, err = c.replies(ctx, tok.Next)
	case in.CommentID != "":
		tok.Replies = true
		page, err = c.thread(ctx, id, in.CommentID)
	default:
		page, err = public(ctx, c, "Comments", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Comment], error) {
			first, err := sess.Comments(ctx, id, commentSorts[sort], tok.Next)
			if err != nil {
				return nil, err
			}
			out.Total = first.Total
			return &first.Page, nil
		})
	}
	if err != nil {
		return commentsOut{}, err
	}
	for _, item := range page.Items {
		out.Comments = append(out.Comments, newComment(item, tok, c.a.limits.BodyCut))
	}
	out.NextPageToken = tok.next(page.Next)
	return out, nil
}

func (c *call) replies(ctx context.Context, next string) (*goyoutube.Page[goyoutube.Comment], error) {
	return public(ctx, c, "Replies", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Comment], error) {
		return sess.Replies(ctx, next)
	})
}

// comment reads the comment or reply id as the anonymous Account.
func (c *call) comment(ctx context.Context, video, id string) (*goyoutube.Comment, error) {
	return public(ctx, c, "Comment", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Comment, error) {
		return sess.Comment(ctx, video, id)
	})
}

// thread reads the thread that holds id: the comment, the reply id when id is
// one, and the first page of the replies. Next is the next page of replies.
func (c *call) thread(ctx context.Context, video, id string) (*goyoutube.Page[goyoutube.Comment], error) {
	top, err := c.comment(ctx, video, id)
	if err != nil {
		return nil, err
	}
	var items []goyoutube.Comment
	if top.ParentID != "" {
		// A long thread has the reply on a later page.
		items = append(items, *top)
		if top, err = c.comment(ctx, video, top.ParentID); err != nil {
			return nil, err
		}
	}
	page := &goyoutube.Page[goyoutube.Comment]{}
	if top.RepliesPage != "" {
		if page, err = c.replies(ctx, top.RepliesPage); err != nil {
			return nil, err
		}
		top.RepliesPage = "" // the page holds the replies
	}
	items = append([]goyoutube.Comment{*top}, items...)
	for _, r := range page.Items {
		if r.ID != id {
			items = append(items, r)
		}
	}
	page.Items = items
	return page, nil
}

type channelIn struct {
	Public
	Channel string `json:"channel" jsonschema:"channel URL, @handle or id"`
}

type channelOut struct {
	Untrusted            bool   `json:"untrusted"`
	ID                   string `json:"id"`
	URL                  string `json:"url"`
	Title                string `json:"title"`
	Handle               string `json:"handle,omitempty"`
	Description          string `json:"description,omitempty"`
	DescriptionTruncated bool   `json:"description_truncated,omitzero"`
	Country              string `json:"country,omitempty"`
	Joined               string `json:"joined,omitempty"`
	// Subscribers, Views and Videos are the texts that YouTube shows.
	Subscribers string           `json:"subscribers,omitempty"`
	Views       string           `json:"views,omitempty"`
	Videos      string           `json:"videos,omitempty"`
	Links       []goyoutube.Link `json:"links,omitempty"`
}

func (a *Adapter) channelTool() server.Tool {
	return addPublicTool(a, "youtube_get_channel", channelDescription, nil, getChannel)
}

func getChannel(ctx context.Context, c *call, in channelIn) (channelOut, error) {
	ch, err := public(ctx, c, "Channel", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.ChannelDetails, error) {
		return sess.Channel(ctx, in.Channel)
	})
	if err != nil {
		return channelOut{}, err
	}
	out := channelOut{
		Untrusted: true, ID: ch.ID, URL: channelURL(ch.ID), Title: ch.Title, Handle: ch.Handle, Country: ch.Country,
		Joined: ch.Joined, Subscribers: ch.Subscribers, Views: ch.Views, Videos: ch.Videos, Links: ch.Links,
	}
	out.Description, out.DescriptionTruncated = tools.Cut(ch.Description, c.a.limits.BodyCut)
	return out, nil
}

type channelVideosIn struct {
	Public
	Channel   string `json:"channel" jsonschema:"channel URL, @handle or id"`
	Tab       string `json:"tab,omitempty" jsonschema:"tab of the channel page; default videos"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

// videosOut is one page of videos.
type videosOut struct {
	Untrusted     bool    `json:"untrusted"`
	Videos        []Video `json:"videos"`
	NextPageToken string  `json:"next_page_token,omitempty"`
}

func (a *Adapter) channelVideosTool() server.Tool {
	return addPublicTool(a, channelVideosTool, channelVideosDescription, map[string][]any{"tab": {"videos", "shorts", "live"}}, getChannelVideos)
}

func getChannelVideos(ctx context.Context, c *call, in channelVideosIn) (videosOut, error) {
	ref, tab := strings.TrimSpace(in.Channel), cmp.Or(in.Tab, "videos")
	tok, err := readPageToken(in.PageToken, channelVideosTool, ref, tab)
	if err != nil {
		return videosOut{}, err
	}
	page, err := public(ctx, c, "ChannelVideos", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Video], error) {
		return sess.ChannelVideos(ctx, ref, channelTabs[tab], tok.Next)
	})
	if err != nil {
		return videosOut{}, err
	}
	return videosOut{Untrusted: true, Videos: newVideos(page.Items), NextPageToken: tok.next(page.Next)}, nil
}

type playlistIn struct {
	Public
	Playlist  string `json:"playlist" jsonschema:"playlist URL or id"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

// playlistOut is one page of a playlist. Only the first page has the details.
type playlistOut struct {
	Untrusted            bool    `json:"untrusted"`
	ID                   string  `json:"id"`
	URL                  string  `json:"url"`
	Title                string  `json:"title,omitempty"`
	OwnerID              string  `json:"owner_id,omitempty"`
	OwnerName            string  `json:"owner_name,omitempty"`
	Description          string  `json:"description,omitempty"`
	DescriptionTruncated bool    `json:"description_truncated,omitzero"`
	Count                string  `json:"count,omitempty"`
	Views                string  `json:"views,omitempty"`
	Updated              string  `json:"updated,omitempty"`
	Videos               []Video `json:"videos"`
	NextPageToken        string  `json:"next_page_token,omitempty"`
}

func (a *Adapter) playlistTool() server.Tool {
	return addPublicTool(a, playlistTool, playlistDescription, nil, getPlaylist)
}

func getPlaylist(ctx context.Context, c *call, in playlistIn) (playlistOut, error) {
	id, err := goyoutube.PlaylistID(in.Playlist)
	if err != nil {
		return playlistOut{}, err
	}
	tok, err := readPageToken(in.PageToken, playlistTool, id)
	if err != nil {
		return playlistOut{}, err
	}
	p, err := public(ctx, c, "Playlist", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.PlaylistPage, error) {
		return sess.Playlist(ctx, id, tok.Next)
	})
	if err != nil {
		return playlistOut{}, err
	}
	out := playlistOut{
		Untrusted: true, ID: id, URL: playlistURL(id), Title: p.Title, OwnerID: p.OwnerID, OwnerName: p.OwnerName,
		Count: p.Count, Views: p.Views, Updated: p.Updated, Videos: newVideos(p.Items), NextPageToken: tok.next(p.Next),
	}
	out.Description, out.DescriptionTruncated = tools.Cut(p.Description, c.a.limits.BodyCut)
	return out, nil
}
