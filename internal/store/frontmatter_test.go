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
		"unclosed front matter": {
			raw:     "---\ntitle: Broken\n",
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
