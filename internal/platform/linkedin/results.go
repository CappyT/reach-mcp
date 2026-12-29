package linkedin

import (
	"fmt"
	"time"

	"github.com/CappyT/go-linkedin/model"
	"github.com/CappyT/go-linkedin/profile"
	"github.com/CappyT/go-linkedin/social"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// Author is who wrote a post or a comment.
type Author struct {
	Name      string `json:"name,omitempty"`
	Headline  string `json:"headline,omitempty"`
	URL       string `json:"url,omitempty"`
	ProfileID string `json:"profile_id,omitempty"`
}

// Media is what a post carries next to its text.
type Media struct {
	Kind            string `json:"kind"`
	Title           string `json:"title,omitempty"`
	URL             string `json:"url,omitempty"`
	Pages           int    `json:"pages,omitzero"`
	DurationSeconds int    `json:"duration_seconds,omitzero"`
}

// PostFields are the fields that a post and the original of a repost share. A
// type that contains itself has no inferred schema, so the original is no Post.
type PostFields struct {
	URN           string `json:"urn"`
	URL           string `json:"url,omitempty"`
	Author        Author `json:"author"`
	Context       string `json:"context,omitempty"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	PublishedAt   string `json:"published_at,omitempty"`
	Media         *Media `json:"media,omitempty"`
	Reactions     int    `json:"reactions"`
	Comments      int    `json:"comments"`
	Reposts       int    `json:"reposts"`
	Impressions   *int   `json:"impressions,omitempty"`
	Liked         bool   `json:"liked,omitzero"`
}

// Post is one post item.
type Post struct {
	PostFields
	Reshared *PostFields `json:"reshared,omitempty"`
}

// CommentFields are the fields that a comment and a reply share.
type CommentFields struct {
	URN           string `json:"urn"`
	URL           string `json:"url,omitempty"`
	Author        Author `json:"author"`
	ByPostAuthor  bool   `json:"by_post_author,omitzero"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	CreatedAt     string `json:"created_at,omitempty"`
	Edited        bool   `json:"edited,omitzero"`
	Pinned        bool   `json:"pinned,omitzero"`
	Reactions     int    `json:"reactions"`
	ReplyCount    int    `json:"reply_count"`
}

// Comment is one top-level comment with the replies that LinkedIn embeds.
type Comment struct {
	CommentFields
	Replies []CommentFields `json:"replies"`
}

// Profile is the profile of one member.
type Profile struct {
	ProfileID        string `json:"profile_id"`
	PublicID         string `json:"public_id,omitempty"`
	URL              string `json:"url,omitempty"`
	Name             string `json:"name,omitempty"`
	Headline         string `json:"headline,omitempty"`
	Summary          string `json:"summary,omitempty"`
	SummaryTruncated bool   `json:"summary_truncated,omitzero"`
	Location         string `json:"location,omitempty"`
	Industry         string `json:"industry,omitempty"`
	Followers        int    `json:"followers"`
	// Connections is absent for 0, which LinkedIn sends for a member who hides
	// them.
	Connections    int             `json:"connections,omitzero"`
	Following      bool            `json:"following,omitzero"`
	Positions      []Position      `json:"positions"`
	Education      []Education     `json:"education"`
	Skills         []string        `json:"skills"`
	SkillCount     int             `json:"skill_count"`
	Certifications []Certification `json:"certifications"`
}

// Period is a date range, YYYY-MM or YYYY. A period that still runs has no end.
type Period struct {
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
}

// Position is one job of a profile.
type Position struct {
	Title                string `json:"title,omitempty"`
	Company              string `json:"company,omitempty"`
	EmploymentType       string `json:"employment_type,omitempty"`
	Location             string `json:"location,omitempty"`
	Description          string `json:"description,omitempty"`
	DescriptionTruncated bool   `json:"description_truncated,omitzero"`
	Period
}

// Education is one school entry of a profile.
type Education struct {
	School string `json:"school,omitempty"`
	Degree string `json:"degree,omitempty"`
	Field  string `json:"field,omitempty"`
	Period
}

// Certification is one certification of a profile.
type Certification struct {
	Name      string `json:"name,omitempty"`
	Authority string `json:"authority,omitempty"`
	URL       string `json:"url,omitempty"`
	Period
}

// timeString formats t as RFC 3339 UTC, or "" when unset.
func timeString(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func newAuthor(a model.Actor) Author {
	return Author{Name: a.Name, Headline: a.Headline, URL: a.URL, ProfileID: a.ProfileID}
}

func newMedia(m *model.Media) *Media {
	if m == nil {
		return nil
	}
	out := &Media{Kind: m.Kind, Title: m.Title, URL: m.URL, Pages: m.Pages, DurationSeconds: int(m.Duration.Seconds())}
	// LinkedIn signs the URL of a document, and it expires.
	if m.Kind == "document" {
		out.URL = ""
	}
	return out
}

func newPostFields(p model.Post, bodyCut int) PostFields {
	text, cut := tools.Cut(p.Text, bodyCut)
	return PostFields{
		URN:           p.URN,
		URL:           p.URL,
		Author:        newAuthor(p.Author),
		Context:       p.Header,
		Text:          text,
		TextTruncated: cut,
		PublishedAt:   timeString(p.PublishedAt),
		Media:         newMedia(p.Media),
		Reactions:     p.Reactions,
		Comments:      p.Comments,
		Reposts:       p.Reposts,
		Impressions:   p.Impressions,
		Liked:         p.Liked,
	}
}

func newPost(p model.Post, bodyCut int) Post {
	out := Post{PostFields: newPostFields(p, bodyCut)}
	if p.Reshared != nil {
		out.Reshared = new(newPostFields(*p.Reshared, bodyCut))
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

func newCommentFields(c social.Comment, bodyCut int) CommentFields {
	text, cut := tools.Cut(c.Text, bodyCut)
	return CommentFields{
		URN:           c.URN,
		URL:           c.URL,
		Author:        newAuthor(c.Author),
		ByPostAuthor:  c.ByPostAuthor,
		Text:          text,
		TextTruncated: cut,
		CreatedAt:     timeString(c.CreatedAt),
		Edited:        c.Edited,
		Pinned:        c.Pinned,
		Reactions:     c.Reactions,
		ReplyCount:    c.ReplyCount,
	}
}

func newComment(c social.Comment, bodyCut int) Comment {
	out := Comment{CommentFields: newCommentFields(c, bodyCut), Replies: []CommentFields{}}
	for _, r := range c.Replies {
		out.Replies = append(out.Replies, newCommentFields(r, bodyCut))
	}
	return out
}

func newProfile(p *profile.Profile, bodyCut int) Profile {
	out := Profile{
		ProfileID:      p.ID,
		PublicID:       p.PublicID,
		URL:            p.URL,
		Name:           p.Name(),
		Headline:       p.Headline,
		Location:       p.Location,
		Industry:       p.Industry,
		Followers:      p.Followers,
		Connections:    p.Connections,
		Following:      p.Following,
		Positions:      []Position{},
		Education:      []Education{},
		Skills:         append([]string{}, p.Skills...),
		SkillCount:     p.SkillCount,
		Certifications: []Certification{},
	}
	out.Summary, out.SummaryTruncated = tools.Cut(p.Summary, bodyCut)
	for _, e := range p.Positions {
		pos := Position{Title: e.Title, Company: e.Company, EmploymentType: e.EmploymentType, Location: e.Location, Period: newPeriod(e.Period)}
		pos.Description, pos.DescriptionTruncated = tools.Cut(e.Description, bodyCut)
		out.Positions = append(out.Positions, pos)
	}
	for _, e := range p.Education {
		out.Education = append(out.Education, Education{School: e.School, Degree: e.Degree, Field: e.Field, Period: newPeriod(e.Period)})
	}
	for _, e := range p.Certifications {
		out.Certifications = append(out.Certifications, Certification{Name: e.Name, Authority: e.Authority, URL: e.URL, Period: newPeriod(e.Period)})
	}
	return out
}

func newPeriod(p profile.Period) Period {
	return Period{Start: dateString(p.Start), End: dateString(p.End)}
}

func dateString(d *profile.Date) string {
	switch {
	case d == nil:
		return ""
	case d.Month == 0:
		return fmt.Sprintf("%04d", d.Year)
	}
	return fmt.Sprintf("%04d-%02d", d.Year, d.Month)
}
