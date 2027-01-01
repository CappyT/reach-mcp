package youtube

import (
	"slices"
	"strings"
	"testing"
	"time"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	captionTracks = `{"playabilityStatus":{"status":"OK"},"videoDetails":{"videoId":"` + testVideo + `"},"captions":{"playerCaptionsTracklistRenderer":{"captionTracks":[
		{"languageCode":"de","name":{"simpleText":"German"},"baseUrl":"https://www.youtube.com/api/timedtext?lang=de"},
		{"languageCode":"en","kind":"asr","name":{"simpleText":"English"},"baseUrl":"https://www.youtube.com/api/timedtext?lang=en"}]}}}`
	captions = `{"events":[{"tStartMs":1360,"segs":[{"utf8":"Good "},{"utf8":"morning"}]},
		{"tStartMs":65000,"segs":[{"utf8":"dear\nfriends"}]},{"tStartMs":3723000,"segs":[{"utf8":"Bye"}]}]}`
)

func channelHome() reply {
	return in(`"metadata":{"channelMetadataRenderer":{"title":"Bob","description":"Engines and boilers","externalId":"` + otherChannel + `","vanityChannelUrl":"http://www.youtube.com/@bob"}},
		"header":{"pageHeaderViewModel":{"metadata":{"metadataParts":[{"text":{"content":"1K subscribers"}},{"text":{"content":"7 videos"}}]},
			"description":{"continuationItemRenderer":{"token":"ABOUT"}}}},
		"contents":{"tabs":[{"tabRenderer":{"selected":true,"endpoint":{"commandMetadata":{"webCommandMetadata":{"url":"/@bob/videos"}}},"content":[` + videoItem + `,` + nextItem + `]}}]}`)
}

func playlistPage() reply {
	return in(`"metadata":{"playlistMetadataRenderer":{"title":"Engines","description":"All engines"}},
		"sidebar":{"x":[{"playlistSidebarPrimaryInfoRenderer":{"stats":[{"simpleText":"100 videos"},{"simpleText":"9 views"},{"simpleText":"Updated today"}]}},
			{"videoOwnerRenderer":{"title":{"runs":[{"text":"Bob","navigationEndpoint":{"browseEndpoint":{"browseId":"` + otherChannel + `"}}}]}}}]},
		"contents":{"x":[` + videoItem + `,` + nextItem + `]}`)
}

func (h *harness) answerPublicReads(t *testing.T) {
	t.Helper()
	h.fake.on("browse ABOUT", in(`"onResponseReceivedEndpoints":[{"appendContinuationItemsAction":{"continuationItems":[
		{"aboutChannelViewModel":{"country":"Italy","viewCountText":"5,000 views"}}]}}]`))
	h.fake.on(pSearch, list(videoItem))
	h.fake.on(pPlayer, player(ownChannel))
	h.fake.on(pCaptionTracks, reply{body: captionTracks})
	h.fake.on(pCaptions, reply{body: captions})
	h.fake.on(pNext, commentSection(comment{id: "c1", text: "Nice boiler"}))
	h.fake.on("browse "+otherChannel, channelHome())
	h.fake.on("browse VLPLtest", playlistPage())
}

func TestSearch(t *testing.T) {
	h := newHarness(t)
	for kind, tc := range map[string]struct{ item, want string }{
		"":            {videoItem, `"videos":[` + videoJSON + `]`},
		typeVideos:    {videoItem, `"videos":[` + videoJSON + `]`},
		typeChannels:  {channelItem, `"channels":[` + channelJSON + `]`},
		typePlaylists: {playlistItem, `"playlists":[` + playlistJSON + `]`},
	} {
		h.fake.on(pSearch, list(tc.item))
		args := map[string]any{"query": "steam"}
		if kind != "" {
			args["type"] = kind
		}
		args["page_token"] = h.wantJSON(t, searchTool, args, `{"untrusted":true,`+tc.want+`}`)
		h.callTool(t, searchTool, args)
		if got := h.last().body["continuation"]; got != "T2" {
			t.Errorf("%s: continuation = %v", kind, got)
		}
	}
	h.refusedUnsent(t, searchTool, map[string]any{"query": " "})
	if n := h.sentBy(func() {
		h.toolError(t, searchTool, map[string]any{"query": "x", "type": "posts"}, `validating "arguments": `)
		h.toolError(t, searchTool, map[string]any{"query": "x", "account": testAccount}, `validating "arguments": `)
	}); n != 0 {
		t.Errorf("sent %d requests for refused arguments", n)
	}
}

func TestVideo(t *testing.T) {
	limits := config.DefaultLimits
	limits.BodyCut = 3
	h := newHarnessWith(t, limits)
	h.answerPublicReads(t)
	h.wantJSON(t, "youtube_get_video", map[string]any{"video": "https://youtu.be/" + testVideo}, `{"untrusted":true,"id":"`+testVideo+`",
		"url":"https://www.youtube.com/watch?v=`+testVideo+`","title":"Steam","channel_id":"`+ownChannel+`","channel_name":"Ada",
		"description":"How","description_truncated":true,"tags":["a"],"category":"Education","published_at":"2026-10-24T10:00:00Z",
		"duration_seconds":213,"views":1234,"likes":12}`)
	h.refusedUnsent(t, "youtube_get_video", map[string]any{"video": "https://example.com/watch?v=" + testVideo})
	h.toolError(t, "youtube_get_video", map[string]any{"video": "x"}, `invalid_argument: "x" is not a video id or URL`)
}

func TestTranscript(t *testing.T) {
	h := newHarness(t)
	h.answerPublicReads(t)
	h.wantJSON(t, transcriptTool, map[string]any{"video": testVideo},
		`{"untrusted":true,"video_id":"`+testVideo+`","language":"en","generated":true,"text":"Good morning dear friends Bye"}`)
	h.wantJSON(t, transcriptTool, map[string]any{"video": testVideo, "language": "de", "timestamps": true},
		`{"untrusted":true,"video_id":"`+testVideo+`","language":"de","generated":false,"text":"[0:01] Good morning\n[1:05] dear friends\n[1:02:03] Bye"}`)
	h.toolError(t, transcriptTool, map[string]any{"video": testVideo, "language": "it"}, `not_found: language "it" does not exist, the video has: de, en`)
	h.fake.on(pCaptions, reply{})
	h.toolError(t, transcriptTool, map[string]any{"video": testVideo}, "unavailable: youtube gives this transcript only to its own player")
}

func TestLongTranscriptIsPaged(t *testing.T) {
	limits := config.DefaultLimits
	limits.BodyCut = 4 // 20 characters for each page
	h := newHarnessWith(t, limits)
	h.answerPublicReads(t)
	args := map[string]any{"video": testVideo}
	var pages []string
	for {
		var out transcriptOut
		h.result(t, transcriptTool, args, &out)
		pages = append(pages, out.Text)
		if out.NextPageToken == "" || len(pages) > 3 {
			break
		}
		args["page_token"] = out.NextPageToken
	}
	if got := strings.Join(pages, "|"); got != "Good morning|dear friends Bye" {
		t.Errorf("pages = %q", got)
	}
	tok := pageToken{Tool: transcriptTool, Query: []string{testVideo, "", "false"}}
	for _, line := range []int{-5, 99} {
		tok.Line = line
		args["page_token"] = tools.EncodePageToken(tok)
		h.result(t, transcriptTool, args, new(transcriptOut))
	}
}

func TestTranscriptPageHoldsALongLine(t *testing.T) {
	lines := []goyoutube.Segment{{Text: "a very long line"}, {Start: time.Second, Text: "b"}}
	if text, n := transcriptPage(lines, false, 5); text != "a very long line" || n != 1 {
		t.Errorf("page = %q, %d lines", text, n)
	}
	if text, n := transcriptPage(nil, false, 5); text != "" || n != 0 {
		t.Errorf("page without lines = %q, %d", text, n)
	}
}

func TestComments(t *testing.T) {
	limits := config.DefaultLimits
	limits.BodyCut = 4
	h := newHarnessWith(t, limits)
	h.answerPublicReads(t)
	args := map[string]any{"video": testVideo, "sort": sortNewest}
	var page commentsOut
	h.result(t, commentsTool, args, &page)
	if len(page.Comments) != 1 || page.Total != "2 Comments" || !page.Untrusted || page.NextPageToken == "" {
		t.Fatalf("page = %+v", page)
	}
	got := page.Comments[0]
	repliesToken := got.RepliesPageToken
	got.RepliesPageToken = ""
	if want := (Comment{
		ID: "c1", Author: "@bob", AuthorID: otherChannel, Text: "Nice", TextTruncated: true, Published: "7 days ago", Likes: "875", Replies: "2",
	}); got != want {
		t.Errorf("comment = %+v, want %+v", got, want)
	}

	h.fake.on(pNext, repliesPage(comment{id: "c1.r1", text: "Yes"}))
	for _, want := range []string{"R1", "R2"} {
		args["page_token"] = repliesToken
		page = commentsOut{}
		h.result(t, commentsTool, args, &page)
		if c := h.last().body["continuation"]; c != want {
			t.Errorf("continuation = %v, want %s", c, want)
		}
		if len(page.Comments) != 1 || page.Comments[0].ParentID != "c1" || page.Comments[0].Text != "Yes" {
			t.Errorf("replies = %+v", page)
		}
		repliesToken = page.NextPageToken
	}
}

func TestThreadOfAComment(t *testing.T) {
	top, first, linked := comment{id: "c1", text: "Which boiler?"}, comment{id: "c1.r1", text: "Red"}, comment{id: "c1.r9", text: "Blue"}
	for name, tc := range map[string]struct {
		id      string
		answers []reply
		want    []string
	}{
		"comment":                 {"c1", []reply{commentSection(top), repliesPage(first)}, []string{"c1", "c1.r1"}},
		"reply on a later page":   {"c1.r9", []reply{commentSection(top, linked), commentSection(top), repliesPage(first)}, []string{"c1", "c1.r9", "c1.r1"}},
		"reply on the first page": {"c1.r1", []reply{commentSection(top, first), commentSection(top), repliesPage(first, linked)}, []string{"c1", "c1.r1", "c1.r9"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.on(pNext, tc.answers...)
			args := map[string]any{"video": testVideo, "comment_id": tc.id}
			var page commentsOut
			h.result(t, commentsTool, args, &page)
			var got []string
			for _, c := range page.Comments {
				got = append(got, c.ID)
				if c.RepliesPageToken != "" {
					t.Errorf("%s has a token for replies that the page holds", c.ID)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("thread = %v, want %v", got, tc.want)
			}
			if c := h.last().body["continuation"]; c != "R1" {
				t.Errorf("continuation = %v, want R1", c)
			}

			args["page_token"] = page.NextPageToken
			h.fake.on(pNext, repliesPage(comment{id: "c1.r20", text: "Green"}))
			page = commentsOut{}
			h.result(t, commentsTool, args, &page)
			if c := h.last().body["continuation"]; c != "R2" || len(page.Comments) != 1 || page.Comments[0].ID != "c1.r20" {
				t.Errorf("continuation = %v, page = %+v", c, page)
			}
			args["comment_id"] = "c2"
			h.refusedUnsent(t, commentsTool, args)
		})
	}
	h := newHarness(t)
	h.fake.on(pNext, commentSection(top))
	h.toolError(t, commentsTool, map[string]any{"video": testVideo, "comment_id": "c7"}, "not_found: ")
}

func TestCommentsTurnedOff(t *testing.T) {
	h := newHarness(t)
	h.fake.on(pNext, in(`"trackingParams":"x"`), in(`"contents":[{"videoPrimaryInfoRenderer":{}},
		{"itemSectionRenderer":{"sectionIdentifier":"comment-item-section","contents":[{"messageRenderer":{}}]}}]`))
	h.toolError(t, commentsTool, map[string]any{"video": testVideo}, "unavailable: the comments of this video are turned off")
}

func TestChannel(t *testing.T) {
	h := newHarness(t)
	h.answerPublicReads(t)
	h.wantJSON(t, "youtube_get_channel", map[string]any{"channel": otherChannel}, `{"untrusted":true,"id":"`+otherChannel+`",
		"url":"https://www.youtube.com/channel/`+otherChannel+`","title":"Bob","handle":"@bob","description":"Engines and boilers",
		"country":"Italy","subscribers":"1K subscribers","views":"5,000 views","videos":"7 videos"}`)
	for _, ref := range []string{"", " ", "two words", "https://example.com/@bob", "a/b"} {
		h.refusedUnsent(t, "youtube_get_channel", map[string]any{"channel": ref})
		h.refusedUnsent(t, channelVideosTool, map[string]any{"channel": ref})
	}
}

func TestChannelVideos(t *testing.T) {
	h := newHarness(t)
	h.answerPublicReads(t)
	args := map[string]any{"channel": otherChannel}
	args["page_token"] = h.wantJSON(t, channelVideosTool, args, `{"untrusted":true,"videos":[`+videoJSON+`]}`)
	h.fake.on("browse T2", in(`"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[]}}]`))
	if next := h.wantJSON(t, channelVideosTool, args, `{"untrusted":true,"videos":[]}`); next != "" {
		t.Errorf("the last page has the token %q", next)
	}
	// The page shows another tab than the asked one, so the channel has no shorts.
	h.wantJSON(t, channelVideosTool, map[string]any{"channel": otherChannel, "tab": "shorts"}, `{"untrusted":true,"videos":[]}`)
}

func TestPlaylist(t *testing.T) {
	h := newHarness(t)
	h.answerPublicReads(t)
	next := h.wantJSON(t, playlistTool, map[string]any{"playlist": "https://www.youtube.com/playlist?list=PLtest"}, `{"untrusted":true,"id":"PLtest",
		"url":"https://www.youtube.com/playlist?list=PLtest","title":"Engines","owner_id":"`+otherChannel+`","owner_name":"Bob",
		"description":"All engines","count":"100 videos","views":"9 views","updated":"Updated today","videos":[`+videoJSON+`]}`)
	if next == "" {
		t.Error("no page token")
	}
	h.refusedUnsent(t, playlistTool, map[string]any{"playlist": "https://www.youtube.com/watch?v=" + testVideo})
	h.fake.on("browse VLPLtest", in(`"alerts":[{"alertRenderer":{"type":"ERROR","text":{"simpleText":"The playlist does not exist."}}}]`))
	h.toolError(t, playlistTool, map[string]any{"playlist": "PLtest"}, "not_found: ")
}
