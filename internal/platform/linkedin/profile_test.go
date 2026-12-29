package linkedin

import (
	"testing"
	"time"
)

func TestProfileResult(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qProfile, fixture(t, "profile.json"))
	h.wantJSON(t, "linkedin_get_profile", map[string]any{"member": "https://www.linkedin.com/in/fake-member-6/"}, `{
		"untrusted": true,
		"profile_id": "`+ownID+`", "public_id": "fake-member-6", "url": "https://www.linkedin.com/in/fake-member-6/",
		"name": "Fake firstName 25 Fake lastName 32", "headline": "Fake headline 34", "summary": "Fake summary 35",
		"location": "Fake defaultLocalizedName 62", "industry": "Fake name 33",
		"followers": 15, "connections": 34,
		"positions": [
			{"title": "Fake title 41", "company": "Fake companyName 39", "employment_type": "Fake name 38", "description": "Fake description 40", "start": "2020-03"},
			{"title": "Fake title 48", "company": "Fake companyName 46", "employment_type": "Fake name 45", "location": "Fake locationName 44", "description": "Fake description 47", "start": "2020-03"}
		],
		"education": [{"school": "Fake schoolName 3", "degree": "Fake degreeName 2", "field": "Fake fieldOfStudy 4"}],
		"skills": ["Fake name 30", "Fake name 31"], "skill_count": 39,
		"certifications": [
			{"name": "Fake name 9", "authority": "Fake authority 8", "url": "https://www.linkedin.com/fake/15", "start": "2020-03", "end": "2020-03"},
			{"name": "Fake name 17", "authority": "Fake authority 16", "url": "https://www.linkedin.com/fake/23", "start": "2020-03"}
		]
	}`)
	if got, want := h.lastSent().variables, "(memberIdentity:fake-member-6)"; got != want {
		t.Errorf("variables = %s, want %s", got, want)
	}
}

func TestProfileWithoutMemberIsTheAccounts(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qProfile, fixture(t, "profile.json"))
	h.result(t, "linkedin_get_profile", nil, new(profileOut))
	if got, want := h.lastSent().variables, "(memberIdentity:"+ownID+")"; got != want {
		t.Errorf("variables = %s, want %s", got, want)
	}
}

func TestMemberOutOfReach(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qProfile, fixture(t, "not_found.json"))
	h.fake.on(qLookup, fixture(t, "not_found.json"))
	h.toolError(t, "linkedin_get_profile", map[string]any{"member": "nobody"}, "not_found: ")
	h.toolError(t, memberPostsTool, map[string]any{"member": "nobody"}, "not_found: ")
	h.refusedUnsent(t, "linkedin_get_profile", map[string]any{"member": "urn:li:company:1"})
}

func TestOwnPosts(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qMemberPosts, fixture(t, "member_posts.json"))
	var page postsOut
	h.result(t, memberPostsTool, nil, &page)
	if got, want := h.lastSent().variables, "(count:10,profileUrn:urn%3Ali%3Afsd_profile%3A"+ownID+",start:0)"; got != want {
		t.Errorf("variables = %s, want %s", got, want)
	}
	if !page.Untrusted || len(page.Posts) != 3 {
		t.Fatalf("page = %+v", page)
	}
	own, repost, quote := page.Posts[0], page.Posts[1], page.Posts[2]
	if own.Impressions == nil || *own.Impressions != 21 {
		t.Errorf("own post = %+v", own)
	}
	if repost.Impressions != nil || repost.Context == "" || !repost.Liked {
		t.Errorf("repost = %+v", repost)
	}
	if quote.Reshared == nil || quote.Reshared.Text != "Fake text 55" || quote.Reshared.Media.Kind != "entity" {
		t.Errorf("quote = %+v", quote)
	}
}

func TestMemberPostsTokenBindsTheMember(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qMemberPosts, fixture(t, "member_posts.json"))
	var page postsOut
	h.result(t, memberPostsTool, nil, &page)
	h.refusedUnsent(t, memberPostsTool, map[string]any{"member": "fake-member", "page_token": page.NextPageToken})

	h.fake.on(qMe, fixture(t, "me.json", ownID, "ACoAAOTHER"))
	if _, err := h.s.ImportAccount(t.Context(), otherAccount, "other-cookie"); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(time.Minute)
	h.refusedUnsent(t, memberPostsTool, map[string]any{"account": otherAccount, "page_token": page.NextPageToken})
	h.result(t, memberPostsTool, map[string]any{"member": ownID, "page_token": page.NextPageToken}, &page)
}
