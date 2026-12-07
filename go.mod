module github.com/CharlesMod/beekeeper

go 1.24

// The library (engine/, keeper/) imports nothing outside the standard library.
// Only wire/bees.go, the examples and the doors import bees.
// For local cross-repo development, use a local go.work file.
require github.com/CharlesMod/bees v0.0.0-20261203200649-f27be68a0b42
