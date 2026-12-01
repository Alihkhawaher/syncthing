package main

import (
	"testing"

	"github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
)

// The made-up demo IDs must pass the device ID check like real ones.
func TestDemoDeviceIDsAreValid(t *testing.T) {
	for _, id := range []string{demoMyID, demoOfficeID, demoNASID, demoLaptopID, demoPhoneID, demoNearbyID, demoStrangeID} {
		if r := syncthing.CheckDeviceID(id); !r.OK || r.ID != id {
			t.Errorf("demo ID %q: %+v", id, r)
		}
	}
}
