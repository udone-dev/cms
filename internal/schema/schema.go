// Package schema defines the normalized CMS schema IR and config parsers.
package schema

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

var (
	slugTemplatePattern = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}`)
	slugInvalidChars    = regexp.MustCompile(`[^a-z0-9_-]+`)
	slugMultiHyphen     = regexp.MustCompile(`-+`)
)

// ErrValidation is returned when entry data fails schema validation.
var ErrValidation = errors.New("schema: validation failed")

// Schema is the normalized intermediate representation of a CMS configuration.
type Schema struct {
	Backend      Backend      `json:"backend"`
	I18n         I18n         `json:"i18n"`
	SiteURL      string       `json:"siteUrl,omitempty"`
	MediaFolder  string       `json:"mediaFolder,omitempty"`
	PublicFolder string       `json:"publicFolder,omitempty"`
	Authors      []Author     `json:"authors,omitempty"`
	Collections  []Collection `json:"collections"`

	// Build is for the server only: the editor has no use for a command line.
	Build Build `json:"-"`
}

// Author is someone an "authors" field can name. Entries store the ID.
type Author struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// HasAuthor reports whether the config lists an author with this ID.
func (s *Schema) HasAuthor(id string) bool {
	return slices.ContainsFunc(s.Authors, func(a Author) bool { return a.ID == id })
}

// Build is how the site is built: a shell command, and the directory it writes.
type Build struct {
	Command string
	Output  string
}

// Backend describes the optional Git backend metadata from config.yml.
type Backend struct {
	Name   string `json:"name,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// I18n configures multi-locale content layout.
type I18n struct {
	Structure     string   `json:"structure,omitempty"`
	Locales       []string `json:"locales,omitempty"`
	DefaultLocale string   `json:"defaultLocale,omitempty"`
}

// Collection describes a folder-based content collection.
type Collection struct {
	Name           string   `json:"name"`
	Label          string   `json:"label,omitempty"`
	LabelSingular  string   `json:"labelSingular,omitempty"`
	Folder         string   `json:"folder"`
	I18n           bool     `json:"i18n"`
	Create         bool     `json:"create"`
	Delete         bool     `json:"delete"`
	Slug           string   `json:"slug,omitempty"`
	PreviewPath    string   `json:"previewPath,omitempty"`
	DraftPath      string   `json:"draftPath,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	SortableFields []string `json:"sortableFields,omitempty"`
	Fields         []Field  `json:"fields"`
}

// Field describes one editable field in a collection or nested object/list.
type Field struct {
	Name       string   `json:"name"`
	Label      string   `json:"label,omitempty"`
	Widget     string   `json:"widget"`
	Required   bool     `json:"required"`
	Hint       string   `json:"hint,omitempty"`
	Default    any      `json:"default,omitempty"`
	I18n       string   `json:"i18n,omitempty"`
	Format     string   `json:"format,omitempty"`
	DateFormat string   `json:"dateFormat,omitempty"`
	TimeFormat any      `json:"timeFormat,omitempty"`
	PickerUTC  bool     `json:"pickerUtc,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Options    []string `json:"options,omitempty"`
	Fields     []Field  `json:"fields,omitempty"`
}

// Collection returns the named collection if it exists.
func (s *Schema) Collection(name string) (*Collection, bool) {
	for i := range s.Collections {
		if s.Collections[i].Name == name {
			return &s.Collections[i], true
		}
	}
	return nil, false
}

// ValidateEntry checks that required top-level fields are present and non-empty,
// and that authors fields name listed authors.
func ValidateEntry(col *Collection, data map[string]any) error {
	for _, field := range col.Fields {
		if field.Widget == authorsWidget {
			if err := validateAuthors(field, data[field.Name]); err != nil {
				return err
			}
		}
		if !field.Required {
			continue
		}
		val, ok := data[field.Name]
		if !ok || isEmptyValue(val) {
			return fmt.Errorf("%w: missing required field %q in collection %q", ErrValidation, field.Name, col.Name)
		}
	}
	return nil
}

func validateAuthors(field Field, val any) error {
	if val == nil {
		return nil
	}
	ids, ok := val.([]any)
	if !ok {
		return fmt.Errorf("%w: field %q must be a list of authors", ErrValidation, field.Name)
	}
	for _, item := range ids {
		id, ok := item.(string)
		if !ok || !slices.Contains(field.Options, id) {
			return fmt.Errorf("%w: field %q names %v, who is not in the config's authors", ErrValidation, field.Name, item)
		}
	}
	return nil
}

func isEmptyValue(val any) bool {
	if val == nil {
		return true
	}
	switch v := val.(type) {
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	default:
		return false
	}
}

// authorsWidget is a list of author IDs; its Options are the IDs it accepts.
const authorsWidget = "authors"

var supportedWidgets = []string{
	authorsWidget,
	"string",
	"text",
	"markdown",
	"datetime",
	"image",
	"select",
	"boolean",
	"number",
	"object",
	"list",
}

type rawConfig struct {
	Backend      rawBackend      `yaml:"backend"`
	I18n         rawI18n         `yaml:"i18n"`
	SiteURL      string          `yaml:"site_url"`
	MediaFolder  string          `yaml:"media_folder"`
	PublicFolder string          `yaml:"public_folder"`
	Build        rawBuild        `yaml:"build"`
	Authors      []rawAuthor     `yaml:"authors"`
	Collections  []rawCollection `yaml:"collections"`
}

type rawBuild struct {
	Command string `yaml:"command"`
	Output  string `yaml:"output"`
}

type rawAuthor struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
}

type rawBackend struct {
	Name   string `yaml:"name"`
	Repo   string `yaml:"repo"`
	Branch string `yaml:"branch"`
}

type rawI18n struct {
	Structure     string   `yaml:"structure"`
	Locales       []string `yaml:"locales"`
	DefaultLocale string   `yaml:"default_locale"`
}

type rawCollection struct {
	Name           string     `yaml:"name"`
	Label          string     `yaml:"label"`
	LabelSingular  string     `yaml:"label_singular"`
	Folder         string     `yaml:"folder"`
	I18n           bool       `yaml:"i18n"`
	Create         *bool      `yaml:"create"`
	Delete         *bool      `yaml:"delete"`
	Slug           string     `yaml:"slug"`
	PreviewPath    string     `yaml:"preview_path"`
	DraftPath      string     `yaml:"draft_path"`
	Summary        string     `yaml:"summary"`
	SortableFields []string   `yaml:"sortable_fields"`
	Fields         []rawField `yaml:"fields"`
}

type rawField struct {
	Name       string     `yaml:"name"`
	Label      string     `yaml:"label"`
	Widget     string     `yaml:"widget"`
	Required   *bool      `yaml:"required"`
	Hint       string     `yaml:"hint"`
	Default    any        `yaml:"default"`
	I18n       any        `yaml:"i18n"`
	Format     string     `yaml:"format"`
	DateFormat any        `yaml:"date_format"`
	TimeFormat any        `yaml:"time_format"`
	PickerUTC  bool       `yaml:"picker_utc"`
	Summary    string     `yaml:"summary"`
	Options    []any      `yaml:"options"`
	Fields     []rawField `yaml:"fields"`
}

// ParseDecapConfig parses a Sveltia / Decap config.yml compatibility subset
// into the normalized Schema IR.
func ParseDecapConfig(data []byte) (*Schema, error) {
	var raw rawConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}

	i18n := I18n{
		Structure:     raw.I18n.Structure,
		Locales:       raw.I18n.Locales,
		DefaultLocale: raw.I18n.DefaultLocale,
	}
	if i18n.DefaultLocale == "" && len(i18n.Locales) > 0 {
		i18n.DefaultLocale = i18n.Locales[0]
	}

	build, err := convertBuild(raw.Build)
	if err != nil {
		return nil, err
	}
	authors, err := convertAuthors(raw.Authors)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(raw.Collections))
	collections := make([]Collection, 0, len(raw.Collections))
	for _, rc := range raw.Collections {
		if rc.Name == "" {
			return nil, fmt.Errorf("collection name must not be empty")
		}
		if rc.Folder == "" {
			return nil, fmt.Errorf("collection %q folder must not be empty", rc.Name)
		}
		if _, exists := seen[rc.Name]; exists {
			return nil, fmt.Errorf("duplicate collection name %q", rc.Name)
		}
		seen[rc.Name] = struct{}{}

		fields, err := convertFields(rc.Fields)
		if err != nil {
			return nil, fmt.Errorf("collection %q: %w", rc.Name, err)
		}
		if err := bindAuthors(fields, authors); err != nil {
			return nil, fmt.Errorf("collection %q: %w", rc.Name, err)
		}

		create := true
		if rc.Create != nil {
			create = *rc.Create
		}
		del := true
		if rc.Delete != nil {
			del = *rc.Delete
		}

		collections = append(collections, Collection{
			Name:           rc.Name,
			Label:          rc.Label,
			LabelSingular:  rc.LabelSingular,
			Folder:         rc.Folder,
			I18n:           rc.I18n,
			Create:         create,
			Delete:         del,
			Slug:           rc.Slug,
			PreviewPath:    strings.TrimSpace(rc.PreviewPath),
			DraftPath:      strings.TrimSpace(rc.DraftPath),
			Summary:        rc.Summary,
			SortableFields: rc.SortableFields,
			Fields:         fields,
		})
	}

	return &Schema{
		Backend: Backend{
			Name:   raw.Backend.Name,
			Repo:   raw.Backend.Repo,
			Branch: raw.Backend.Branch,
		},
		I18n:         i18n,
		SiteURL:      strings.TrimSpace(raw.SiteURL),
		MediaFolder:  raw.MediaFolder,
		PublicFolder: raw.PublicFolder,
		Authors:      authors,
		Collections:  collections,
		Build:        build,
	}, nil
}

func convertBuild(raw rawBuild) (Build, error) {
	build := Build{Command: strings.TrimSpace(raw.Command), Output: strings.TrimSpace(raw.Output)}
	// The output is served and copied, so a config file cannot point it elsewhere.
	if build.Output != "" && (!filepath.IsLocal(build.Output) || filepath.Clean(build.Output) == ".") {
		return Build{}, fmt.Errorf("build.output must be a directory inside the site: %q", raw.Output)
	}
	return build, nil
}

func convertAuthors(raw []rawAuthor) ([]Author, error) {
	authors := make([]Author, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, ra := range raw {
		if ra.ID == "" {
			return nil, fmt.Errorf("author id must not be empty")
		}
		if _, exists := seen[ra.ID]; exists {
			return nil, fmt.Errorf("duplicate author id %q", ra.ID)
		}
		seen[ra.ID] = struct{}{}
		name := ra.Name
		if name == "" {
			name = ra.ID
		}
		authors = append(authors, Author{ID: ra.ID, Name: name})
	}
	return authors, nil
}

// bindAuthors gives the authors fields of a collection the IDs they accept.
func bindAuthors(fields []Field, authors []Author) error {
	for i := range fields {
		for _, nested := range fields[i].Fields {
			if nested.Widget == authorsWidget {
				return fmt.Errorf("field %q: an authors field cannot be nested", nested.Name)
			}
		}
		if fields[i].Widget != authorsWidget {
			continue
		}
		if len(authors) == 0 {
			return fmt.Errorf("field %q needs the config to list authors", fields[i].Name)
		}
		ids := make([]string, len(authors))
		for j, a := range authors {
			ids[j] = a.ID
		}
		fields[i].Options = ids
	}
	return nil
}

func convertFields(raw []rawField) ([]Field, error) {
	fields := make([]Field, 0, len(raw))
	for _, rf := range raw {
		if rf.Name == "" {
			return nil, fmt.Errorf("field name must not be empty")
		}
		widget := rf.Widget
		if widget == "" {
			widget = "string"
		}
		if !slices.Contains(supportedWidgets, widget) {
			return nil, fmt.Errorf("field %q has unsupported widget %q", rf.Name, widget)
		}

		required := true
		if rf.Required != nil {
			required = *rf.Required
		}

		nested, err := convertFields(rf.Fields)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", rf.Name, err)
		}

		fields = append(fields, Field{
			Name:       rf.Name,
			Label:      rf.Label,
			Widget:     widget,
			Required:   required,
			Hint:       rf.Hint,
			Default:    rf.Default,
			I18n:       normalizeI18nMode(rf.I18n),
			Format:     rf.Format,
			DateFormat: stringifyDateFormat(rf.DateFormat),
			TimeFormat: normalizeTimeFormat(rf.TimeFormat),
			PickerUTC:  rf.PickerUTC,
			Summary:    rf.Summary,
			Options:    normalizeOptions(rf.Options),
			Fields:     nested,
		})
	}
	return fields, nil
}

func normalizeI18nMode(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "translate"
		}
		return "none"
	case string:
		return x
	default:
		return ""
	}
}

func stringifyDateFormat(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func normalizeTimeFormat(v any) any {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x
	default:
		return nil
	}
}

// ExpandSlug resolves a Decap/Sveltia slug template (supporting {{year}}, {{month}},
// {{day}}, {{slug}}, and {{fields.<name>}}) and sanitizes the result to an ASCII slug.
func ExpandSlug(tmpl string, fields map[string]any, fallback string, now time.Time) string {
	if strings.TrimSpace(tmpl) == "" {
		return sanitizeSlug(fallback)
	}
	expanded := slugTemplatePattern.ReplaceAllStringFunc(tmpl, func(match string) string {
		sub := slugTemplatePattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return ""
		}
		key := sub[1]
		switch key {
		case "year":
			return now.Format("2006")
		case "month":
			return now.Format("01")
		case "day":
			return now.Format("02")
		case "slug":
			return fallback
		default:
			if strings.HasPrefix(key, "fields.") {
				fieldKey := strings.TrimPrefix(key, "fields.")
				if v, ok := fields[fieldKey]; ok && v != nil {
					return fmt.Sprint(v)
				}
			}
			return ""
		}
	})
	if clean := sanitizeSlug(expanded); clean != "" {
		return clean
	}
	return sanitizeSlug(fallback)
}

func sanitizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = slugInvalidChars.ReplaceAllString(s, "-")
	s = slugMultiHyphen.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	return s
}

func normalizeOptions(raw []any) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		switch v := item.(type) {
		case string:
			out = append(out, v)
		case map[string]any:
			if val, ok := v["value"].(string); ok {
				out = append(out, val)
			}
		}
	}
	return out
}
