package linkedin

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	postURN  = "urn:li:activity:7001000000000000000"
	postLink = "https://www.linkedin.com/posts/fake-activity-7001000000000000000-AbCd"
	shareURN = "urn:li:share:7002000000000000000"
	saved    = `{"doSaveFormIdentityDashProfileEditFormPages":{"result":{}}}`
)

// mutated answers a mutation with data, in the envelope of LinkedIn.
func mutated(data string) reply {
	return ok(`{"value":{"data":` + data + `},"$metadata":{"isGraphQLActionResponse":true}}`)
}

func wantText(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("the Owner saw %q, without %q", text, p)
		}
	}
}

// wantVariables fails the test unless the variables of the newest mutation are
// want.
func (h *harness) wantVariables(t *testing.T, want string) {
	t.Helper()
	var exp any
	if err := json.Unmarshal([]byte(want), &exp); err != nil {
		t.Fatal(err)
	}
	if got := h.sentBody(t)["variables"]; !reflect.DeepEqual(got, exp) {
		text, _ := json.Marshal(got)
		t.Errorf("sent %s\nwant %s", text, want)
	}
}

func TestCreatePost(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qPost, fixture(t, "post.json"))
	h.fake.on(qCreatePost, mutated(`{"createContentcreationDashShares":{"resourceKey":"urn:li:share:1"}}`))
	var out Written
	asked := s.Write(t, "linkedin_create_post", map[string]any{"text": "Hello"}, &out)
	if asked != "linkedin/main: new post\n\nVisible to: anyone\n\nHello" {
		t.Errorf("the Owner saw %q", asked)
	}
	entity := h.sentBody(t)["variables"].(map[string]any)["entity"].(map[string]any)
	if text := entity["commentary"].(map[string]any)["text"]; text != "Hello" || out != (Written{URN: "urn:li:share:1", URL: postURLPrefix + "urn:li:share:1/"}) {
		t.Errorf("sent %v, result %+v", entity, out)
	}

	asked = s.Write(t, "linkedin_create_post", map[string]any{"repost": postLink, "visibility": "connections"}, &out)
	wantText(t, asked, "repost of "+postLink+" of \"Fake text 17\"", "> Fake text 19", "Visible to: connections")
	entity = h.sentBody(t)["variables"].(map[string]any)["entity"].(map[string]any)
	if entity["referencedUrn"] != shareURN || entity["visibilityDataUnion"].(map[string]any)["visibilityType"] != "CONNECTIONS_ONLY" {
		t.Errorf("sent %v", entity)
	}

	s.Refused(t, "linkedin_create_post", nil, tools.CodeInvalidArgument)
	s.Refused(t, "linkedin_create_post", map[string]any{"repost": postLink, "link": "https://example.com"}, tools.CodeInvalidArgument)
}

func TestEditAndDeleteAnOwnPost(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qPost, fixture(t, "post.json"))
	h.fake.on(qEditPost, mutated(`{"updateContentcreationDashShares":{"resourceKey":"x"}}`))
	h.fake.on(qDeletePost, mutated(`{"deleteContentcreationDashSharesByUrn":{"resourceKey":"x"}}`))
	var out Written
	asked := s.Write(t, "linkedin_edit_post", map[string]any{"post": postURN, "text": "New"}, &out)
	wantText(t, asked, "edit the post "+postLink, "Text, now:\n> Fake text 19", "Text, new:\n> New")
	entity := h.sentBody(t)["variables"].(map[string]any)["entity"].(map[string]any)
	if entity["resourceKey"] != shareURN || out != (Written{URN: postURN, URL: postLink}) {
		t.Errorf("sent %v, result %+v", entity, out)
	}
	asked = s.Write(t, "linkedin_delete_post", map[string]any{"post": postURN}, &out)
	wantText(t, asked, "delete the post "+postLink, "> Fake text 19")
	h.wantVariables(t, `{"resourceKey":"`+shareURN+`"}`)

	h.fake.on(qDeletePost, graphQLError(403))
	if text := s.Failed(t, "linkedin_delete_post", map[string]any{"post": postURN}, tools.CodeUpstream); !strings.Contains(text, "status 403") {
		t.Errorf("error = %q", text)
	}
	h.fake.on(qPost, fixture(t, "post.json", ownID, aliceID))
	s.Refused(t, "linkedin_edit_post", map[string]any{"post": postURN, "text": "x"}, tools.CodeInvalidArgument)
	s.Refused(t, "linkedin_delete_post", map[string]any{"post": postURN}, tools.CodeInvalidArgument)
}

func TestCreateComment(t *testing.T) {
	const comment = "urn:li:comment:(activity:7001000000000000000,6000000000000001)"
	h, s := writeHarness(t)
	h.fake.on(qPost, fixture(t, "post.json"))
	h.fake.on(qComments, fixture(t, "comments.json"))
	h.fake.on(qCreateComment, mutated(`{"createSocialDashNormComments":{"entity":{"commentUrn":"urn:li:comment:new"}}}`))
	var out Written
	asked := s.Write(t, "linkedin_create_comment", map[string]any{"post": postURN, "text": "Nice"}, &out)
	wantText(t, asked, "comment on the post "+postLink, "> Fake text 19", "Comment:\nNice")
	entity := h.sentBody(t)["variables"].(map[string]any)["entity"].(map[string]any)
	if entity["threadUrn"] != postURN || out != (Written{URN: "urn:li:comment:new", URL: postLink}) {
		t.Errorf("sent %v, result %+v", entity, out)
	}
	asked = s.Write(t, "linkedin_create_comment", map[string]any{"post": postURN, "text": "Nice", "reply_to": comment}, &out)
	wantText(t, asked, "reply to the comment of \"Fake", "Post: "+postLink, "Comment:\nNice")
	if entity := h.sentBody(t)["variables"].(map[string]any)["entity"].(map[string]any); entity["threadUrn"] != comment {
		t.Errorf("sent %v", entity)
	}
	for name, args := range map[string]map[string]any{
		"blank text":              {"post": postURN, "text": " "},
		"no comment urn":          {"post": postURN, "text": "x", "reply_to": "6000000000000001"},
		"comment of another post": {"post": postURN, "text": "x", "reply_to": strings.Replace(comment, "7001", "7009", 1)},
	} {
		t.Run(name, func(t *testing.T) { s.Refused(t, "linkedin_create_comment", args, tools.CodeInvalidArgument) })
	}
}

func TestUpdateProfile(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qProfile, fixture(t, "profile.json"))
	h.fake.on(qSaveForm, mutated(saved))

	h.fake.on(qEditForm, fixture(t, "form_top_card.json"))
	asked := s.Write(t, "linkedin_update_profile", map[string]any{"headline": "New headline"}, new(updateProfileOut))
	wantText(t, asked, "Headline, now:\n> Fake", "Headline, new:\n> New headline")
	if strings.Contains(asked, "About, ") {
		t.Errorf("the Owner saw %q", asked)
	}
	h.wantVariables(t, `{"formElementInputs":[{"formElementUrn":"urn:li:fsd_profileEditFormElement:(TOP_CARD,urn:li:fsd_profile:`+ownID+`,/headline)",
		"formElementInputValues":[{"textInputValue":"New headline"}]}]}`)

	h.fake.on(qEditForm, fixture(t, "form_top_card.json"), fixture(t, "form_summary.json"))
	s.Write(t, "linkedin_update_profile", map[string]any{"headline": "New headline", "about": "New about"}, new(updateProfileOut))
	h.wantVariables(t, `{"formElementInputs":[{"formElementUrn":"urn:li:fsd_profileEditFormElement:(SUMMARY,urn:li:fsd_profile:`+ownID+`,/summary)",
		"formElementInputValues":[{"textInputValue":"New about"}]}]}`)

	const refusal = `{"doSaveFormIdentityDashProfileEditFormPages":{"result":{"saveFailureMessage":{"text":"Too long"}}}}`
	h.fake.on(qEditForm, fixture(t, "form_summary.json"))
	h.fake.on(qSaveForm, mutated(refusal))
	if text := s.Failed(t, "linkedin_update_profile", map[string]any{"about": "New about"}, tools.CodeUpstream); !strings.Contains(text, "Too long") {
		t.Errorf("error = %q", text)
	}
	h.fake.on(qEditForm, fixture(t, "form_top_card.json"), fixture(t, "form_summary.json"))
	h.fake.on(qSaveForm, mutated(saved), mutated(refusal))
	if text := s.Failed(t, "linkedin_update_profile", map[string]any{"headline": "New headline", "about": "New about"}, tools.CodeUpstream); !strings.Contains(text, "the headline is saved") {
		t.Errorf("error = %q", text)
	}
	s.Refused(t, "linkedin_update_profile", nil, tools.CodeInvalidArgument)
	s.Refused(t, "linkedin_update_profile", map[string]any{"headline": " "}, tools.CodeInvalidArgument)
}
