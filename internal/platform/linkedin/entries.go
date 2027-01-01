package linkedin

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/profile"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const profileFormTool = "linkedin_get_profile_form"

// sections maps the section argument to the edit form of LinkedIn.
var sections = map[string]profile.Section{
	"position":      profile.SectionPosition,
	"education":     profile.SectionEducation,
	"skill":         profile.SectionSkill,
	"certification": profile.SectionCertification,
}

var sectionNames = []any{"position", "education", "skill", "certification"}

// FormValue is one value of a form field: a text, a name with or without its
// urn, or a period.
type FormValue struct {
	Text  string `json:"text,omitempty" jsonschema:"value of a field of kind text"`
	Name  string `json:"name,omitempty" jsonschema:"value of a field of kind choice"`
	URN   string `json:"urn,omitempty" jsonschema:"urn of the choice, when the option has one"`
	Start string `json:"start,omitempty" jsonschema:"first month of a field of kind period, YYYY-MM or YYYY"`
	End   string `json:"end,omitempty" jsonschema:"last month of a field of kind period, YYYY-MM or YYYY; leave it out for a period that still runs"`
}

// The kinds of a form field.
const (
	kindText   = "text"
	kindPeriod = "period"
	kindChoice = "choice"
)

// FormField is one field of an entry.
type FormField struct {
	Field    string `json:"field"`
	Label    string `json:"label,omitempty"`
	Kind     string `json:"kind"`
	Required bool   `json:"required,omitzero"`
	// FreeText reports a choice that accepts a name outside its options.
	FreeText bool        `json:"free_text,omitzero"`
	Options  []FormValue `json:"options,omitempty"`
	Values   []FormValue `json:"values"`
}

// Entry is one entry of a section.
type Entry struct {
	URN  string `json:"urn"`
	Name string `json:"name"`
}

func fieldKind(f profile.Field) string {
	switch f.Kind {
	case "gaiText", "singleLineText", "multilineText":
		return kindText
	case "dateRange":
		return kindPeriod
	}
	return kindChoice
}

func newFormValue(v profile.Value) FormValue {
	out := FormValue{Text: v.Text}
	if v.Entity != nil {
		out.Name, out.URN = v.Entity.Name, v.Entity.URN
	}
	if v.Period != nil {
		out.Start, out.End = dateString(v.Period.Start), dateString(v.Period.End)
	}
	return out
}

func newFormField(f profile.Field) FormField {
	out := FormField{Field: f.Name, Label: f.Label, Kind: fieldKind(f), Required: f.Required, FreeText: f.FreeText, Values: []FormValue{}}
	for _, o := range f.Options {
		out.Options = append(out.Options, newFormValue(o.Value))
	}
	for _, v := range f.Values {
		out.Values = append(out.Values, newFormValue(v))
	}
	return out
}

// value converts v for the field f.
func (v FormValue) value(f profile.Field) (profile.Value, error) {
	kind := fieldKind(f)
	period := v.Start != "" || v.End != ""
	choice := v.Name != "" || v.URN != ""
	if (kind == kindText) != (v.Text != "") || (kind == kindPeriod) != period || (kind == kindChoice) != choice {
		return profile.Value{}, tools.Invalid(fmt.Sprintf("the field %q is of kind %s and takes only a value of that kind", f.Name, kind))
	}
	switch kind {
	case kindText:
		return profile.Value{Text: v.Text}, nil
	case kindPeriod:
		start, err := parseMonth(v.Start)
		if err != nil {
			return profile.Value{}, err
		}
		end, err := parseMonth(v.End)
		if err != nil {
			return profile.Value{}, err
		}
		return profile.Value{Period: &profile.Period{Start: start, End: end}}, nil
	}
	if len(f.Options) > 0 && !f.FreeText && !slices.ContainsFunc(f.Options, func(o profile.Option) bool { return newFormValue(o.Value) == v }) {
		return profile.Value{}, tools.Invalid(fmt.Sprintf("the value of %q is not one of its options in %s", f.Name, profileFormTool))
	}
	return profile.Value{Entity: &profile.EntityValue{Name: v.Name, URN: v.URN}}, nil
}

// parseMonth reads YYYY-MM or YYYY, and returns nil for an empty text.
func parseMonth(s string) (*profile.Date, error) {
	if s == "" {
		return nil, nil
	}
	if t, err := time.Parse("2006-01", s); err == nil {
		return &profile.Date{Year: t.Year(), Month: t.Month()}, nil
	}
	t, err := time.Parse("2006", s)
	if err != nil {
		return nil, tools.Invalid(fmt.Sprintf("%q is not YYYY-MM or YYYY", s))
	}
	return &profile.Date{Year: t.Year()}, nil
}

// describeValues shows the values of a form field in an Approval. A Client gives
// the name and the urn of a choice separately, and LinkedIn links the entry to
// the urn, so both are there. A text that stands alone keeps its lines, unless
// its first character makes it look like a list of quoted values.
func describeValues(values []profile.Value) string {
	if len(values) == 1 && values[0].Text != "" && !strings.HasPrefix(values[0].Text, `"`) {
		return values[0].Text
	}
	var out []string
	for _, v := range values {
		out = append(out, describeValue(v))
	}
	return strings.Join(out, ", ")
}

func describeValue(v profile.Value) string {
	switch {
	case v.Period != nil:
		return dateString(v.Period.Start) + " - " + dateString(v.Period.End)
	case v.Entity != nil && v.Entity.Name != "" && v.Entity.URN != "":
		return fmt.Sprintf("%q (%q)", v.Entity.Name, v.Entity.URN)
	case v.Entity != nil && v.Entity.URN != "":
		return fmt.Sprintf("urn %q", v.Entity.URN)
	case v.Entity != nil:
		return strconv.Quote(v.Entity.Name)
	case v.Bool != nil:
		return strconv.FormatBool(*v.Bool)
	case v.Integer != nil:
		return strconv.Itoa(*v.Integer)
	case v.Location != nil:
		return fmt.Sprintf("place %q, postal code %q", v.Location.GeoURN, v.Location.PostalCode)
	case v.URN != "":
		return fmt.Sprintf("urn %q", v.URN)
	case v.Text != "":
		return strconv.Quote(v.Text)
	}
	return "a value of an unknown kind"
}

type profileFormIn struct {
	Common
	Section string `json:"section" jsonschema:"part of the profile"`
	Entry   string `json:"entry,omitempty" jsonschema:"urn of the entry to edit, from the entries of a call without entry; leave it out for a new entry"`
}

type profileFormOut struct {
	Untrusted bool        `json:"untrusted"`
	Entries   []Entry     `json:"entries,omitempty"`
	Fields    []FormField `json:"fields"`
}

func (a *Adapter) profileFormTool() server.Tool {
	return addToolIn(a, toolsetPublish, profileFormTool, profileFormDescription, map[string][]any{"section": sectionNames},
		func(ctx context.Context, c *call, in profileFormIn) (profileFormOut, error) {
			form, err := c.profileForm(ctx, in.Section, in.Entry)
			if err != nil {
				return profileFormOut{}, err
			}
			out := profileFormOut{Untrusted: true, Fields: []FormField{}}
			for _, f := range form.Fields {
				out.Fields = append(out.Fields, newFormField(f))
			}
			if in.Entry == "" {
				p, err := c.ownProfile(ctx)
				if err != nil {
					return profileFormOut{}, err
				}
				out.Entries = entries(p, in.Section)
			}
			return out, nil
		})
}

func entries(p *profile.Profile, section string) []Entry {
	var out []Entry
	add := func(urn string, names ...string) {
		if urn != "" {
			names = slices.DeleteFunc(names, func(s string) bool { return s == "" })
			out = append(out, Entry{URN: urn, Name: strings.Join(names, ", ")})
		}
	}
	switch section {
	case "position":
		for _, e := range p.Positions {
			add(e.URN, e.Title, e.Company)
		}
	case "education":
		for _, e := range p.Education {
			add(e.URN, e.School, e.Degree)
		}
	case "certification":
		for _, e := range p.Certifications {
			add(e.URN, e.Name, e.Authority)
		}
	case "skill":
		for i, name := range p.Skills {
			if i < len(p.SkillURNs) {
				add(p.SkillURNs[i], name)
			}
		}
	}
	return out
}

func (c *call) profileForm(ctx context.Context, section, entry string) (*profile.Form, error) {
	own, err := c.member(ctx, "")
	if err != nil {
		return nil, err
	}
	if entry != "" && (!strings.HasPrefix(entry, "urn:li:fsd_") || !strings.Contains(entry, ":("+own+",")) {
		return nil, tools.Invalid(fmt.Sprintf("entry is not an entry urn that %s gives for account %q", profileFormTool, c.account))
	}
	var form *profile.Form
	err = c.do(ctx, "profile.EditForm", func(ctx context.Context, gc *gql.Client) (err error) {
		form, err = profile.New(gc).EditForm(ctx, sections[section], entry)
		return err
	})
	return form, err
}

type fieldChange struct {
	Field  string      `json:"field" jsonschema:"field name from linkedin_get_profile_form"`
	Values []FormValue `json:"values" jsonschema:"new value; an empty list clears the field"`
}

type saveProfileFormIn struct {
	profileFormIn
	Changes []fieldChange `json:"changes" jsonschema:"fields to change; every other field stays as it is"`
}

type savedForm struct {
	Entry string `json:"entry,omitempty"`
}

func (a *Adapter) saveProfileFormTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "linkedin_save_profile_form", Description: saveProfileFormDescription, Toolset: toolsetPublish, Destructive: true,
		Shape: func(tool *mcp.Tool) {
			s := server.SchemaFor[saveProfileFormIn]()
			s.Properties["section"].Enum = sectionNames
			s.Properties["changes"].MinItems = new(1)
			tool.InputSchema = s
		},
	}, describeSave, saveForm)
}

func describeSave(ctx context.Context, c *call, in saveProfileFormIn) (string, pin, error) {
	form, err := c.profileForm(ctx, in.Section, in.Entry)
	if err != nil {
		return "", pin{}, err
	}
	changes, err := formChanges(form, in.Changes)
	if err != nil {
		return "", pin{}, err
	}
	var b strings.Builder
	if in.Entry == "" {
		fmt.Fprintf(&b, "add a %s to the profile", in.Section)
	} else {
		fmt.Fprintf(&b, "edit a %s of the profile\n%s", in.Section, title(form))
	}
	var shown server.Changes
	for _, ch := range in.Changes {
		f := field(form, ch.Field)
		shown = append(shown, server.Change{Label: cmp.Or(f.Label, f.Name), Old: describeValues(f.Values), New: new(describeValues(changes[f.Name]))})
	}
	b.WriteString(shown.String())
	// SaveForm sends some of these back, and go-linkedin does not tell which ones.
	heading := "\n\nLinkedIn can get these other fields too, with the value that they have now:"
	for _, f := range form.Fields {
		if _, named := changes[f.Name]; !named && len(f.Values) > 0 {
			fmt.Fprintf(&b, "%s\n%s:\n%s", heading, cmp.Or(f.Label, f.Name), tools.Quote(describeValues(f.Values), 0))
			heading = ""
		}
	}
	return b.String(), pin{Form: filledFields(form)}, nil
}

// saveForm reads the form again, because SaveForm needs one that EditForm made.
func saveForm(ctx context.Context, c *call, in saveProfileFormIn, p pin) (savedForm, error) {
	form, err := c.profileForm(ctx, in.Section, in.Entry)
	if err != nil {
		return savedForm{}, server.BeforeWrite(err)
	}
	if !slices.EqualFunc(filledFields(form), p.Form, func(a, b formField) bool { return reflect.DeepEqual(a, b) }) {
		return savedForm{}, server.ChangedSince("form")
	}
	changes, err := formChanges(form, in.Changes)
	if err != nil {
		return savedForm{}, err
	}
	var urn string
	err = c.do(ctx, opSaveForm, func(ctx context.Context, gc *gql.Client) (err error) {
		urn, err = profile.New(gc).SaveForm(ctx, form, changes)
		return err
	})
	return savedForm{Entry: cmp.Or(urn, in.Entry)}, err
}

// formField is a field with its current value.
type formField struct {
	Field  string          `json:"field"`
	Values []profile.Value `json:"values"`
}

func filledFields(form *profile.Form) []formField {
	var out []formField
	for _, f := range form.Fields {
		if len(f.Values) > 0 {
			out = append(out, formField{Field: f.Name, Values: f.Values})
		}
	}
	return out
}

func field(form *profile.Form, name string) *profile.Field {
	i := slices.IndexFunc(form.Fields, func(f profile.Field) bool { return f.Name == name })
	if i < 0 {
		return nil
	}
	return &form.Fields[i]
}

// title names the entry of form by its required choices, such as the title and
// the company of a position.
func title(form *profile.Form) string {
	var out []string
	for _, f := range form.Fields {
		if f.Required && fieldKind(f) == kindChoice {
			out = append(out, describeValues(f.Values))
		}
	}
	return strings.Join(out, ", ")
}

// formChanges converts changes for form.
func formChanges(form *profile.Form, changes []fieldChange) (map[string][]profile.Value, error) {
	out := map[string][]profile.Value{}
	for _, ch := range changes {
		f := field(form, ch.Field)
		if f == nil {
			return nil, tools.Invalid(fmt.Sprintf("the form has no field %q", ch.Field))
		}
		if _, twice := out[f.Name]; twice {
			return nil, tools.Invalid(fmt.Sprintf("the field %q is there twice", f.Name))
		}
		if len(ch.Values) == 0 && f.Required {
			return nil, tools.Invalid(fmt.Sprintf("the field %q is required and cannot be cleared", f.Name))
		}
		values := []profile.Value{}
		for _, v := range ch.Values {
			value, err := v.value(*f)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		out[f.Name] = values
	}
	return out, nil
}
