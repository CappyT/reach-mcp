package instagram

import (
	"slices"
	"strings"
	"testing"
)

func TestDescriptionsWarnAboutUserText(t *testing.T) {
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
		"instagram_get_comments", "instagram_get_messages", "instagram_get_notifications", "instagram_get_post", "instagram_get_profile",
		"instagram_get_user_posts", "instagram_list_conversations", "instagram_search",
	}; !slices.Equal(warned, want) {
		t.Errorf("tools with the note = %v, want %v", warned, want)
	}
}
