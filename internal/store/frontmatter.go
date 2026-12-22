// Package store reads and writes CMS content files and runs Git/build hooks.
package store

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/udone-dev/cms/internal/schema"
)

// ParseDocument splits a Markdown file into normalized front matter fields and body text.
func ParseDocument(raw []byte) (map[string]any, string, error) {
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return map[string]any{}, strings.TrimSpace(normalized), nil
	}
	rest := normalized[len("---\n"):]
	idx := strings.Index(rest, "\n---\n")
	bodyStart := 0
	fmText := ""
	if idx >= 0 {
		fmText = rest[:idx]
		bodyStart = idx + len("\n---\n")
	} else if strings.HasSuffix(rest, "\n---") {
		fmText = strings.TrimSuffix(rest, "\n---")
		bodyStart = len(rest)
	} else {
		return nil, "", fmt.Errorf("front matter opening delimiter has no closing delimiter")
	}

	fields := make(map[string]any)
	if strings.TrimSpace(fmText) != "" {
		if err := yaml.Unmarshal([]byte(fmText), &fields); err != nil {
			return nil, "", fmt.Errorf("parse front matter yaml: %w", err)
		}
	}
	fields = normalizeMap(fields)
	body := strings.TrimSpace(rest[bodyStart:])
	return fields, body, nil
}

func normalizeMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, val := range in {
		out[k] = normalizeValue(val)
	}
	return out
}

// normalizeValue recursively converts yaml.v3 time.Time values to ISO date/datetime
// strings and coerces map keys to strings for clean JSON round-tripping.
func normalizeValue(v any) any {
	switch x := v.(type) {
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 && x.Nanosecond() == 0 {
			return x.Format("2006-01-02")
		}
		return x.Format(time.RFC3339)
	case map[string]any:
		return normalizeMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeValue(item)
		}
		return out
	default:
		return v
	}
}

// FormatDocument serializes front matter fields and markdown body into a UTF-8 LF document.
// Keys in fieldOrder are emitted first in order; any remaining keys are appended sorted.
// The "body" key is excluded from front matter.
func FormatDocument(fields map[string]any, fieldOrder []string, body string) ([]byte, error) {
	schemaFields := make([]schema.Field, len(fieldOrder))
	for i, name := range fieldOrder {
		schemaFields[i] = schema.Field{Name: name}
	}
	return FormatDocumentForSchema(fields, schemaFields, body)
}

// FormatDocumentForSchema serializes front matter fields and markdown body into a UTF-8 LF
// document, recursively preserving schemaFields key order inside nested objects and lists.
// Any remaining keys not listed in schemaFields are appended sorted.
// The top-level "body" key is excluded from front matter.
func FormatDocumentForSchema(fields map[string]any, schemaFields []schema.Field, body string) ([]byte, error) {
	mapping, err := encodeMappingNode(fields, schemaFields, true)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	if len(mapping.Content) > 0 {
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(mapping); err != nil {
			return nil, fmt.Errorf("encode front matter yaml: %w", err)
		}
		if err := enc.Close(); err != nil {
			return nil, fmt.Errorf("close yaml encoder: %w", err)
		}
	}
	buf.WriteString("---\n")
	trimmed := strings.TrimSpace(body)
	if trimmed != "" {
		buf.WriteByte('\n')
		buf.WriteString(trimmed)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

func encodeMappingNode(fields map[string]any, schemaFields []schema.Field, skipBody bool) (*yaml.Node, error) {
	mapping := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	written := make(map[string]struct{}, len(fields))

	appendKey := func(k string, subFields []schema.Field) error {
		if skipBody && k == "body" {
			return nil
		}
		val, ok := fields[k]
		if !ok || val == nil {
			return nil
		}
		if _, dup := written[k]; dup {
			return nil
		}
		written[k] = struct{}{}

		keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}
		valNode, err := encodeValueNode(val, subFields)
		if err != nil {
			return fmt.Errorf("encode field %q: %w", k, err)
		}
		mapping.Content = append(mapping.Content, keyNode, valNode)
		return nil
	}

	for _, f := range schemaFields {
		if err := appendKey(f.Name, f.Fields); err != nil {
			return nil, err
		}
	}

	extras := make([]string, 0)
	for k := range fields {
		if skipBody && k == "body" {
			continue
		}
		if _, done := written[k]; !done {
			extras = append(extras, k)
		}
	}
	sort.Strings(extras)
	for _, k := range extras {
		if err := appendKey(k, nil); err != nil {
			return nil, err
		}
	}
	return mapping, nil
}

func encodeValueNode(val any, subFields []schema.Field) (*yaml.Node, error) {
	switch x := val.(type) {
	case map[string]any:
		return encodeMappingNode(x, subFields, false)
	case []any:
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: make([]*yaml.Node, 0, len(x))}
		for _, item := range x {
			itemNode, err := encodeValueNode(item, subFields)
			if err != nil {
				return nil, err
			}
			seq.Content = append(seq.Content, itemNode)
		}
		return seq, nil
	default:
		var node yaml.Node
		if err := node.Encode(val); err != nil {
			return nil, err
		}
		return &node, nil
	}
}
