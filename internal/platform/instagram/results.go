package instagram

import (
	"cmp"
	"math"
	"net/url"
	"slices"
	"time"

	"github.com/CappyT/go-instagram/model"

	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	siteURL = "https://www.instagram.com/"

	productReel = "clips"

	kindPhoto    = "photo"
	kindVideo    = "video"
	kindReel     = "reel"
	kindCarousel = "carousel"
)

// Author is who wrote a post or a comment.
type Author struct {
	Username string `json:"username,omitempty"`
	Name     string `json:"name,omitempty"`
	Verified bool   `json:"verified,omitzero"`
}

// Post is one post item.
type Post struct {
	ID            string `json:"id"`
	URL           string `json:"url,omitempty"`
	Author        Author `json:"author"`
	Kind          string `json:"kind,omitempty"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	PublishedAt   string `json:"published_at,omitempty"`
	// Likes and Views are absent when the author hides them.
	Likes        *int `json:"likes,omitempty"`
	Comments     int  `json:"comments"`
	Reposts      int  `json:"reposts"`
	CountsHidden bool `json:"counts_hidden,omitzero"`
	// Views is absent for 0: go-instagram does not tell it from a count that
	// Instagram did not send.
	Views           int      `json:"views,omitzero"`
	DurationSeconds int      `json:"duration_seconds,omitzero"`
	Items           int      `json:"items,omitzero"`
	Location        string   `json:"location,omitempty"`
	Coauthors       []string `json:"coauthors,omitempty"`
	Tagged          []string `json:"tagged,omitempty"`
	Liked           bool     `json:"liked,omitzero"`
}

// CommentFields are the fields that a comment and a reply share.
type CommentFields struct {
	ID            string `json:"id"`
	Author        Author `json:"author"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	CreatedAt     string `json:"created_at,omitempty"`
	Likes         int    `json:"likes"`
	ReplyCount    int    `json:"reply_count"`
	Pinned        bool   `json:"pinned,omitzero"`
}

// Comment is one comment with the replies that Instagram embeds.
type Comment struct {
	CommentFields
	Replies []CommentFields `json:"replies"`
}

// Profile is the profile of one user.
type Profile struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	URL          string `json:"url"`
	Name         string `json:"name,omitempty"`
	Bio          string `json:"bio,omitempty"`
	BioTruncated bool   `json:"bio_truncated,omitzero"`
	Links        []Link `json:"links"`
	Category     string `json:"category,omitempty"`
	AccountType  string `json:"account_type,omitempty"`
	Private      bool   `json:"private,omitzero"`
	Verified     bool   `json:"verified,omitzero"`
	Followers    int    `json:"followers"`
	Following    int    `json:"following"`
	Posts        int    `json:"posts"`
	// FollowedByAccount and FollowsAccount are absent when Instagram sends no
	// relation, as for the Account's own profile.
	FollowedByAccount *bool `json:"followed_by_account,omitempty"`
	FollowsAccount    *bool `json:"follows_account,omitempty"`
}

// Link is one link of a profile.
type Link struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url"`
}

var accountTypes = map[model.Int]string{1: "personal", 2: "business", 3: "creator"}

// unixTime formats a unix time in seconds as RFC 3339 UTC, or "" for 0.
func unixTime(sec model.Int) string {
	if sec == 0 {
		return ""
	}
	return tools.TimeString(time.Unix(sec.Int64(), 0))
}

func profileURL(username string) string { return siteURL + url.PathEscape(username) + "/" }

func newAuthor(u *model.User) Author {
	if u == nil {
		return Author{}
	}
	return Author{Username: u.Username, Name: u.FullName, Verified: u.IsVerified}
}

func postURL(m model.Media) string {
	switch {
	case m.Code == "":
		return ""
	case m.ProductType == productReel:
		return siteURL + "reel/" + m.Code + "/"
	}
	return siteURL + "p/" + m.Code + "/"
}

func postKind(m model.Media) string {
	switch {
	case m.ProductType == productReel:
		return kindReel
	case m.MediaType == 1:
		return kindPhoto
	case m.MediaType == 2:
		return kindVideo
	case m.MediaType == 8:
		return kindCarousel
	}
	return ""
}

func newPost(m model.Media, bodyCut int) Post {
	out := Post{
		ID:              m.PK.String(),
		URL:             postURL(m),
		Author:          newAuthor(m.User),
		Kind:            postKind(m),
		PublishedAt:     unixTime(m.TakenAt),
		Comments:        int(m.CommentCount),
		Reposts:         int(m.RepostCount),
		CountsHidden:    m.LikeAndViewCountsDisabled,
		DurationSeconds: int(math.Round(m.VideoDuration)),
		Tagged:          tagged(m),
		Liked:           m.HasLiked,
	}
	if m.Caption != nil {
		out.Text, out.TextTruncated = tools.Cut(m.Caption.Text, bodyCut)
	}
	if !m.LikeAndViewCountsDisabled {
		out.Likes = new(int(m.LikeCount))
		if out.Kind == kindVideo || out.Kind == kindReel {
			out.Views = int(cmp.Or(m.PlayCount, m.IGPlayCount, m.ViewCount))
		}
	}
	if out.Kind == kindCarousel {
		out.Items = cmp.Or(int(m.CarouselMediaCount), len(m.CarouselMedia))
	}
	if m.Location != nil {
		out.Location = m.Location.Name
	}
	for _, u := range m.CoauthorProducers {
		out.Coauthors = append(out.Coauthors, u.Username)
	}
	return out
}

// tagged returns the users tagged in m. Instagram tags them on each item of a
// carousel.
func tagged(m model.Media) []string {
	var out []string
	for _, item := range append([]model.Media{m}, m.CarouselMedia...) {
		if item.Usertags == nil {
			continue
		}
		for _, tag := range item.Usertags.In {
			if tag.User != nil && !slices.Contains(out, tag.User.Username) {
				out = append(out, tag.User.Username)
			}
		}
	}
	return out
}

func newCommentFields(c model.Comment, bodyCut int) CommentFields {
	text, cut := tools.Cut(c.Text, bodyCut)
	return CommentFields{
		ID:            c.PK.String(),
		Author:        newAuthor(c.User),
		Text:          text,
		TextTruncated: cut,
		CreatedAt:     unixTime(cmp.Or(c.CreatedAtUTC, c.CreatedAt)),
		Likes:         int(c.CommentLikeCount),
		ReplyCount:    int(c.ChildCommentCount),
		Pinned:        c.Pinned,
	}
}

func newComments(comments []model.Comment, bodyCut int) []Comment {
	out := []Comment{}
	for _, c := range comments {
		item := Comment{CommentFields: newCommentFields(c, bodyCut), Replies: []CommentFields{}}
		for _, r := range c.PreviewChildComments {
			item.Replies = append(item.Replies, newCommentFields(r, bodyCut))
		}
		out = append(out, item)
	}
	return out
}

func newProfile(u *model.User, bodyCut int) Profile {
	out := Profile{
		ID:          u.UserID().String(),
		Username:    u.Username,
		URL:         profileURL(u.Username),
		Name:        u.FullName,
		Links:       []Link{},
		Category:    cmp.Or(u.Category, u.BusinessCategoryName),
		AccountType: accountTypes[u.AccountType],
		Private:     u.IsPrivate,
		Verified:    u.IsVerified,
		Followers:   int(u.FollowerCount),
		Following:   int(u.FollowingCount),
		Posts:       int(u.MediaCount),
	}
	out.Bio, out.BioTruncated = tools.Cut(u.Biography, bodyCut)
	for _, l := range u.BioLinks {
		if l.URL != "" {
			out.Links = append(out.Links, Link{Title: l.Title, URL: l.URL})
		}
	}
	if len(out.Links) == 0 && u.ExternalURL != "" {
		out.Links = append(out.Links, Link{URL: u.ExternalURL})
	}
	if f := u.FriendshipStatus; f != nil {
		out.FollowedByAccount, out.FollowsAccount = new(f.Following), new(f.FollowedBy)
	}
	return out
}
