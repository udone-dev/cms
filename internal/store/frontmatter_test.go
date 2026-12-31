package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/schema"
)

func TestParseDocument(t *testing.T) {
	tests := map[string]struct {
		raw      string
		want     map[string]any
		wantBody string
		wantErr  bool
	}{
		"front matter with iso date and body": {
			raw: "---\ntitle: FOALK\ndate: 2026-11-12\n---\n\nHello world.\n",
			want: map[string]any{
				"title": "FOALK",
				"date":  "2026-11-12",
			},
			wantBody: "Hello world.",
		},
		"crlf line endings": {
			raw:      "---\r\ntitle: Test\r\n---\r\n\r\nBody line\r\n",
			want:     map[string]any{"title": "Test"},
			wantBody: "Body line",
		},
		"no front matter": {
			raw:      "Just markdown.",
			want:     map[string]any{},
			wantBody: "Just markdown.",
		},
		"no body": {
			raw:  "---\ntitle: Test\n---",
			want: map[string]any{"title": "Test"},
		},
		"thematic break in the body": {
			raw:      "---\ntitle: Test\n---\n\nAbove\n\n---\n\nBelow\n",
			want:     map[string]any{"title": "Test"},
			wantBody: "Above\n\n---\n\nBelow",
		},
		"empty front matter": {
			raw:      "---\n---\n\nAbove\n\n---\n\nBelow\n",
			want:     map[string]any{},
			wantBody: "Above\n\n---\n\nBelow",
		},
		"empty front matter and no body": {
			raw:  "---\n---",
			want: map[string]any{},
		},
		"front matter of only a comment": {
			raw:      "---\n# nothing yet\n---\nBody\n",
			want:     map[string]any{},
			wantBody: "Body",
		},
		"front matter of only white space": {
			raw:      "---\n\t\n---\nBody\n",
			want:     map[string]any{},
			wantBody: "Body",
		},
		"times": {
			raw: "---\n" +
				"utc: 2026-11-12T09:30:00Z\n" +
				"fraction: 2026-11-12T09:30:00.25Z\n" +
				"midnight elsewhere: 2026-11-12T00:00:00+09:00\n" +
				"---\n",
			want: map[string]any{
				"utc":                "2026-11-12T09:30:00Z",
				"fraction":           "2026-11-12T09:30:00.25Z",
				"midnight elsewhere": "2026-11-12T00:00:00+09:00",
			},
		},
		"dates inside lists and objects": {
			raw: "---\nnews:\n  - date: 2026-11-12\nevent:\n  days: [2026-11-13]\n---\n",
			want: map[string]any{
				"news":  []any{map[string]any{"date": "2026-11-12"}},
				"event": map[string]any{"days": []any{"2026-11-13"}},
			},
		},
		"unclosed front matter": {
			raw:     "---\ntitle: Broken\n",
			wantErr: true,
		},
		"malformed yaml": {
			raw:     "---\ntitle: [\n---\n",
			wantErr: true,
		},
		"front matter that is not a mapping": {
			raw:     "---\n- one\n---\n",
			wantErr: true,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fields, body, err := ParseDocument([]byte(tt.raw))
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, fields)
			assert.Equal(t, tt.wantBody, body)
		})
	}
}

func TestFormatDocument_FieldOrderAndRoundTrip(t *testing.T) {
	fields := map[string]any{
		"extra": "tail",
		"title": "FOALK",
		"body":  "ignored-in-fm",
		"news": []any{
			map[string]any{"date": "2026-11-12", "title": "Founded"},
		},
	}

	out, err := FormatDocument(fields, []schema.Field{{Name: "title"}, {Name: "news"}}, "Representative bio.")
	require.NoError(t, err)
	assert.Contains(t, string(out), "title: FOALK\nnews:\n")
	assert.NotContains(t, string(out), "ignored-in-fm")

	parsed, body, err := ParseDocument(out)
	require.NoError(t, err)
	assert.Equal(t, "FOALK", parsed["title"])
	assert.Equal(t, "tail", parsed["extra"])
	assert.Equal(t, "Representative bio.", body)
}

func TestFormatDocument_NestedKeyOrder(t *testing.T) {
	schemaFields := []schema.Field{
		{
			Name:   "businesses",
			Widget: "list",
			Fields: []schema.Field{
				{Name: "name", Widget: "string"},
				{Name: "summary", Widget: "text"},
				{Name: "who", Widget: "string"},
				{Name: "next", Widget: "string"},
				{Name: "url", Widget: "string"},
				{Name: "linkLabel", Widget: "string"},
			},
		},
		{
			Name:   "contact",
			Widget: "object",
			Fields: []schema.Field{
				{Name: "lead", Widget: "text"},
				{Name: "email", Widget: "string"},
				{Name: "formUrl", Widget: "string"},
				{Name: "formLabel", Widget: "string"},
			},
		},
	}
	fields := map[string]any{
		"businesses": []any{
			map[string]any{
				"linkLabel": "More",
				"url":       "https://example.com",
				"next":      "Call",
				"who":       "Teams",
				"summary":   "We build",
				"name":      "Dev",
				"extra":     "tail",
			},
		},
		"contact": map[string]any{
			"formLabel": "Form",
			"formUrl":   "https://form.example.com",
			"email":     "info@foalk.co.jp",
			"lead":      "Reach out",
		},
	}

	out, err := FormatDocument(fields, schemaFields, "")
	require.NoError(t, err)

	want := "---\n" +
		"businesses:\n" +
		"  - name: Dev\n" +
		"    summary: We build\n" +
		"    who: Teams\n" +
		"    next: Call\n" +
		"    url: https://example.com\n" +
		"    linkLabel: More\n" +
		"    extra: tail\n" +
		"contact:\n" +
		"  lead: Reach out\n" +
		"  email: info@foalk.co.jp\n" +
		"  formUrl: https://form.example.com\n" +
		"  formLabel: Form\n" +
		"---\n"
	assert.Equal(t, want, string(out))

	parsed, body, err := ParseDocument(out)
	require.NoError(t, err)
	assert.Empty(t, body)
	assert.Len(t, parsed["businesses"], 1)
}

func TestFormatDocument_RoundTrip(t *testing.T) {
	tests := map[string]struct {
		fields map[string]any
		body   string
	}{
		"no fields": {
			fields: map[string]any{},
			body:   "Above\n\n---\n\nBelow",
		},
		"strings that look like something else": {
			fields: map[string]any{
				"date":      "2026-11-12",
				"number":    "007",
				"bool":      "true",
				"null":      "null",
				"delimiter": "a\n---\nb",
				"colon":     "a: b # c",
				"empty":     "",
			},
			body: "本文",
		},
		"nested values": {
			fields: map[string]any{
				"flag":  true,
				"count": 3,
				"tags":  []any{"a", "b"},
				"hero":  map[string]any{"title": "Hi", "body": "kept, as it is not the document's"},
				"empty": []any{},
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, err := FormatDocument(tt.fields, nil, tt.body)
			require.NoError(t, err)

			fields, body, err := ParseDocument(out)
			require.NoError(t, err)
			assert.Equal(t, tt.fields, fields)
			assert.Equal(t, tt.body, body)
		})
	}
}

func TestFormatDocument_OmitsNil(t *testing.T) {
	out, err := FormatDocument(
		map[string]any{"title": "FOALK", "date": nil, "extra": nil},
		[]schema.Field{{Name: "date"}, {Name: "title"}},
		"",
	)

	require.NoError(t, err)
	assert.Equal(t, "---\ntitle: FOALK\n---\n", string(out))
}
