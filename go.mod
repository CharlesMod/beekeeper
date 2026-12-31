module github.com/CharlesMod/beekeeper

go 1.24

// The library (engine/, keeper/) imports nothing outside the standard library.
// Only wire/bees.go, the examples and the doors import bees.
// For local cross-repo development, use a local go.work file.
require github.com/CharlesMod/bees v0.0.0-20261218213906-685a52e8ec68
