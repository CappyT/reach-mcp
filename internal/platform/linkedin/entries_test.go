package linkedin

import (
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/tools"
)

const positionURN = "urn:li:fsd_profilePosition:(" + ownID + ",5005)"

func TestProfileForm(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qProfile, fixture(t, "profile.json"))
	h.fake.on(qEditForm, fixture(t, "form_position.json"))
	var out profileFormOut
	s.Read(t, profileFormTool, map[string]any{"section": "position", "entry": positionURN}, &out)
	fields := map[string]FormField{}
	for _, f := range out.Fields {
		fields[f.Field] = f
	}
	if len(out.Entries) != 0 || !strings.Contains(h.lastSent().variables, "5005") {
		t.Errorf("entries = %+v after %s", out.Entries, h.lastSent().variables)
	}
	if f := fields["dateRange"]; f.Kind != kindPeriod || !f.Required || len(f.Values) != 1 || f.Values[0] != (FormValue{Start: "2021-03"}) {
		t.Errorf("dateRange = %+v", f)
	}
	if f := fields["locationType"]; f.Kind != kindChoice || len(f.Options) != 3 || f.Options[1] != (FormValue{Name: "HYBRID"}) || f.Values[0].Name != "REMOTE" {
		t.Errorf("locationType = %+v", f)
	}
	if f := fields["description"]; f.Kind != kindText || f.Values[0].Text != "Fake textInputValue 39" {
		t.Errorf("description = %+v", f)
	}

	h.fake.on(qEditForm, fixture(t, "form_skill.json"))
	var skill profileFormOut
	s.Read(t, profileFormTool, map[string]any{"section": "skill"}, &skill)
	if len(skill.Entries) != 2 || !strings.HasPrefix(skill.Entries[0].URN, "urn:li:fsd_skill:(") || skill.Entries[0].Name == "" {
		t.Errorf("entries = %+v", skill.Entries)
	}
	s.Refused(t, profileFormTool, map[string]any{"section": "position", "entry": strings.Replace(positionURN, ownID, aliceID, 1)}, tools.CodeInvalidArgument)
}

func TestSaveProfileForm(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qEditForm, fixture(t, "form_position.json"))
	h.fake.on(qSaveForm, mutated(saved))
	save := func(changes ...any) map[string]any {
		return map[string]any{"section": "position", "entry": positionURN, "changes": changes}
	}
	change := func(field string, values ...any) any {
		if values == nil {
			values = []any{}
		}
		return map[string]any{"field": field, "values": values}
	}
	var out savedForm
	asked := s.Write(t, "linkedin_save_profile_form", save(
		change("dateRange", map[string]any{"start": "2021-03", "end": "2024"}),
		change("locationType", map[string]any{"name": "HYBRID"}),
	), &out)
	wantText(t, asked, "edit a position of the profile\n\"Fake inputEntityName 6\", \"Fake optionText 16\"\n", "now:\n> 2021-03 - \n", "new:\n> 2021-03 - 2024", "now:\n> \"REMOTE\"", "new:\n> \"HYBRID\"")
	const element = `"formElementUrn":"urn:li:fsd_profileEditFormElement:(POSITION,` + positionURN + `,/`
	h.wantVariables(t, `{"formElementInputs":[
		{`+element+`dateRange)","formElementInputValues":[{"dateRangeInputValue":{"start":{"year":2021,"month":3},"end":{"year":2024}}}]},
		{`+element+`locationType)","formElementInputValues":[{"entityInputValue":{"inputEntityName":"HYBRID"}}]},
		{`+element+`description)","formElementInputValues":[{"textInputValue":"Fake textInputValue 39"}]}]}`)
	if out.Entry != positionURN {
		t.Errorf("result = %+v", out)
	}
	asked = s.Write(t, "linkedin_save_profile_form", save(change("headline")), &out)
	wantText(t, asked, "new:\n(empty)")
	asked = s.Write(t, "linkedin_save_profile_form", save(change("requiredCompany", map[string]any{"name": "Acme", "urn": "urn:li:fsd_company:7"})), &out)
	wantText(t, asked, "new:\n> \"Acme\" (\"urn:li:fsd_company:7\")")

	for name, ch := range map[string]any{
		"unknown field":            change("salary", map[string]any{"text": "x"}),
		"cleared required field":   change("title"),
		"value of another kind":    change("description", map[string]any{"name": "x"}),
		"empty value":              change("description", map[string]any{}),
		"value out of the options": change("locationType", map[string]any{"name": "MOON"}),
		"bad month":                change("dateRange", map[string]any{"start": "March 2021"}),
	} {
		t.Run(name, func(t *testing.T) {
			s.Refused(t, "linkedin_save_profile_form", save(ch), tools.CodeInvalidArgument)
		})
	}
}
