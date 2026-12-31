package schema

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDecapConfig(t *testing.T) {
	tests := map[string]struct {
		yaml  string
		check func(t *testing.T, s *Schema)
	}{
		"foalk-site shaped config": {
			yaml: `
backend:
  name: github
  repo: foalk-inc/foalk-site
  branch: content
i18n:
  structure: multiple_folders
  locales: [ja, en]
site_url: https://foalk.co.jp
media_folder: src/content/uploads
public_folder: /uploads
collections:
  - name: company
    label: Company page
    folder: src/content/company
    i18n: true
    create: false
    delete: false
    slug: index
    preview_path: /{{locale}}/
    summary: "{{title}}"
    fields:
      - { name: title, label: Title, widget: string, i18n: true }
      - name: news
        label: News
        widget: list
        required: false
        summary: "{{date}} — {{title}}"
        fields:
          - { name: date, label: Date, widget: datetime, format: "YYYY-MM-DD", date_format: "YYYY.MM.DD", time_format: false, picker_utc: true }
          - { name: title, label: Title, widget: string }
      - name: representative
        label: Representative
        widget: object
        fields:
          - { name: name, label: Name, widget: string }
      - { name: body, label: Body, widget: markdown, i18n: true }
`,
			check: func(t *testing.T, s *Schema) {
				assert.Equal(t, "ja", s.I18n.DefaultLocale)
				assert.Equal(t, []string{"ja", "en"}, s.I18n.Locales)
				assert.Equal(t, "https://foalk.co.jp", s.SiteURL)
				assert.Equal(t, "src/content/uploads", s.MediaFolder)
				assert.Equal(t, "/uploads", s.PublicFolder)

				col, ok := s.Collection("company")
				require.True(t, ok)
				assert.False(t, col.Create)
				assert.False(t, col.Delete)
				assert.True(t, col.I18n)
				assert.Equal(t, "/{{locale}}/", col.PreviewPath)
				require.Len(t, col.Fields, 4)

				assert.Equal(t, "translate", col.Fields[0].I18n)
				assert.True(t, col.Fields[0].Required)
				assert.False(t, col.Fields[1].Required)
				assert.Equal(t, "{{date}} — {{title}}", col.Fields[1].Summary)
				require.Len(t, col.Fields[1].Fields, 2)
				dateField := col.Fields[1].Fields[0]
				assert.Equal(t, false, dateField.TimeFormat)
				assert.Equal(t, "YYYY-MM-DD", dateField.Format)
				assert.Equal(t, "YYYY.MM.DD", dateField.DateFormat)
				assert.True(t, dateField.PickerUTC)
			},
		},
		"minimal single locale": {
			yaml: `
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: title, widget: string }
      - { name: body, widget: markdown }
`,
			check: func(t *testing.T, s *Schema) {
				col, ok := s.Collection("posts")
				require.True(t, ok)
				assert.True(t, col.Create)
				assert.True(t, col.Delete)
				assert.Equal(t, "posts", col.Name)
			},
		},
		"empty config": {
			check: func(t *testing.T, s *Schema) {
				assert.Equal(t, &Schema{Authors: []Author{}, Collections: []Collection{}}, s)
			},
		},
		"explicit default locale": {
			yaml: "i18n: { locales: [ja, en], default_locale: en }",
			check: func(t *testing.T, s *Schema) {
				assert.Equal(t, "en", s.I18n.DefaultLocale)
			},
		},
		"surrounding space in paths and commands": {
			yaml: `
site_url: " https://example.com "
build: { command: " make ", output: " out/site " }
collections:
  - { name: posts, folder: content/posts, preview_path: " /{{slug}}/ ", draft_path: " /draft/ " }
`,
			check: func(t *testing.T, s *Schema) {
				assert.Equal(t, "https://example.com", s.SiteURL)
				assert.Equal(t, Build{Command: "make", Output: "out/site"}, s.Build)
				assert.Equal(t, "/{{slug}}/", s.Collections[0].PreviewPath)
				assert.Equal(t, "/draft/", s.Collections[0].DraftPath)
			},
		},
		"field defaults": {
			yaml: "collections: [{ name: posts, folder: a, fields: [{ name: title }] }]",
			check: func(t *testing.T, s *Schema) {
				assert.Equal(t, []Field{{Name: "title", Widget: "string", Required: true, Fields: []Field{}}}, s.Collections[0].Fields)
			},
		},
		"field i18n modes": {
			yaml: `
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: translated, i18n: true }
      - { name: shared, i18n: false }
      - { name: copied, i18n: duplicate }
      - { name: unset }
`,
			check: func(t *testing.T, s *Schema) {
				modes := make(map[string]string)
				for _, f := range s.Collections[0].Fields {
					modes[f.Name] = f.I18n
				}
				assert.Equal(t, map[string]string{"translated": "translate", "shared": "none", "copied": "duplicate", "unset": ""}, modes)
			},
		},
		"datetime formats": {
			yaml: `
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: at, widget: datetime, date_format: false, time_format: "HH:mm" }
`,
			check: func(t *testing.T, s *Schema) {
				at := s.Collections[0].Fields[0]
				assert.Empty(t, at.DateFormat)
				assert.Equal(t, "HH:mm", at.TimeFormat)
			},
		},
		"select options as text or label and value": {
			yaml: `
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: kind, widget: select, options: [news, { label: Blog post, value: blog }, { label: No value }] }
`,
			check: func(t *testing.T, s *Schema) {
				assert.Equal(t, []string{"news", "blog"}, s.Collections[0].Fields[0].Options)
			},
		},
		"build and authors": {
			yaml: `
build:
  command: udone build
  output: dist
authors:
  - { id: hanako, name: 山田 花子 }
  - { id: taro }
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: authors, widget: authors, required: false }
`,
			check: func(t *testing.T, s *Schema) {
				assert.Equal(t, Build{Command: "udone build", Output: "dist"}, s.Build)
				assert.Equal(t, []Author{{ID: "hanako", Name: "山田 花子"}, {ID: "taro", Name: "taro"}}, s.Authors)
				assert.Equal(t, []string{"hanako", "taro"}, s.Collections[0].Fields[0].Options)
				assert.True(t, s.HasAuthor("taro"))
				assert.False(t, s.HasAuthor("jiro"))
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := ParseDecapConfig([]byte(tt.yaml))
			require.NoError(t, err)
			tt.check(t, got)
		})
	}
}

func TestParseDecapConfig_Invalid(t *testing.T) {
	tests := map[string]struct {
		yaml    string
		wantErr string
	}{
		"invalid yaml": {
			yaml:    "collections: [unclosed",
			wantErr: "parse config yaml",
		},
		"build output outside the site": {
			yaml:    "build: { output: ../elsewhere }",
			wantErr: "build.output must be a directory inside the site",
		},
		"build output is the site itself": {
			yaml:    "build: { output: . }",
			wantErr: "build.output must be a directory inside the site",
		},
		"author without an id": {
			yaml:    "authors: [{ name: Hanako }]",
			wantErr: "author id must not be empty",
		},
		"duplicate author": {
			yaml:    "authors: [{ id: a }, { id: a }]",
			wantErr: `duplicate author id "a"`,
		},
		"authors field without authors": {
			yaml: `
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: by, widget: authors }
`,
			wantErr: `field "by" needs the config to list authors`,
		},
		"nested authors field": {
			yaml: `
authors: [{ id: a }]
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: meta, widget: object, fields: [{ name: by, widget: authors }] }
`,
			wantErr: "an authors field cannot be nested",
		},
		"missing collection name": {
			yaml: `
collections:
  - folder: content/posts
`,
			wantErr: "collection name must not be empty",
		},
		"missing collection folder": {
			yaml: `
collections:
  - name: posts
`,
			wantErr: `collection "posts" folder must not be empty`,
		},
		"duplicate collection name": {
			yaml: `
collections:
  - { name: posts, folder: a }
  - { name: posts, folder: b }
`,
			wantErr: `duplicate collection name "posts"`,
		},
		"unsupported widget": {
			yaml: `
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: bad, widget: unknown_widget }
`,
			wantErr: `unsupported widget "unknown_widget"`,
		},
		"not a mapping": {
			yaml:    "- collections",
			wantErr: "parse config yaml",
		},
		"field that contains itself": {
			yaml:    "collections: [{ name: posts, folder: a, fields: [&f { name: x, widget: object, fields: [*f] }] }]",
			wantErr: "parse config yaml",
		},
		"build output is an absolute path": {
			yaml:    "build: { output: /srv/www }",
			wantErr: "build.output must be a directory inside the site",
		},
		"build output climbs out through a subdirectory": {
			yaml:    "build: { output: dist/../../elsewhere }",
			wantErr: "build.output must be a directory inside the site",
		},
		"build output resolves to the site itself": {
			yaml:    "build: { output: dist/.. }",
			wantErr: "build.output must be a directory inside the site",
		},
		"missing field name": {
			yaml:    "collections: [{ name: posts, folder: a, fields: [{ widget: string }] }]",
			wantErr: `collection "posts": field name must not be empty`,
		},
		"unsupported nested widget names its path": {
			yaml: `
collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: meta, widget: object, fields: [{ name: bad, widget: relation }] }
`,
			wantErr: `collection "posts": field "meta": field "bad" has unsupported widget "relation"`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := ParseDecapConfig([]byte(tt.yaml))
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestSchema_Collection(t *testing.T) {
	s := &Schema{Collections: []Collection{{Name: "posts"}, {Name: "pages"}}}

	col, ok := s.Collection("pages")
	require.True(t, ok)
	assert.Equal(t, "pages", col.Name)

	_, ok = s.Collection("missing")
	assert.False(t, ok)
}

func TestValidateEntry(t *testing.T) {
	col := &Collection{
		Name: "company",
		Fields: []Field{
			{Name: "title", Widget: "string", Required: true},
			{Name: "news", Widget: "list", Required: false},
			{Name: "authors", Widget: "authors", Required: false, Options: []string{"hanako", "taro"}},
			{Name: "tags", Widget: "list", Required: true},
			{Name: "draft", Widget: "boolean", Required: true},
			{Name: "order", Widget: "number", Required: true},
		},
	}

	tests := map[string]struct {
		change  map[string]any
		omit    string
		wantErr string
	}{
		"optional fields omitted": {},
		"optional field null":     {change: map[string]any{"authors": nil}},
		"listed authors":          {change: map[string]any{"authors": []any{"taro", "hanako"}}},
		"no authors":              {change: map[string]any{"authors": []any{}}},
		"unlisted author": {
			change:  map[string]any{"authors": []any{"hanako", "jiro"}},
			wantErr: `field "authors" names jiro`,
		},
		"author that is not text": {
			change:  map[string]any{"authors": []any{1}},
			wantErr: `field "authors" names 1`,
		},
		"authors not a list": {
			change:  map[string]any{"authors": "hanako"},
			wantErr: `field "authors" must be a list of authors`,
		},
		"required field omitted": {
			omit:    "title",
			wantErr: `missing required field "title" in collection "company"`,
		},
		"required field null": {
			change:  map[string]any{"title": nil},
			wantErr: `missing required field "title"`,
		},
		"required text empty": {
			change:  map[string]any{"title": ""},
			wantErr: `missing required field "title"`,
		},
		"required list empty": {
			change:  map[string]any{"tags": []any{}},
			wantErr: `missing required field "tags"`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// false and 0 are values, so they satisfy a required field.
			data := map[string]any{"title": "FOALK", "tags": []any{"a"}, "draft": false, "order": 0}
			maps.Copy(data, tt.change)
			delete(data, tt.omit)

			err := ValidateEntry(col, data)
			if tt.wantErr != "" {
				require.ErrorIs(t, err, ErrValidation)
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestExpandSlug(t *testing.T) {
	now := time.Date(2026, 12, 3, 5, 0, 0, 0, time.UTC)

	tests := map[string]struct {
		tmpl     string
		fields   map[string]any
		fallback string
		want     string
	}{
		"date and field": {
			tmpl:   "{{year}}-{{month}}-{{day}}-{{fields.slug}}",
			fields: map[string]any{"slug": "Hello World!"},
			want:   "2026-12-03-hello-world",
		},
		"missing field leaves no trailing hyphen": {
			tmpl:     "{{year}}-{{month}}-{{day}}-{{fields.slug}}",
			fallback: "my-post",
			want:     "2026-12-03",
		},
		"null field is missing": {
			tmpl:   "a-{{fields.slug}}",
			fields: map[string]any{"slug": nil},
			want:   "a",
		},
		"field that is not text": {
			tmpl:   "issue-{{ fields.number }}",
			fields: map[string]any{"number": 42},
			want:   "issue-42",
		},
		"slug placeholder is the fallback": {
			tmpl:     "{{year}}-{{slug}}",
			fallback: "My Post",
			want:     "2026-my-post",
		},
		"unknown placeholder is dropped": {
			tmpl: "post-{{nope}}-a",
			want: "post-a",
		},
		"empty template uses the fallback": {
			tmpl:     " ",
			fallback: "My Draft Post",
			want:     "my-draft-post",
		},
		"nothing ASCII left uses the fallback": {
			tmpl:     "{{fields.title}}",
			fields:   map[string]any{"title": "こんにちは"},
			fallback: "Draft 1",
			want:     "draft-1",
		},
		"nothing usable at all": {
			tmpl:     "{{fields.title}}",
			fallback: "下書き",
			want:     "",
		},
		"path in a field cannot leave the folder": {
			tmpl:   "{{fields.title}}",
			fields: map[string]any{"title": `../../.git\config`},
			want:   "git-config",
		},
		"placeholder in a field is not expanded": {
			tmpl:   "{{fields.title}}",
			fields: map[string]any{"title": "{{year}}"},
			want:   "year",
		},
		"runs of separators collapse": {
			tmpl: "_a - b_c--d-",
			want: "a-b_c-d",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, ExpandSlug(tt.tmpl, tt.fields, tt.fallback, now))
		})
	}
}
