package license

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeScancodeScript stands in for the scancode executable in the tests that
// don't care about its report. It recognizes the MIT text; a file that also
// holds custom terms (it mentions Initech) is recognized for only 60% of it.
// Anything else has no license in it.
const fakeScancodeScript = `#!/bin/sh
out=""; file=""
while [ $# -gt 0 ]; do
  if [ "$1" = --json ]; then out="$2"; fi
  file="$1"; shift
done
if grep -q "Permission is hereby granted, free of charge" "$file"; then
  pct=100
  if grep -q "Initech" "$file"; then pct=60; fi
  printf '{"files":[{"percentage_of_license_text":%s,"license_detections":[{"license_expression_spdx":"MIT","matches":[{"score":100}]}]}]}' "$pct" > "$out"
else
  printf '{"files":[{"percentage_of_license_text":0,"license_detections":[]}]}' > "$out"
fi
`

// The tests run against a scancode stand-in; the ones that need a particular
// report install their own with fakeScancode.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fake-scancode-")
	if err != nil {
		panic(err)
	}
	bin := filepath.Join(dir, "scancode")
	if err := os.WriteFile(bin, []byte(fakeScancodeScript), 0o755); err != nil {
		panic(err)
	}
	os.Setenv(scancodeEnv, bin)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
