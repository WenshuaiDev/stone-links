// Package assembly selects the same build inputs for service and CLI.
package assembly

import "stone-links/server/internal/app"

var modules []func() app.Module

func Selected() app.Assembly {
	a := app.DefaultAssembly()
	for _, newModule := range modules {
		a.Modules = append(a.Modules, newModule())
	}
	return a
}
