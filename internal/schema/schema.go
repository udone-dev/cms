// Package schema defines the normalized CMS schema IR and config parsers.
package schema

import (
	"errors"
	"fmt"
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
	Collections  []Collection `json:"collections"`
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

// ValidateEntry checks that required top-level fields are present and non-empty.
func ValidateEntry(col *Collection, data map[string]any) error {
	for _, field := range col.Fields {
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

var supportedWidgets = []string{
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
	Collections  []rawCollection `yaml:"collections"`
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
		Collections:  collections,
	}, nil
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
