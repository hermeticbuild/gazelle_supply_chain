package license

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bazelbuild/bazel-gazelle/config"
	"github.com/bazelbuild/bazel-gazelle/language"
)

const scancodeMulti = `{"files":[{"percentage_of_license_text":96.5,"license_detections":[
 {"license_expression_spdx":"MIT","matches":[{"score":100}]},
 {"license_expression_spdx":"Apache-2.0 AND MIT","matches":[{"score":98.5},{"score":100}]}]}]}`

func TestParseScancode(t *testing.T) {
	d, err := parseScancode([]byte(scancodeMulti), 90)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Standard || d.Percent != 96.5 || strings.Join(d.IDs, ",") != "MIT,Apache-2.0" {
		t.Fatalf("every license of the file must be extracted: %+v", d)
	}

	d, _ = parseScancode([]byte(scancodeMulti), 99)
	if d.Standard {
		t.Errorf("a score below the minimum must not be standard: %+v", d)
	}

	low := `{"files":[{"percentage_of_license_text":60,"license_detections":[{"license_expression_spdx":"MIT","matches":[{"score":100}]}]}]}`
	if d, _ := parseScancode([]byte(low), 90); d.Standard || len(d.IDs) != 1 {
		t.Errorf("a file that is mostly not license text must not be standard: %+v", d)
	}

	custom := `{"license_references":[{"spdx_license_key":"LicenseRef-scancode-proprietary-license","name":"Proprietary License"}],
 "files":[{"percentage_of_license_text":100,"license_detections":[{"license_expression_spdx":"LicenseRef-scancode-proprietary-license","matches":[{"score":100}]}]}]}`
	d, _ = parseScancode([]byte(custom), 90)
	if d.Standard || !d.Confident || d.Names["LicenseRef-scancode-proprietary-license"] != "Proprietary License" {
		t.Errorf("a license without an SPDX id is confident, with its name, but not standard: %+v", d)
	}
	if d, _ := parseScancode([]byte(custom), 101); d.Confident {
		t.Errorf("a custom license below the minimum is not confident: %+v", d)
	}

	if d, err := parseScancode([]byte(`{"files":[{"percentage_of_license_text":0,"license_detections":[]}]}`), 90); err != nil || d.Standard || len(d.IDs) != 0 {
		t.Errorf("no license: %+v, %v", d, err)
	}
	if _, err := parseScancode([]byte("not json"), 90); err == nil {
		t.Error("an unreadable report must fail")
	}
}

// fakeScancode installs a scancode stand-in that writes report to the file
// named by --json.
func fakeScancode(t *testing.T, report string) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "report.json", report)
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = --json ]; then cp '" + filepath.Join(dir, "report.json") + "' \"$2\"; fi\n  shift\ndone\n"
	if err := os.WriteFile(filepath.Join(dir, "scancode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(scancodeEnv, filepath.Join(dir, "scancode"))
}

func TestDetectScancode(t *testing.T) {
	fakeScancode(t, scancodeMulti)
	d, err := Detect(DetectorScancode, []byte(mitText), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Standard || len(d.IDs) != 2 {
		t.Fatalf("got %+v", d)
	}
}

func TestScancodeNeedsTheExecutable(t *testing.T) {
	t.Setenv(scancodeEnv, "")
	if _, err := Detect(DetectorScancode, []byte("never scanned "+t.Name()), 0); err == nil || !strings.Contains(err.Error(), scancodeEnv) {
		t.Fatalf("want an error naming $%s, got %v", scancodeEnv, err)
	}
}

func TestScancodeSelectableAsDetector(t *testing.T) {
	if _, _, err := parseDetector("scancode LICENSE"); err != nil {
		t.Fatal(err)
	}
	if err := validateConfidence(DetectorScancode, 70); err != nil {
		t.Errorf("scancode has no confidence floor: %v", err)
	}
}

func TestScancodeRunsOncePerContent(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	script := "#!/bin/sh\necho x >> '" + count + "'\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = --json ]; then cp '" + filepath.Join(dir, "r.json") + "' \"$2\"; fi\n  shift\ndone\n"
	write(t, dir, "r.json", scancodeMulti)
	if err := os.WriteFile(filepath.Join(dir, "scancode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(scancodeEnv, filepath.Join(dir, "scancode"))
	text := []byte("unique text for the cache test " + t.Name())
	for i := 0; i < 3; i++ {
		if _, err := Detect(DetectorScancode, text, 0); err != nil {
			t.Fatal(err)
		}
	}
	runs, _ := os.ReadFile(count)
	if n := strings.Count(string(runs), "x"); n != 1 {
		t.Fatalf("scancode ran %d times for one content, want 1", n)
	}
}

func TestScancodeIsTheDefaultDetector(t *testing.T) {
	// TestMain pins another detector for the other tests.
	defaultDetector = DetectorScancode
	defer func() { defaultDetector = DetectorLicenseCheck }()
	fakeScancode(t, scancodeMulti)
	d, err := Detect("", []byte("default detector test"), 0)
	if err != nil || len(d.IDs) != 2 {
		t.Fatalf("an empty detector must select scancode: %+v, %v", d, err)
	}
}

func TestDefaultDetectorFallsBackWithoutScancode(t *testing.T) {
	defaultDetector = ""
	defer func() { defaultDetector = DetectorLicenseCheck }()
	t.Setenv(scancodeEnv, "")
	if got := resolveDefaultDetector(); got != DetectorLicenseCheck {
		t.Fatalf("without scancode the default is %q, want licensecheck", got)
	}
	fakeScancode(t, scancodeMulti)
	if got := resolveDefaultDetector(); got != DetectorScancode {
		t.Fatalf("with scancode the default is %q, want scancode", got)
	}
}

const scancodeCopyright = `{"files":[{"percentage_of_license_text":100,
 "copyrights":[{"copyright":"Copyright (c) 2006 A"},{"copyright":"Copyright (c) 2011 B"},{"copyright":"Copyright (c) 2006 A"}],
 "license_detections":[{"license_expression_spdx":"MIT","matches":[{"score":100}]}]}]}`

func TestScancodeCopyrights(t *testing.T) {
	d, err := parseScancode([]byte(scancodeCopyright), 90)
	if err != nil || strings.Join(d.Copyrights, "|") != "Copyright (c) 2006 A|Copyright (c) 2011 B" {
		t.Fatalf("copyrights must be extracted without duplicates: %+v, %v", d, err)
	}
}

func TestGenerateCopyrightNotice(t *testing.T) {
	fakeScancode(t, scancodeCopyright)
	root := t.TempDir()
	// The report cache is keyed by content, so use text no other test scans.
	write(t, root, "LICENSE", mitText+"\ncopyright test")

	l := NewLanguage()
	c := config.New()
	c.RepoRoot = root
	c.Exts = map[string]interface{}{}
	l.Configure(c, "", parse(t, "", "# gazelle:license_detector scancode\n# gazelle:license_default //:package_metadata detect\n"))
	res := l.GenerateRules(language.GenerateArgs{Config: c, Rel: "", File: parse(t, "", "")})

	cn := byName(res.Gen, "copyright_notice", "gazelle_generated_copyright_notice")
	if cn == nil || strings.Join(cn.AttrStrings("text"), "|") != "Copyright (c) 2006 A|Copyright (c) 2011 B" {
		for _, r := range res.Gen {
			t.Logf("%s %s", r.Kind(), r.Name())
		}
		t.Fatalf("missing copyright_notice")
	}
	m := byName(res.Gen, "package_metadata", "package_metadata")
	if m == nil || !strings.Contains(strings.Join(m.AttrStrings("attributes"), ","), ":gazelle_generated_copyright_notice") {
		t.Fatalf("package_metadata must reference the copyright_notice: %v", res.Gen)
	}
}

func TestGenerateCustomScancodeLicense(t *testing.T) {
	report := `{"license_references":[{"spdx_license_key":"LicenseRef-scancode-acme-enterprise","name":"Acme Enterprise License"}],
 "files":[{"percentage_of_license_text":100,"license_detections":[
  {"license_expression_spdx":"LicenseRef-scancode-acme-enterprise AND MIT","matches":[{"score":100}]}]}]}`
	fakeScancode(t, report)
	root := t.TempDir()
	write(t, root, "LICENSE", "custom license generation test")

	l := NewLanguage()
	c := config.New()
	c.RepoRoot = root
	c.Exts = map[string]interface{}{}
	l.Configure(c, "", parse(t, "", "# gazelle:license_detector scancode\n# gazelle:license_default //:package_metadata detect\n"))
	res := l.GenerateRules(language.GenerateArgs{Config: c, Rel: "", File: parse(t, "", "")})

	k := byName(res.Gen, "license_kind", "gazelle_generated_kind_acme_enterprise")
	if k == nil || k.AttrString("identifier") != "LicenseRef-scancode-acme-enterprise" || k.AttrString("full_name") != "Acme Enterprise License" {
		t.Fatalf("missing license_kind with the scancode name: %v", res.Gen)
	}
	lic := byName(res.Gen, "license", "gazelle_generated_license_acme_enterprise")
	if lic == nil || lic.AttrString("kind") != ":gazelle_generated_kind_acme_enterprise" {
		t.Fatalf("the custom license() must use the local kind: %v", res.Gen)
	}
	if byName(res.Gen, "license", "gazelle_generated_license_mit") == nil {
		t.Errorf("the SPDX license of the same file must be kept")
	}
}
