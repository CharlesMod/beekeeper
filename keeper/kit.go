package keeper

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadKit reads a role's kit once: the files its card names, each a path
// inside dir, joined in order into the one block the steward lays first in
// its window. The text is the card's data; nothing is added per turn.
func LoadKit(dir string, paths []string) (string, error) {
	var parts []string
	for _, p := range paths {
		rel, err := filepath.Rel(dir, filepath.Join(dir, p))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("kit %s lies outside %s", p, dir)
		}
		b, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			return "", fmt.Errorf("kit: %w", err)
		}
		parts = append(parts, strings.TrimRight(string(b), "\n"))
	}
	return strings.Join(parts, "\n\n"), nil
}
