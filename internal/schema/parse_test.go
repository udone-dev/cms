package schema

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDecapConfig(t *testing.T) {
	tests := map[string]struct {
		yaml    string
		wantErr string
		check   func(t *testing.T, s *Schema)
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
		"invalid yaml": {
			yaml:    "collections: [unclosed",
			wantErr: "parse config yaml",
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
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := ParseDecapConfig([]byte(tt.yaml))
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			tt.check(t, got)
		})
	}
}

func TestValidateEntry(t *testing.T) {
	col := &Collection{
		Name: "company",
		Fields: []Field{
			{Name: "title", Widget: "string", Required: true},
			{Name: "news", Widget: "list", Required: false},
			{Name: "authors", Widget: "authors", Required: false, Options: []string{"hanako", "taro"}},
		},
	}

	tests := map[string]struct {
		data    map[string]any
		wantErr string
	}{
		"valid with optional omitted": {
			data: map[string]any{"title": "FOALK"},
		},
		"listed authors": {
			data: map[string]any{"title": "FOALK", "authors": []any{"taro", "hanako"}},
		},
		"no authors": {
			data: map[string]any{"title": "FOALK", "authors": []any{}},
		},
		"unlisted author": {
			data:    map[string]any{"title": "FOALK", "authors": []any{"hanako", "jiro"}},
			wantErr: `field "authors" names jiro`,
		},
		"authors not a list": {
			data:    map[string]any{"title": "FOALK", "authors": "hanako"},
			wantErr: `field "authors" must be a list of authors`,
		},
		"missing required string": {
			data:    map[string]any{"news": []any{}},
			wantErr: `missing required field "title"`,
		},
		"empty required string": {
			data:    map[string]any{"title": ""},
			wantErr: `missing required field "title"`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := ValidateEntry(col, tt.data)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrValidation)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			assert.NoError(t, err)
		})
	}
}
