package live

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsUdone(t *testing.T) {
	tests := map[string]struct {
		manifest string // package.json, or none if empty
		want     bool
		wantErr  bool
	}{
		"udone's settings": {manifest: `{"udone":{"plugins":["solid"]}}`, want: true},
		"another tool's":   {manifest: `{"scripts":{"build":"astro build"}}`},
		"no package.json":  {},
		"not JSON":         {manifest: `{`, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if tt.manifest != "" {
				require.NoError(t, os.WriteFile(filepath.Join(root, "package.json"), []byte(tt.manifest), 0o644))
			}

			got, err := IsUdone(root)

			assert.Equal(t, tt.wantErr, err != nil, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDir(t *testing.T) {
	dir := Dir("/site", "127.0.0.1:4199")

	assert.Equal(t, dir, Dir("/site", "127.0.0.1:4199"), "the next run takes the same")
	assert.NotEqual(t, dir, Dir("/other", "127.0.0.1:4199"))
	assert.NotEqual(t, dir, Dir("/site", "127.0.0.1:4200"), "two editors of one site do not share it")
}
