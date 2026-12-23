package main

import (
	"testing"

	"stone-links/server/internal/assembly"
	"stone-links/server/internal/modules/identity/domain"
	"stone-links/server/tests/fixtures/a"
	"stone-links/server/tests/fixtures/b"
)

// Exercise the same catalog checks as sync-catalog without needing a running
// database or the disposable credentials used by the fixture application.
func TestFixtureCatalogMatrix(t *testing.T) {
	first, second := a.New().Definition, b.New().Definition
	for name, extensions := range map[string][]domain.Extension{
		"product": nil,
		"a":       {first},
		"b":       {second},
		"both":    {first, second},
		"retired": {first, second},
	} {
		t.Run(name, func(t *testing.T) {
			if name != "retired" {
				for _, module := range assembly.Selected().Modules {
					extensions = append(extensions, module.Manifest)
				}
			}
			if _, err := domain.Freeze(extensions); err != nil {
				t.Fatal(err)
			}
		})
	}
}
