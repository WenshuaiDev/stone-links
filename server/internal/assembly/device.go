//go:build device

package assembly

import "stone-links/server/internal/modules/device"

func init() { modules = append(modules, device.Module) }
