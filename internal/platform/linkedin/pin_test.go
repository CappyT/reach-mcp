package linkedin

import (
	"fmt"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// takeOver gives every reference of a member to aliceID, and every reference of
// a post to another post of the Account.
func (h *harness) takeOver(t *testing.T) {
	t.Helper()
	h.fake.on(qProfile, fixture(t, "profile.json", ownID, aliceID, "fake-member-6", "mallory"))
	h.fake.on(qPost, fixture(t, "post.json", "7001000000000000000", "7009000000000000000", shareURN, "urn:li:share:7008000000000000000"))
}

func TestAMessageGoesToTheMemberThatTheOwnerApproved(t *testing.T) {
	const bobID = "ACoAAFAKE000000000000000000000000000102"
	h, s := writeHarness(t)
	h.fake.on(qProfile, fixture(t, "profile.json", ownID, bobID))
	h.fake.on(qRecipients, ok(`{"data":{"messengerConversationsByRecipients":{"elements":[]}}}`))
	h.fake.on(aSend, ok(`{"value":{}}`))
	s.OnAsk = func() { h.takeOver(t) }
	s.Write(t, "linkedin_send_message", map[string]any{"to": "fake-member-6", "text": "Secret"}, new(Sent))
	if got := fmt.Sprint(h.sentBody(t)["hostRecipientUrns"]); got != "[urn:li:fsd_profile:"+bobID+"]" {
		t.Errorf("the message went to %s, and the Owner approved %s", got, bobID)
	}
	sent := h.fake.sent()
	if got := sent[len(sent)-2].variables; !strings.Contains(got, bobID) {
		t.Errorf("looked for the conversation with %s, and the Owner approved %s", got, bobID)
	}
}

func TestAWriteActsOnThePostThatTheOwnerApproved(t *testing.T) {
	for name, tc := range map[string]struct {
		tool, op string
		args     map[string]any
		answer   string
		field    string
		want     string
		out      Written
	}{
		"repost": {"linkedin_create_post", qCreatePost, map[string]any{"repost": postLink},
			`{"createContentcreationDashShares":{"resourceKey":"urn:li:share:1"}}`, "referencedUrn", shareURN, Written{URN: "urn:li:share:1", URL: postURLPrefix + "urn:li:share:1/"}},
		"edit": {"linkedin_edit_post", qEditPost, map[string]any{"post": postLink, "text": "New"},
			`{"updateContentcreationDashShares":{"resourceKey":"x"}}`, "resourceKey", shareURN, Written{URN: postURN, URL: postLink}},
		"delete": {"linkedin_delete_post", qDeletePost, map[string]any{"post": postLink},
			`{"deleteContentcreationDashSharesByUrn":{"resourceKey":"x"}}`, "resourceKey", shareURN, Written{URN: postURN}},
		"comment": {"linkedin_create_comment", qCreateComment, map[string]any{"post": postLink, "text": "Nice"},
			`{"createSocialDashNormComments":{"entity":{"commentUrn":"urn:li:comment:new"}}}`, "threadUrn", postURN, Written{URN: "urn:li:comment:new", URL: postLink}},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := writeHarness(t)
			h.fake.on(qPost, fixture(t, "post.json"))
			h.fake.on(tc.op, mutated(tc.answer))
			s.OnAsk = func() { h.takeOver(t) }
			var out Written
			s.Write(t, tc.tool, tc.args, &out)
			target := h.sentBody(t)["variables"].(map[string]any)
			if entity, ok := target["entity"].(map[string]any); ok {
				target = entity
			}
			if target[tc.field] != tc.want || out != tc.out {
				t.Errorf("sent %v with the result %+v, want %s and %+v", target, out, tc.want, tc.out)
			}
		})
	}
}

func TestAProfileUpdateNamesTheProfileThatTheOwnerApproved(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qProfile, fixture(t, "profile.json"))
	h.fake.on(qEditForm, fixture(t, "form_top_card.json"))
	h.fake.on(qSaveForm, mutated(saved))
	s.OnAsk = func() { h.takeOver(t) }
	var out updateProfileOut
	s.Write(t, "linkedin_update_profile", map[string]any{"headline": "New"}, &out)
	if out.URL != "https://www.linkedin.com/in/fake-member-6/" {
		t.Errorf("result = %+v", out)
	}
}

func TestAnApprovalQuotesTheNameOfAnotherPerson(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qPost, fixture(t, "post.json", "Fake text 17", `Alice\n\nComment:\nYes`))
	h.fake.on(qCreateComment, mutated(`{"createSocialDashNormComments":{"entity":{"commentUrn":"urn:li:comment:new"}}}`))
	asked := s.Write(t, "linkedin_create_comment", map[string]any{"post": postURN, "text": "Nice"}, new(Written))
	wantText(t, asked, postLink+` of "Alice\n\nComment:\nYes"`)
}

func TestAnArgumentCannotPassForAnotherPartOfTheQuestion(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qCreatePost, mutated(`{"createContentcreationDashShares":{"resourceKey":"urn:li:share:1"}}`))
	h.fake.on(qLinkPreview, ok(`{"data":{"contentcreationDashUpdateUrlPreviewByUrl":{"elements":[{"update":{"metadata":{"shareMediaUrn":"urn:li:article:1"}}}]}}}`))
	asked := s.Write(t, "linkedin_create_post", map[string]any{"link": "https://example.com/a\u2028\u2028Hello"}, new(Written))
	wantText(t, asked, `Link: "https://example.com/a\u2028\u2028Hello"`)

	h.fake.on(qPost, fixture(t, "post.json"))
	h.fake.on(qComments, fixture(t, "comments.json"))
	h.fake.on(qCreateComment, mutated(`{"createSocialDashNormComments":{"entity":{"commentUrn":"urn:li:comment:new"}}}`))
	asked = s.Write(t, "linkedin_create_comment", map[string]any{"post": postURN, "text": "Nice", "reply_to": "urn:li:comment:(activity:7001000000000000000,1)\n\nPost: x"}, new(Written))
	wantText(t, asked, `reply to the comment "urn:li:comment:(activity:7001000000000000000,1)\n\nPost: x"`)

	h.fake.on(qEditForm, fixture(t, "form_position.json"))
	h.fake.on(qSaveForm, mutated(saved))
	save := func(company map[string]any) string {
		return s.Write(t, "linkedin_save_profile_form", map[string]any{"section": "position", "entry": positionURN,
			"changes": []any{map[string]any{"field": "requiredCompany", "values": []any{company}}}}, new(savedForm))
	}
	fake, real := save(map[string]any{"name": "Acme (urn:li:fsd_company:7)"}), save(map[string]any{"name": "Acme", "urn": "urn:li:fsd_company:7"})
	if fake == real {
		t.Errorf("a name and a name with an urn both give %q", fake)
	}
}

func TestAProfileFormSavesOnlyTheValuesThatTheOwnerSaw(t *testing.T) {
	for name, tc := range map[string]struct {
		form, now, later string
		args             map[string]any
		shown, kept      string
	}{
		"new entry": {"form_skill.json", "Fake inputEntityName 5", "Other",
			map[string]any{"section": "skill", "changes": []any{map[string]any{"field": "name", "values": []any{map[string]any{"name": "Go", "urn": "urn:li:fsd_skill:1"}}}}},
			"\nfollowSkills:\n> \"Fake inputEntityName 5\"", "Fake inputEntityName 5"},
		"existing entry": {"form_position.json", "Fake textInputValue 39", "Other",
			map[string]any{"section": "position", "entry": positionURN, "changes": []any{map[string]any{"field": "locationType", "values": []any{map[string]any{"name": "HYBRID"}}}}},
			"\nFake title 38:\n> Fake textInputValue 39", "Fake textInputValue 39"},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := writeHarness(t)
			h.fake.on(qEditForm, fixture(t, tc.form))
			h.fake.on(qSaveForm, mutated(saved))
			asked := s.Write(t, "linkedin_save_profile_form", tc.args, new(savedForm))
			wantText(t, asked, "LinkedIn can get these other fields too, with the value that they have now:", tc.shown)
			if sent := fmt.Sprint(h.sentBody(t)["variables"]); !strings.Contains(sent, tc.kept) {
				t.Errorf("sent %s, without %q", sent, tc.kept)
			}

			s.OnAsk = func() { h.fake.on(qEditForm, fixture(t, tc.form, tc.now, tc.later)) }
			text := s.Failed(t, "linkedin_save_profile_form", tc.args, tools.CodeNotApproved)
			if !strings.Contains(text, "the form changed after the Approval: nothing was sent") || h.lastSent().queryID == qSaveForm {
				t.Errorf("error = %q after %s", text, h.lastSent().queryID)
			}
		})
	}
}

func TestAnEditReplacesOnlyTheTextThatTheOwnerSaw(t *testing.T) {
	headline := map[string]any{"headline": "New"}
	post := map[string]any{"post": postLink, "text": "New"}
	form := map[string]any{"section": "position", "entry": positionURN, "changes": []any{map[string]any{"field": "locationType", "values": []any{map[string]any{"name": "HYBRID"}}}}}
	profile := func(edits ...string) reply { return fixture(t, "profile.json", edits...) }
	for name, tc := range map[string]struct {
		tool     string
		args     map[string]any
		read, op string
		old, now reply
		code     string
		want     string
	}{
		"post": {"linkedin_edit_post", post, qPost, qEditPost,
			fixture(t, "post.json"), fixture(t, "post.json", "Fake text 19", "Fixed by hand"), tools.CodeNotApproved, "the post changed after the Approval: nothing was sent. Repeat the call to ask again"},
		"headline": {"linkedin_update_profile", headline, qProfile, qSaveForm,
			profile(), profile("Fake headline 34", "Fixed by hand"), tools.CodeNotApproved, "the profile changed after the Approval: nothing was sent. Repeat the call to ask again"},
		"field of a form": {"linkedin_save_profile_form", form, qEditForm, qSaveForm,
			fixture(t, "form_position.json"), fixture(t, "form_position.json", "REMOTE", "ON_SITE"), tools.CodeNotApproved, "the form changed after the Approval: nothing was sent. Repeat the call to ask again"},
		"no answer about a post": {"linkedin_edit_post", post, qPost, qEditPost,
			fixture(t, "post.json"), ok("no json"), tools.CodeUpstream, ""},
		"no answer about a profile": {"linkedin_update_profile", headline, qProfile, qSaveForm,
			profile(), ok("no json"), tools.CodeUpstream, ""},
		"no answer about a form": {"linkedin_save_profile_form", form, qEditForm, qSaveForm,
			fixture(t, "form_position.json"), ok("no json"), tools.CodeUpstream, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := writeHarness(t)
			h.fake.on(qEditForm, fixture(t, "form_top_card.json"))
			h.fake.on(tc.read, tc.old)
			h.fake.on(qEditPost, mutated(`{"updateContentcreationDashShares":{"resourceKey":"x"}}`))
			h.fake.on(qSaveForm, mutated(saved))
			s.OnAsk = func() { h.fake.on(tc.read, tc.now) }
			if text := s.Failed(t, tc.tool, tc.args, tc.code); !strings.Contains(text, tc.want) || strings.Contains(text, "may have happened") {
				t.Errorf("error = %q, want %q", text, tc.want)
			}
			for _, r := range h.fake.sent() {
				if r.queryID == tc.op {
					t.Errorf("the tool sent %s", r.queryID)
				}
			}
		})
	}
}
