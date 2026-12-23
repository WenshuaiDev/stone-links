// Package assembly registers the product modules for both the service and CLI.
package assembly

import (
	"stone-links/server/internal/app"
	"stone-links/server/internal/modules/device"
)

// Selected gives each command fresh module instances with the same lifecycle.
func Selected() app.Assembly {
	return app.Assembly{
		Modules: []app.Module{
			device.Module(),
		},
	}
}
