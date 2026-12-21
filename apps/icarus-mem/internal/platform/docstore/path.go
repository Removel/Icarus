// Package docstore stores uploaded documents in a local, Git-versioned wiki.
package docstore

import (
	"fmt"
	"path"
	"strings"
	"unicode"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

// NormalizePath validates and normalizes a relative POSIX document path.
func NormalizePath(raw string) (string, error) {
	if raw == "" || raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, "\x00\\:") || path.IsAbs(raw) {
		return "", fmt.Errorf("%w: expected a relative document path", apperr.ErrInvalidDocumentPath)
	}
	clean := path.Clean(raw)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean == ".gitignore" {
		return "", fmt.Errorf("%w: reserved or escaping document path", apperr.ErrInvalidDocumentPath)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".git" || part == ".icarus-mem" {
			return "", fmt.Errorf("%w: reserved or escaping document path", apperr.ErrInvalidDocumentPath)
		}
	}
	return clean, nil
}

// SanitizeUploadFilename retains only a readable, safe basename on either OS.
func SanitizeUploadFilename(raw string) string {
	base := raw[strings.LastIndexAny(raw, "/\\")+1:]
	base = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("/\\:", r) {
			return -1
		}
		return r
	}, base))
	if base == "." || base == ".." {
		return "document"
	}
	ext := path.Ext(base)
	if strings.TrimSpace(strings.TrimSuffix(base, ext)) == "" {
		return "document" + ext
	}
	return base
}
