package main

import (
	"slices"

	"stone-links/server/internal/app"
)

// Only the isolated retirement stage copies this fixture into its build context.
func init() {
	fullProduct := product
	product = func() app.Assembly {
		a := fullProduct()
		a.Modules = slices.DeleteFunc(a.Modules, func(m app.Module) bool {
			return m.Manifest.Definition.Module == "device"
		})
		return a
	}
}
