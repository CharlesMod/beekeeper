module github.com/CharlesMod/beekeeper

go 1.24

// The library (engine/, keeper/) imports nothing outside the standard library.
// Only wire/bees.go, the examples and the doors import bees, read from the
// local checkout below (a replace, so the design session can build it as is).
require github.com/CharlesMod/bees v0.0.0-00010101000000-000000000000

replace github.com/CharlesMod/bees => /home/cmod/bees/.claude/worktrees/flight
