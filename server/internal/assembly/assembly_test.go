package assembly

import "testing"

func TestProductIncludesDeviceLifecycle(t *testing.T) {
	product := Selected()
	if err := product.ValidateRoutes(); err != nil {
		t.Fatal(err)
	}
	for _, module := range product.Modules {
		if module.Manifest.Definition.Module != "device" {
			continue
		}
		if module.Migrate == nil || module.Ready == nil || module.Start == nil || module.Cleanup == nil || module.Close == nil {
			t.Fatal("incomplete device lifecycle")
		}
		return
	}
	t.Fatal("the default product is missing device management")
}
