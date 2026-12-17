package docstore_test

import (
	"errors"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

func TestNormalizePath(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"index.md", "index.md"}, {"icarus-mem/summaries/a.md", "icarus-mem/summaries/a.md"},
		{"a//b/../c.md", "a/c.md"}, {"./笔记.md", "笔记.md"}, {"a/.gitignore", "a/.gitignore"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := docstore.NormalizePath(tc.raw)
			if err != nil || got != tc.want {
				t.Fatalf("NormalizePath(%q) = %q, %v; want %q", tc.raw, got, err, tc.want)
			}
		})
	}
	for _, raw := range []string{"", " ", " a.md", "a.md\n", "a\x00.md", `a\b.md`, "C:a.md", "/a.md", ".", "a/..", "..", "../a", "a/../../b", ".git", ".git/config", ".icarus-mem/a", ".gitignore", "a/../.git/config", "a/.git/config", "a/.icarus-mem/x"} {
		t.Run("invalid/"+raw, func(t *testing.T) {
			if _, err := docstore.NormalizePath(raw); !errors.Is(err, apperr.ErrInvalidDocumentPath) {
				t.Fatalf("NormalizePath(%q) error = %v", raw, err)
			}
		})
	}
}

func TestSanitizeUploadFilename(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"/tmp/笔记-1_2.md", "笔记-1_2.md"}, {`C:\uploads\report.pdf`, "report.pdf"},
		{" a\x00\r\n:b.md ", "ab.md"}, {"", "document"}, {".", "document"}, {"..", "document"},
		{".md", "document.md"}, {"/tmp/", "document"}, {`/tmp\folder/a.txt`, "a.txt"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			if got := docstore.SanitizeUploadFilename(tc.raw); got != tc.want {
				t.Fatalf("SanitizeUploadFilename(%q) = %q; want %q", tc.raw, got, tc.want)
			}
		})
	}
}
