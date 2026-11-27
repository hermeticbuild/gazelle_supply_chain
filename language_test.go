package license

import (
	"flag"
	"io"
	"testing"

	"github.com/bazelbuild/bazel-gazelle/config"
	"github.com/bazelbuild/bazel-gazelle/language"
	"github.com/bazelbuild/bazel-gazelle/rule"
)

func parse(t *testing.T, rel, content string) *rule.File {
	t.Helper()
	f, err := rule.LoadData("BUILD", rel, []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestInheritanceAndOverride(t *testing.T) {
	l := NewLanguage()
	c := config.New()
	c.Exts = map[string]interface{}{}

	root := parse(t, "", "# gazelle:license_default //:mit\n")
	l.Configure(c, "", root)
	if got := getConfig(c).target; got != "//:mit" {
		t.Fatalf("root target = %q", got)
	}

	child := *c
	child.Exts = map[string]interface{}{languageName: getConfig(c)}
	l.Configure(&child, "a", parse(t, "a", ""))
	if got := getConfig(&child).target; got != "//:mit" {
		t.Fatalf("inherited target = %q", got)
	}

	l.Configure(&child, "a/ent", parse(t, "a/ent", "# gazelle:license_default //ent:meta\n"))
	if got := getConfig(&child).target; got != "//ent:meta" {
		t.Fatalf("override target = %q", got)
	}

	l.Configure(&child, "a/ent/x", parse(t, "a/ent/x", "# gazelle:license_default none\n"))
	if got := getConfig(&child).target; got != "" {
		t.Fatalf("none target = %q", got)
	}
}

func TestGenerateRules(t *testing.T) {
	l := NewLanguage()
	c := config.New()
	c.Exts = map[string]interface{}{languageName: &licenseConfig{declared: declared{target: "//:mit"}}}

	res := l.GenerateRules(language.GenerateArgs{Config: c, File: parse(t, "a", "")})
	if len(res.Gen) != 1 || res.Gen[0].Kind() != "package" {
		t.Fatalf("unexpected result: %+v", res.Gen)
	}
	if got := res.Gen[0].AttrStrings(attrName); len(got) != 1 || got[0] != "//:mit" {
		t.Fatalf("attr = %v", got)
	}
}

func TestSubtree(t *testing.T) {
	l := NewLanguage()
	c := config.New()
	c.Exts = map[string]interface{}{}

	l.Configure(c, "", parse(t, "", "# gazelle:license_default //:mit\n# gazelle:license_subtree enterprise //:ent\n"))
	check := func(rel, want string) {
		t.Helper()
		child := *c
		child.Exts = map[string]interface{}{languageName: getConfig(c)}
		l.Configure(&child, rel, nil)
		if got := getConfig(&child).target; got != want {
			t.Fatalf("%s: target = %q, want %q", rel, got, want)
		}
	}
	check("server", "//:mit")
	check("enterprisex", "//:mit")
	check("enterprise", "//:ent")
	check("enterprise/server/util", "//:ent")
}

func TestFlags(t *testing.T) {
	l := NewLanguage().(*licenseLang)
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	l.RegisterFlags(fs, "fix", config.New())
	if err := fs.Parse([]string{"-license_default=//:mit", "-license_subtree=enterprise=//:ent"}); err != nil {
		t.Fatal(err)
	}
	c := config.New()
	c.Exts = map[string]interface{}{}
	if err := l.CheckFlags(fs, c); err != nil {
		t.Fatal(err)
	}
	l.Configure(c, "", nil)
	if got := getConfig(c).target; got != "//:mit" {
		t.Fatalf("root = %q", got)
	}
	l.Configure(c, "enterprise/x", nil)
	if got := getConfig(c).target; got != "//:ent" {
		t.Fatalf("enterprise = %q", got)
	}
	if err := fs.Parse([]string{"-license_subtree=bad"}); err == nil {
		t.Fatal("expected error for malformed subtree")
	}
}

func TestConfidenceSettings(t *testing.T) {
	l := NewLanguage().(*licenseLang)
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	l.RegisterFlags(fs, "fix", config.New())
	if err := fs.Parse([]string{"-license_confidence=95", "-license_confidence=65 LICENSE"}); err != nil {
		t.Fatal(err)
	}
	c := config.New()
	c.Exts = map[string]interface{}{}
	if err := l.CheckFlags(fs, c); err != nil {
		t.Fatal(err)
	}
	l.Configure(c, "", nil)
	cfg := getConfig(c)
	if cfg.confidence != 95 || cfg.fileConfidence["LICENSE"] != 65 {
		t.Fatalf("flags: %+v", cfg)
	}

	// A directive overrides the flag and is inherited; a file entry is keyed by
	// its path from the repository root.
	l.Configure(c, "sub", parse(t, "sub", "# gazelle:license_confidence 99\n# gazelle:license_confidence 70 ./LICENSE.txt\n"))
	l.Configure(c, "sub/deeper", nil)
	cfg = getConfig(c)
	if cfg.confidence != 99 || cfg.fileConfidence["LICENSE"] != 65 || cfg.fileConfidence["sub/LICENSE.txt"] != 70 {
		t.Fatalf("directives: %+v", cfg)
	}

	for _, bad := range []string{"-license_confidence=0", "-license_confidence=101", "-license_confidence=high", "-license_confidence=90 a b"} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		NewLanguage().(*licenseLang).RegisterFlags(fs, "fix", config.New())
		if err := fs.Parse([]string{bad}); err == nil {
			t.Errorf("%s: expected an error", bad)
		}
	}
}

func TestFilesDirectiveAndFlag(t *testing.T) {
	l := NewLanguage().(*licenseLang)
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	l.RegisterFlags(fs, "fix", config.New())
	if err := fs.Parse([]string{"-license_files=default NOTICE"}); err != nil {
		t.Fatal(err)
	}
	c := config.New()
	c.Exts = map[string]interface{}{}
	if err := l.CheckFlags(fs, c); err != nil {
		t.Fatal(err)
	}
	l.Configure(c, "", nil)
	if !isLicenseFile(getConfig(c).files, "NOTICE") {
		t.Fatal("flag not applied")
	}
	l.Configure(c, "sub", parse(t, "sub", "# gazelle:license_files COPYING\n"))
	l.Configure(c, "sub/deeper", nil)
	if f := getConfig(c).files; isLicenseFile(f, "LICENSE") || !isLicenseFile(f, "COPYING") {
		t.Fatalf("directive not inherited: %v", f)
	}
}

func TestLocalTarget(t *testing.T) {
	for _, tc := range []struct {
		label, rel, pkg, name string
		ok                    bool
	}{
		{"//:mit", "x", "", "mit", true},
		{"//_gazelle_generated:package_metadata", "", "_gazelle_generated", "package_metadata", true},
		{"//ent:mit", "", "ent", "mit", true},
		{":mit", "ent", "ent", "mit", true},
		{"@@//licenses:mit", "", "", "", false},
		{"@lic//:mit", "", "", "", false},
	} {
		pkg, name, ok := localTarget(tc.label, tc.rel)
		if pkg != tc.pkg || name != tc.name || ok != tc.ok {
			t.Errorf("localTarget(%q, %q) = %q, %q, %v", tc.label, tc.rel, pkg, name, ok)
		}
	}
}

func TestLicenseSuffix(t *testing.T) {
	for in, want := range map[string]string{"LICENSE": "license", "LICENSE.txt": "license_txt", "COPYING": "copying"} {
		if got := licenseSuffix(in); got != want {
			t.Errorf("licenseSuffix(%q) = %q, want %q", in, got, want)
		}
	}
}

// Nothing is checked in a repository that declares no license: go_repository
// runs the same Gazelle for the Go modules of every module of the build.
func TestNothingIsCheckedWithoutADeclaration(t *testing.T) {
	root := t.TempDir()
	write(t, root, "LICENSE", "Do what Initech says.\n")
	l := NewLanguage().(*licenseLang)
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	l.RegisterFlags(fs, "fix", config.New())
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	c := config.New()
	c.RepoRoot = root
	c.Exts = map[string]interface{}{}
	if err := l.CheckFlags(fs, c); err != nil {
		t.Fatal(err)
	}
	// Strict by default, but no declaration: this must not exit.
	l.Configure(c, "", nil)
	if res := l.GenerateRules(language.GenerateArgs{Config: c, Rel: ""}); len(res.Gen) != 0 {
		t.Errorf("nothing must be generated: %+v", res.Gen)
	}
}

func TestADeclarationByFlagTurnsTheChecksOn(t *testing.T) {
	l := NewLanguage().(*licenseLang)
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	l.RegisterFlags(fs, "fix", config.New())
	if err := fs.Parse([]string{"-license_default=//_gazelle_generated:package_metadata detect"}); err != nil {
		t.Fatal(err)
	}
	c := config.New()
	c.Exts = map[string]interface{}{}
	if err := l.CheckFlags(fs, c); err != nil {
		t.Fatal(err)
	}
	if !l.declared.Load() {
		t.Error("a -license_default flag is a declaration")
	}
}

func TestADeclarationByDirectiveTurnsTheChecksOn(t *testing.T) {
	for _, directive := range []string{"license_default //:mit MIT", "license_subtree sub //:mit MIT"} {
		l := NewLanguage().(*licenseLang)
		c := config.New()
		c.Exts = map[string]interface{}{}
		l.Configure(c, "", parse(t, "", "# gazelle:"+directive+"\n"))
		if !l.declared.Load() {
			t.Errorf("%q is a declaration", directive)
		}
	}
	l := NewLanguage().(*licenseLang)
	c := config.New()
	c.Exts = map[string]interface{}{}
	l.Configure(c, "", parse(t, "", "# gazelle:license_confidence 95\n"))
	if l.declared.Load() {
		t.Error("a confidence setting is not a declaration")
	}
}
