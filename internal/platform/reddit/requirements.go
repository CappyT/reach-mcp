package reddit

import (
	"context"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/posts"
	"github.com/CappyT/reach-mcp/internal/server"
)

type requirementsIn struct {
	Common
	Subreddit string `json:"subreddit" jsonschema:"subreddit name, with or without the r/ prefix"`
}

// PostRequirements are the limits a subreddit puts on a post. A limit that the
// subreddit did not set is absent.
type PostRequirements struct {
	Subreddit            string   `json:"subreddit" reddit:"Subreddit.Name"`
	FlairRequired        bool     `json:"flair_required" reddit:"PostRequirements.IsFlairRequired"`
	TitleMinLength       int64    `json:"title_min_length,omitzero" reddit:"PostRequirements.TitleTextMinLength"`
	TitleMaxLength       int64    `json:"title_max_length,omitzero" reddit:"PostRequirements.TitleTextMaxLength"`
	TitleRequiredStrings []string `json:"title_required_strings,omitempty" reddit:"PostRequirements.TitleRequiredStrings"`
	TitleBlockedStrings  []string `json:"title_blocked_strings,omitempty" reddit:"PostRequirements.TitleBlacklistedStrings"`
	TitleRegexes         []string `json:"title_regexes,omitempty" reddit:"PostRequirements.TitleRegexes"`
	BodyPolicy           string   `json:"body_policy,omitempty" reddit:"PostRequirements.BodyRestrictionPolicy"`
	BodyRequiredStrings  []string `json:"body_required_strings,omitempty" reddit:"PostRequirements.BodyRequiredStrings"`
	BodyBlockedStrings   []string `json:"body_blocked_strings,omitempty" reddit:"PostRequirements.BodyBlacklistedStrings"`
	BodyRegexes          []string `json:"body_regexes,omitempty" reddit:"PostRequirements.BodyRegexes"`
	AllowedDomains       []string `json:"allowed_domains,omitempty" reddit:"PostRequirements.DomainWhitelist"`
	BlockedDomains       []string `json:"blocked_domains,omitempty" reddit:"PostRequirements.DomainBlacklist"`
	GalleryMinItems      int64    `json:"gallery_min_items,omitzero" reddit:"PostRequirements.GalleryMinItems"`
	GalleryMaxItems      int64    `json:"gallery_max_items,omitzero" reddit:"PostRequirements.GalleryMaxItems"`
	GalleryCaptions      string   `json:"gallery_captions,omitempty" reddit:"PostRequirements.GalleryCaptionsRequirement"`
	GalleryURLs          string   `json:"gallery_urls,omitempty" reddit:"PostRequirements.GalleryUrlsRequirement"`
	Guidelines           string   `json:"guidelines,omitempty" reddit:"PostRequirements.GuidelinesText"`
	Untrusted            bool     `json:"untrusted"`
}

func (a *Adapter) requirementsTool() server.Tool {
	return addTool(a, "reddit_get_post_requirements",
		"Get the technical limits that a subreddit puts on a new post: title and body rules, link domains, gallery limits and flair. A limit that is absent is not set. Read the rules of the subreddit with reddit_get_subreddit."+untrustedNote,
		nil, getRequirements)
}

func getRequirements(ctx context.Context, c *call, in requirementsIn) (PostRequirements, error) {
	sub, err := c.subreddit(ctx, in.Subreddit)
	if err != nil {
		return PostRequirements{}, err
	}
	var req *posts.Requirements
	err = c.do(ctx, "GetPostRequirements", func(ctx context.Context, gc *gql.Client) (err error) {
		req, err = posts.GetRequirements(ctx, gc, sub.ID, false)
		return err
	})
	if err != nil {
		return PostRequirements{}, err
	}
	out := PostRequirements{Subreddit: sub.Name, Untrusted: true}
	if r := req.PostRequirements; r != nil {
		out.FlairRequired = r.IsFlairRequired
		out.TitleMinLength = r.TitleTextMinLength.Int64()
		out.TitleMaxLength = r.TitleTextMaxLength.Int64()
		out.TitleRequiredStrings = r.TitleRequiredStrings
		out.TitleBlockedStrings = r.TitleBlacklistedStrings
		out.TitleRegexes = r.TitleRegexes
		out.BodyPolicy = setPolicy(r.BodyRestrictionPolicy)
		out.BodyRequiredStrings = r.BodyRequiredStrings
		out.BodyBlockedStrings = r.BodyBlacklistedStrings
		out.BodyRegexes = r.BodyRegexes
		out.AllowedDomains = r.DomainWhitelist
		out.BlockedDomains = r.DomainBlacklist
		out.GalleryMinItems = r.GalleryMinItems.Int64()
		out.GalleryMaxItems = r.GalleryMaxItems.Int64()
		out.GalleryCaptions = setPolicy(r.GalleryCaptionsRequirement)
		out.GalleryURLs = setPolicy(r.GalleryUrlsRequirement)
		out.Guidelines = r.GuidelinesText
	}
	return out, nil
}

// setPolicy returns "" for NONE, the value of a policy that the subreddit did
// not set.
func setPolicy(policy string) string {
	if policy == "NONE" {
		return ""
	}
	return policy
}
