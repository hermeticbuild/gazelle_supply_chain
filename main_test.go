package license

import (
	"os"
	"testing"
)

// The tests exercise the plugin with a detector that needs no external
// program; the scancode ones say so explicitly.
func TestMain(m *testing.M) {
	defaultDetector = DetectorLicenseCheck
	os.Exit(m.Run())
}
