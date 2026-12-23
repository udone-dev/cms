package schema

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestExpandSlug(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC)

	tests := map[string]struct {
		tmpl     string
		fields   map[string]any
		fallback string
		want     string
	}{
		"date and field slug": {
			tmpl:     "{{year}}-{{month}}-{{day}}-{{fields.slug}}",
			fields:   map[string]any{"slug": "Hello World!"},
			fallback: "post",
			want:     "2026-12-23-hello-world",
		},
		"missing field falls back cleanly": {
			tmpl:     "{{year}}-{{month}}-{{day}}-{{fields.slug}}",
			fields:   map[string]any{},
			fallback: "my-post",
			want:     "2026-12-23",
		},
		"empty template uses fallback": {
			tmpl:     "",
			fields:   map[string]any{},
			fallback: "My Draft Post",
			want:     "my-draft-post",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, ExpandSlug(tt.tmpl, tt.fields, tt.fallback, now))
		})
	}
}

func TestGenerateTypeScript(t *testing.T) {
	s := &Schema{
		Collections: []Collection{
			{
				Name: "blog-posts",
				Fields: []Field{
					{Name: "title", Widget: "string", Required: true},
					{Name: "draft", Widget: "boolean", Required: false},
					{Name: "views", Widget: "number", Required: false},
					{Name: "category", Widget: "select", Required: true, Options: []string{"Engineering", "News"}},
					{Name: "tags", Widget: "list", Required: false},
					{Name: "by", Widget: "authors", Required: false, Options: []string{"hanako", "taro"}},
					{
						Name:     "author",
						Widget:   "object",
						Required: true,
						Fields: []Field{
							{Name: "name", Widget: "string", Required: true},
						},
					},
					{
						Name:     "news",
						Widget:   "list",
						Required: false,
						Fields: []Field{
							{Name: "date", Widget: "datetime", Required: true},
							{Name: "title", Widget: "string", Required: true},
						},
					},
				},
			},
		},
	}

	ts := GenerateTypeScript(s)
	assert.Contains(t, ts, "export interface BlogPostsEntry {")
	assert.Contains(t, ts, "readonly title: string;")
	assert.Contains(t, ts, "readonly draft?: boolean;")
	assert.Contains(t, ts, "readonly views?: number;")
	assert.Contains(t, ts, `readonly category: "Engineering" | "News";`)
	assert.Contains(t, ts, "readonly tags?: readonly string[];")
	assert.Contains(t, ts, `readonly by?: readonly ("hanako" | "taro")[];`)
	assert.Contains(t, ts, "readonly author: {")
	assert.Contains(t, ts, "readonly news?: readonly {")
	assert.Contains(t, ts, `readonly "blog-posts": BlogPostsEntry;`)
	assert.NotContains(t, ts, ": any")
}
