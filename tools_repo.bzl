"""Repository rule that builds Gazelle's go_repository tools with the license plugin.

go_repository always runs the Gazelle binary from
@bazel_gazelle_go_repository_tools. Overriding that repo (see
`override_repo` in the example MODULE.bazel) makes every go_deps repository
run a Gazelle that also knows the `license_default` / `license_subtree`
directives.

The binaries are built with the host `go` (the same constraint the stock
tools repo has), using `go build -overlay` so the plugin and the language list
are injected into the Gazelle module without modifying it.

The plugin reads license files with the ScanCode Toolkit. `scancode_python`
points at a hermetic interpreter (for example rules_python's
`@python_3_12_host//:python`); the rule builds a venv from the hash-locked
`scancode_requirements.lock` (wheels only, every hash verified) and installs a
`bin/scancode` wrapper next to the Gazelle binary, where the plugin finds it.
"""

_BUILD = """\
package(default_visibility = ["//visibility:public"])

filegroup(name = "fetch_repo", srcs = ["bin/fetch_repo"])

filegroup(name = "gazelle", srcs = ["bin/gazelle"])

filegroup(name = "generate_repo_config", srcs = ["bin/generate_repo_config"])

filegroup(name = "scancode", srcs = ["bin/scancode"])

exports_files(["ROOT"])
"""

_LANGS = """\
package main

import (
	"github.com/bazelbuild/bazel-gazelle/language"
	"github.com/bazelbuild/bazel-gazelle/language/bazel/visibility"
	golang "github.com/bazelbuild/bazel-gazelle/language/go"
	"github.com/bazelbuild/bazel-gazelle/language/license"
	"github.com/bazelbuild/bazel-gazelle/language/proto"
)

var languages = []language.Language{
	visibility.NewLanguage(),
	proto.NewLanguage(),
	golang.NewLanguage(),
	license.NewLanguage(),
}
"""

# Gazelle releases where cmd/gazelle/main.go already declares `languages`.
_LANGS_INIT = """\
package main

import (
	"github.com/bazelbuild/bazel-gazelle/language"
	"github.com/bazelbuild/bazel-gazelle/language/bazel/visibility"
	golang "github.com/bazelbuild/bazel-gazelle/language/go"
	"github.com/bazelbuild/bazel-gazelle/language/license"
	"github.com/bazelbuild/bazel-gazelle/language/proto"
)

func init() {
	languages = []language.Language{
		visibility.NewLanguage(),
		proto.NewLanguage(),
		golang.NewLanguage(),
		license.NewLanguage(),
	}
}
"""

# Newer Gazelle checkouts (with a v2 module) take v2 languages; the plugin
# implements the v1 interface, which compat adapts.
_LANGS_V2 = """\
package main

import (
	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"github.com/bazelbuild/bazel-gazelle/language/defaults"
	golang "github.com/bazelbuild/bazel-gazelle/language/go"
	"github.com/bazelbuild/bazel-gazelle/language/license"
	"github.com/bazelbuild/bazel-gazelle/language/proto"
)

func init() {
	languages = []language.Language{
		defaults.NewV2(),
		proto.NewV2(),
		golang.NewV2(),
		compat.LanguageV2(license.NewLanguage()),
	}
}
"""

def _install_scancode(ctx):
    """Installs scancode so that the repository can be moved: nothing refers to its own location.

    The interpreter is copied into the repository, the wheels go to a plain `--target` directory
    (no venv: a venv records the absolute path of its interpreter and of itself) and `bin/scancode`
    locates both relative to its own path. This lets Bazel store the repository in its (remote)
    repo contents cache and materialize it anywhere.
    """
    lock = ctx.path(ctx.attr.scancode_requirements)
    ctx.watch(lock)
    host_python = ctx.path(ctx.attr.scancode_python)
    prefix = ctx.execute([str(host_python), "-c", "import sys; print(sys.base_prefix)"])
    if prefix.return_code:
        fail("failed to locate the interpreter of scancode_python: " + prefix.stderr)
    result = ctx.execute(["cp", "-R", prefix.stdout.strip(), str(ctx.path("python"))])
    if result.return_code:
        fail("failed to copy the interpreter: " + result.stderr)
    python = ctx.path("python").get_child("bin", "python3")
    env = {"PIP_DISABLE_PIP_VERSION_CHECK": "1", "PYTHONDONTWRITEBYTECODE": "1"}
    for args in [
        # --only-binary and --require-hashes: nothing is built or unpinned.
        [str(python), "-m", "pip", "install", "--quiet", "--only-binary=:all:", "--require-hashes", "--no-deps", "--target", str(ctx.path("scancode_site")), "-r", str(lock)],
    ]:
        result = ctx.execute(args, environment = env)
        if result.return_code:
            fail("failed to set up scancode (%s): %s" % (" ".join(args[:3]), result.stderr))
    # pip writes console scripts whose shebang is the absolute path of the interpreter; none is used.
    ctx.delete(ctx.path("scancode_site").get_child("bin"))
    ctx.file(
        "bin/scancode",
        """#!/bin/sh
d=$(cd "$(dirname "$0")/.." && pwd -P)
PYTHONPATH="$d/scancode_site${PYTHONPATH:+:$PYTHONPATH}" PYTHONDONTWRITEBYTECODE=1 exec "$d/python/bin/python3" -c 'import sys; from scancode.cli import scancode; sys.argv[0] = "scancode"; scancode()' "$@"
""",
        executable = True,
    )

def _impl(ctx):
    # The Go SDK comes from the `go_sdk_root` attribute (rules_go's hermetic SDK), not from PATH,
    # so the result only depends on the declared inputs.
    go = ctx.path(ctx.attr.go_sdk_root).dirname.get_child("bin", "go")
    if not go.exists:
        fail("%s has no bin/go: go_sdk_root must be the ROOT file of a Go SDK." % ctx.attr.go_sdk_root)

    # -overlay keys must match the real path Go sees, so resolve symlinks.
    resolved = ctx.execute(["sh", "-c", 'cd "$1" && pwd -P', "sh", str(ctx.path(Label("@gazelle//:MODULE.bazel")).dirname)])
    if resolved.return_code:
        fail("failed to resolve the gazelle source dir: " + resolved.stderr)
    gazelle_dir = resolved.stdout.strip()
    plugin = ctx.path(Label("//:language.go"))
    detect = ctx.path(Label("//:detect.go"))
    files = ctx.path(Label("//:files.go"))
    scancode = ctx.path(Label("//:scancode.go"))
    ctx.watch(plugin)
    ctx.watch(detect)
    ctx.watch(files)
    ctx.watch(scancode)

    # Build with a copy of the module files so the v2 replace below doesn't
    # touch Gazelle's own; -mod=mod bypasses Gazelle's vendor directory.
    # Gazelle versions whose binary already takes v2 languages are split into
    # two modules joined by go.work, which -modfile can't use; point the root
    # module at the local v2 module instead.
    replace = ""
    if "bazel-contrib/bazel-gazelle/v2" in ctx.read(gazelle_dir + "/go.mod"):
        replace = "replace github.com/bazel-contrib/bazel-gazelle/v2 => %s/v2\n" % gazelle_dir
    ctx.file("overlay.mod", ctx.read(gazelle_dir + "/go.mod") + "\n" + replace)
    ctx.file("overlay.sum", ctx.read(gazelle_dir + "/go.sum"))

    langs_src = ctx.read(gazelle_dir + "/cmd/gazelle/langs.go")
    if "bazel-gazelle/v2/language" in langs_src:
        langs = _LANGS_V2
    elif "func init()" in langs_src:
        langs = _LANGS_INIT
    else:
        langs = _LANGS
    ctx.file("overlay/langs.go", langs)
    ctx.file("overlay.json", json.encode({"Replace": {
        gazelle_dir + "/cmd/gazelle/langs.go": str(ctx.path("overlay/langs.go")),
        gazelle_dir + "/language/license/language.go": str(plugin),
        gazelle_dir + "/language/license/detect.go": str(detect),
        gazelle_dir + "/language/license/files.go": str(files),
        gazelle_dir + "/language/license/scancode.go": str(scancode),
    }}))

    for tool in ["gazelle", "fetch_repo", "generate_repo_config"]:
        result = ctx.execute(
            [
                go,
                "build",
                "-trimpath",
                "-overlay",
                str(ctx.path("overlay.json")),
                "-mod=mod",
                "-modfile",
                str(ctx.path("overlay.mod")),
                "-o",
                str(ctx.path("bin/" + tool)),
                "./cmd/" + tool,
            ],
            working_directory = gazelle_dir,
            # GOTOOLCHAIN=local: never let go download another toolchain than the SDK given.
            environment = {"CGO_ENABLED": "0", "GOWORK": "off", "GOTOOLCHAIN": "local"},
        )
        if result.return_code:
            fail("failed to build %s: %s" % (tool, result.stderr))

    _install_scancode(ctx)

    # Build-time files that hold absolute paths: not needed once the tools are built.
    for path in ["overlay.json", "overlay.mod", "overlay.sum", "overlay"]:
        ctx.delete(path)

    ctx.file("BUILD.bazel", _BUILD)
    ctx.file("ROOT", "")

    # The repository only depends on its attributes, the watched files and the variables of
    # `environ`, so Bazel may store it in the (remote) repo contents cache.
    return ctx.repo_metadata(reproducible = True)

gazelle_tools_with_license = repository_rule(
    _impl,
    attrs = {
        "go_sdk_root": attr.label(
            allow_single_file = True,
            mandatory = True,
            doc = "The ROOT file of the Go SDK that builds the tools, for example rules_go's `@go_sdk//:host_compatible_root_file`. bin/go is taken from its directory.",
        ),
        "scancode_python": attr.label(
            allow_single_file = True,
            mandatory = True,
            doc = "A hermetic Python interpreter (3.12 for the default lock) that hosts scancode, which reads the license files.",
        ),
        "scancode_requirements": attr.label(
            allow_single_file = True,
            default = Label("//:scancode_requirements.lock"),
            doc = "Hash-locked requirements for scancode; regenerate with uv pip compile --universal --generate-hashes.",
        ),
    },
    environ = ["GOPROXY", "GOCACHE", "GOPATH"],
    doc = "Builds a Gazelle (go, proto, visibility, license) in the layout go_repository expects.",
)
