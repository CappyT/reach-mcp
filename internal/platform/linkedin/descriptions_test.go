package linkedin

import (
	"slices"
	"strings"
	"testing"
)

func TestDescriptionsWarnAboutMemberText(t *testing.T) {
	h := newHarness(t)
	res, err := h.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var warned []string
	for _, tool := range res.Tools {
		if strings.HasSuffix(tool.Description, untrustedNote) {
			warned = append(warned, tool.Name)
		}
	}
	slices.Sort(warned)
	if want := []string{
		"linkedin_get_comments", "linkedin_get_feed", "linkedin_get_member_posts", "linkedin_get_messages", "linkedin_get_notifications",
		"linkedin_get_post", "linkedin_get_profile", "linkedin_get_profile_form", "linkedin_list_conversations", "linkedin_search",
	}; !slices.Equal(warned, want) {
		t.Errorf("tools with the note = %v, want %v", warned, want)
	}
}
