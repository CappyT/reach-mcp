package linkedin

import "testing"

func TestPostByURL(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qPost, fixture(t, "post.json"))
	h.wantJSON(t, "linkedin_get_post",
		map[string]any{"post": "https://www.linkedin.com/posts/fake-activity-7001000000000000000-AbCd?utm_source=share"},
		`{
			"untrusted": true,
			"urn": "urn:li:activity:7001000000000000000",
			"url": "https://www.linkedin.com/posts/fake-activity-7001000000000000000-AbCd",
			"author": {"name": "Fake text 17", "headline": "Fake text 16", "url": "https://www.linkedin.com/in/fake-18", "profile_id": "`+ownID+`"},
			"text": "Fake text 19",
			"published_at": "2022-11-23T01:54:32Z",
			"media": {"kind": "image"},
			"reactions": 17, "comments": 18, "reposts": 21, "impressions": 22,
			"reactions_by_type": {"ENTERTAINMENT": 19, "LIKE": 20}
		}`)
}

func TestReferenceThatIsNotAPost(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	for _, ref := range []string{"hello", "https://example.com/feed/update/" + activity} {
		h.refusedUnsent(t, "linkedin_get_post", map[string]any{"post": ref})
		h.refusedUnsent(t, commentsTool, map[string]any{"post": ref})
	}
}

func TestPostThatDoesNotExist(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qPost, graphQLError(500))
	for _, tool := range []string{"linkedin_get_post", commentsTool} {
		h.toolError(t, tool, map[string]any{"post": activity},
			"upstream: linkedin answered status 500 for the post: it does not exist, or LinkedIn failed")
	}
}
