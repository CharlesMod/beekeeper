package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/CharlesMod/bees/anatomy/spine/contracts"
)

// wakeWords gives "wake" the words a mind reads: the general part is the
// runner's, and each bee she may wake is named from her wakes/<bee>.json,
// with that file's own line for the job when it has one ("says"). Nothing
// about a particular bee lives here.
func wakeWords(d contracts.ActDecl, dir string) contracts.ActDecl {
	files, _ := filepath.Glob(filepath.Join(dir, "wakes", "*.json"))
	sort.Strings(files)
	var names, lines []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var w struct{ Bee, Says string }
		if json.Unmarshal(b, &w) != nil || w.Bee == "" {
			continue
		}
		names = append(names, w.Bee)
		if w.Says != "" {
			lines = append(lines, w.Bee+": "+w.Says)
		} else {
			lines = append(lines, w.Bee)
		}
	}
	d.What = "wake one of your bees for a job that is hers, saying the job; her end is said back to you"
	if len(lines) > 0 {
		d.What += ". Your bees: " + strings.Join(lines, "; ")
	}
	args := make([]contracts.ArgDecl, 0, len(d.Args))
	for _, a := range d.Args {
		switch a.Name {
		case "bee":
			if a.Means == "" {
				a.Means = "which of your bees"
			}
			if len(a.Valid) == 0 && len(names) > 0 {
				a.Valid = names
			}
		case "asked":
			if a.Means == "" {
				a.Means = "the job, in words she can act on"
			}
		}
		args = append(args, a)
	}
	d.Args = args
	return d
}
