package twitter

import (
	"github.com/CappyT/go-twitter/model"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// Author is a user next to a post, a notification or a chat.
type Author struct {
	ID       string `json:"id,omitempty"`
	Handle   string `json:"handle,omitempty"`
	Name     string `json:"name,omitempty"`
	Verified bool   `json:"verified,omitzero"`
}

// PostFields are the fields of a post and of the post inside it.
type PostFields struct {
	ID            string `json:"id,omitempty"`
	URL           string `json:"url,omitempty"`
	Author        Author `json:"author,omitzero"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	PublishedAt   string `json:"published_at,omitempty"`
	// ReplyToID is the post that this one answers, and ReplyToHandle its author.
	ReplyToID     string   `json:"reply_to_id,omitempty"`
	ReplyToHandle string   `json:"reply_to_handle,omitempty"`
	Media         []Media  `json:"media,omitempty"`
	Link          *Link    `json:"link,omitempty"`
	Poll          []Choice `json:"poll,omitempty"`
	Article       *Article `json:"article,omitempty"`
	CommunityNote string   `json:"community_note,omitempty"`
	// Counts is absent for a post that X hides.
	Counts     *Counts `json:"counts,omitempty"`
	Pinned     bool    `json:"pinned,omitzero"`
	Liked      bool    `json:"liked,omitzero"`
	Reposted   bool    `json:"reposted,omitzero"`
	Bookmarked bool    `json:"bookmarked,omitzero"`
	// Unavailable is the text that X shows in place of a hidden post, or unreadableMsg.
	Unavailable string `json:"unavailable,omitempty"`
}

// Post is one post. A repost has the original in RepostOf and no text.
type Post struct {
	PostFields
	RepostOf *PostFields `json:"repost_of,omitempty"`
	Quoted   *PostFields `json:"quoted,omitempty"`
}

// Counts are the public numbers of a post. An absent number is one that X did not
// send, as the views of an old post.
type Counts struct {
	Likes     *int64 `json:"likes,omitempty"`
	Reposts   *int64 `json:"reposts,omitempty"`
	Quotes    *int64 `json:"quotes,omitempty"`
	Replies   *int64 `json:"replies,omitempty"`
	Bookmarks *int64 `json:"bookmarks,omitempty"`
	Views     *int64 `json:"views,omitempty"`
}

// Media is a picture or a video of a post.
type Media struct {
	Kind            string `json:"kind"`
	URL             string `json:"url,omitempty"`
	VideoURL        string `json:"video_url,omitempty"`
	AltText         string `json:"alt_text,omitempty"`
	DurationSeconds int    `json:"duration_seconds,omitzero"`
}

// Link is the preview of a link in a post.
type Link struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
}

// Choice is one answer of a poll.
type Choice struct {
	Label string `json:"label"`
	Votes *int64 `json:"votes,omitempty"`
}

// Article is the head of a long-form article.
type Article struct {
	Title   string `json:"title"`
	Preview string `json:"preview,omitempty"`
}

// Profile is the profile of one user.
type Profile struct {
	Author
	URL          string `json:"url,omitempty"`
	Bio          string `json:"bio,omitempty"`
	BioTruncated bool   `json:"bio_truncated,omitzero"`
	Location     string `json:"location,omitempty"`
	Website      string `json:"website,omitempty"`
	// Organization is business or government for a verified organization.
	Organization string `json:"organization,omitempty"`
	JoinedAt     string `json:"joined_at,omitempty"`
	Protected    bool   `json:"protected,omitzero"`
	// An absent number is one that X did not send. A search sends none of them.
	Followers *int64 `json:"followers,omitempty"`
	Following *int64 `json:"following,omitempty"`
	Posts     *int64 `json:"posts,omitempty"`
	// FollowedByAccount and FollowsAccount are absent when X sends no relation,
	// as for the Account's own profile.
	FollowedByAccount *bool `json:"followed_by_account,omitempty"`
	FollowsAccount    *bool `json:"follows_account,omitempty"`
	BlockedByAccount  bool  `json:"blocked_by_account,omitzero"`
	// Unreadable tells that go-twitter does not know the form of this user.
	Unreadable bool `json:"unreadable,omitzero"`
}

// unreadableMsg stands in place of a post that go-twitter cannot read.
const unreadableMsg = "go-twitter cannot read this post: X changed its format"

func unavailable(p model.Post) string {
	if p.Unreadable {
		return unreadableMsg
	}
	return p.Unavailable
}

func profileURL(handle string) string { return "https://x.com/" + handle }

func newAuthor(u model.User) Author {
	return Author{ID: u.ID, Handle: u.Handle, Name: u.Name, Verified: u.Verified}
}

func newAuthors(users []model.User) []Author {
	out := []Author{}
	for _, u := range users {
		out = append(out, newAuthor(u))
	}
	return out
}

func newPostFields(p model.Post, bodyCut int) PostFields {
	out := PostFields{
		ID: p.ID, URL: p.URL, Author: newAuthor(p.Author), PublishedAt: tools.TimeString(p.CreatedAt),
		ReplyToID: p.ReplyToID, ReplyToHandle: p.ReplyToHandle,
		Pinned: p.Pinned, Liked: p.Liked, Reposted: p.Reposted, Bookmarked: p.Bookmarked,
		Unavailable: unavailable(p),
	}
	out.Text, out.TextTruncated = tools.Cut(p.Text, bodyCut)
	out.CommunityNote, _ = tools.Cut(p.CommunityNote, bodyCut)
	for _, m := range p.Media {
		out.Media = append(out.Media, Media{Kind: m.Type, URL: m.URL, VideoURL: m.VideoURL, AltText: m.Alt, DurationSeconds: int(m.Duration.Seconds())})
	}
	if p.Card != nil {
		out.Link = &Link{Title: p.Card.Title, URL: p.Card.URL}
	}
	for _, c := range p.Poll {
		out.Poll = append(out.Poll, Choice(c))
	}
	if p.Article != nil {
		out.Article = &Article{Title: p.Article.Title, Preview: p.Article.Preview}
	}
	if out.Unavailable == "" {
		out.Counts = &Counts{
			Likes: p.Counts.Likes, Reposts: p.Counts.Reposts, Quotes: p.Counts.Quotes,
			Replies: p.Counts.Replies, Bookmarks: p.Counts.Bookmarks, Views: p.Counts.Views,
		}
	}
	return out
}

func newPost(p model.Post, bodyCut int) Post {
	out := Post{PostFields: newPostFields(p, bodyCut)}
	quoted := p.Quoted
	if p.RepostOf != nil {
		out.RepostOf = new(newPostFields(*p.RepostOf, bodyCut))
		// The rest repeats the original, with a text that can be cut.
		out.PostFields = PostFields{ID: out.ID, URL: out.URL, Author: out.Author, PublishedAt: out.PublishedAt, Pinned: out.Pinned}
		if quoted == nil {
			quoted = p.RepostOf.Quoted
		}
	}
	if quoted != nil {
		out.Quoted = new(newPostFields(*quoted, bodyCut))
	}
	return out
}

func newPosts(posts []model.Post, bodyCut int) []Post {
	out := []Post{}
	for _, p := range posts {
		out = append(out, newPost(p, bodyCut))
	}
	return out
}

func newProfile(u model.User, bodyCut int) Profile {
	if u.Unreadable {
		return Profile{Author: newAuthor(u), Unreadable: true}
	}
	out := Profile{
		Author: newAuthor(u), URL: profileURL(u.Handle), Location: u.Location, Website: u.Website,
		Organization: organizations[u.VerifiedType], JoinedAt: tools.TimeString(u.CreatedAt), Protected: u.Protected,
		Followers: u.Followers, Following: u.Following, Posts: u.Posts,
	}
	out.Bio, out.BioTruncated = tools.Cut(u.Bio, bodyCut)
	if r := u.Relation; r != nil {
		out.FollowedByAccount, out.FollowsAccount, out.BlockedByAccount = &r.Following, &r.FollowedBy, r.Blocking
	}
	return out
}

var organizations = map[string]string{"Business": "business", "Government": "government"}
