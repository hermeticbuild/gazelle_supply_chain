package license

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// The plugin reads license files with the ScanCode Toolkit, which is a Python
// program: it calls its `scancode` executable.

// scancodeEnv names an environment variable that points at the executable.
// Without it the executable is looked up next to the running binary, which is
// where gazelle_tools_with_license installs it.
const scancodeEnv = "GAZELLE_SCANCODE"

// scancodeBinary locates the scancode executable.
func scancodeBinary() (string, error) {
	if p := os.Getenv(scancodeEnv); p != "" {
		return p, nil
	}
	if self, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(self); err == nil {
			self = real
		}
		p := filepath.Join(filepath.Dir(self), "scancode")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("reading licenses needs the scancode executable: set $%s, or build Gazelle with gazelle_tools_with_license(scancode_python = ...)", scancodeEnv)
}

type scancodeReport struct {
	LicenseReferences []struct {
		ID   string `json:"spdx_license_key"`
		Name string `json:"name"`
	} `json:"license_references"`
	Files []struct {
		PercentageOfLicenseText float64 `json:"percentage_of_license_text"`
		Copyrights              []struct {
			Copyright string `json:"copyright"`
		} `json:"copyrights"`
		LicenseDetections []struct {
			Expression string `json:"license_expression_spdx"`
			Matches    []struct {
				Score float64 `json:"score"`
			} `json:"matches"`
		} `json:"license_detections"`
	} `json:"files"`
}

// spdxToken splits an SPDX expression into license ids.
var spdxToken = regexp.MustCompile(`[A-Za-z0-9.+:-]+`)

// scancodeCustom is the prefix of the ids ScanCode gives to licenses that
// have no SPDX id; they are reported but are not standard licenses.
const scancodeCustom = "LicenseRef-scancode-"

// joinDetections combines the expressions ScanCode reports for one file (it
// gives one per detected license region) into a single expression, as all of
// them apply. When only AND is involved, the distinct ids joined with AND say
// the same without the repetition ScanCode produces ("MIT AND (MIT AND
// Apache-2.0)"). Otherwise the expressions are kept, parenthesized.
func joinDetections(ids, exprs []string) string {
	simple := true
	for _, e := range exprs {
		if strings.Contains(e, " OR ") || strings.Contains(e, " WITH ") {
			simple = false
		}
	}
	if simple {
		return strings.Join(ids, " AND ")
	}
	if len(exprs) == 1 {
		return exprs[0]
	}
	parts := make([]string, len(exprs))
	for i, e := range exprs {
		parts[i] = "(" + e + ")"
	}
	return strings.Join(parts, " AND ")
}

// A scan costs seconds and Gazelle asks about each file more than once, so
// the report is kept per file content.
var (
	scancodeMu    sync.Mutex
	scancodeCache = map[[sha256.Size]byte][]byte{}
)

// detectScancode scans text with ScanCode. Every license it finds is
// returned, including those of a file that holds several. Percent is the
// lower of the lowest match score and the share of the file ScanCode
// recognizes as license text. The text is confident when both reach
// minPercent. Licenses that have no SPDX id are returned too, with their names.
func detectScancode(text []byte, minPercent float64) (Detection, error) {
	key := sha256.Sum256(text)
	scancodeMu.Lock()
	report, ok := scancodeCache[key]
	scancodeMu.Unlock()
	if !ok {
		var err error
		if report, err = runScancode(text); err != nil {
			return Detection{}, err
		}
		scancodeMu.Lock()
		scancodeCache[key] = report
		scancodeMu.Unlock()
	}
	return parseScancode(report, minPercent)
}

func runScancode(text []byte) ([]byte, error) {
	bin, err := scancodeBinary()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "gazelle-scancode-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// ScanCode looks at the file name too, so keep a conventional one.
	if err := os.WriteFile(filepath.Join(dir, "LICENSE"), text, 0o600); err != nil {
		return nil, err
	}
	out := filepath.Join(dir, "report.json")
	var stderr bytes.Buffer
	cmd := exec.Command(bin, "--license", "--license-references", "--copyright", "--quiet", "--processes", "0", "--json", out, filepath.Join(dir, "LICENSE"))
	cmd.Stderr = &stderr
	cmd.Env = append(os.Environ(), "PYTHONWARNINGS=ignore")
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("scancode: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func parseScancode(data []byte, minPercent float64) (Detection, error) {
	var rep scancodeReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return Detection{}, fmt.Errorf("scancode: unreadable report: %v", err)
	}
	var d Detection
	if len(rep.Files) == 0 {
		return d, nil
	}
	f := rep.Files[0]
	lowest := 100.0
	var exprs []string
	for _, det := range f.LicenseDetections {
		if e := strings.TrimSpace(det.Expression); e != "" {
			exprs = appendUnique(exprs, e)
		}
		for _, m := range det.Matches {
			if m.Score < lowest {
				lowest = m.Score
			}
		}
		for _, id := range spdxToken.FindAllString(det.Expression, -1) {
			switch strings.ToUpper(id) {
			case "AND", "OR", "WITH":
				continue
			}
			d.IDs = appendUnique(d.IDs, id)
		}
	}
	for _, c := range f.Copyrights {
		d.Copyrights = appendUnique(d.Copyrights, c.Copyright)
	}
	if len(d.IDs) == 0 {
		return d, nil
	}
	d.Expression = joinDetections(d.IDs, exprs)
	d.Percent = min(lowest, f.PercentageOfLicenseText)
	d.Confident = lowest >= minPercent && f.PercentageOfLicenseText >= minPercent
	for _, r := range rep.LicenseReferences {
		if strings.HasPrefix(r.ID, scancodeCustom) && r.Name != "" {
			if d.Names == nil {
				d.Names = map[string]string{}
			}
			d.Names[r.ID] = r.Name
		}
	}
	return d, nil
}
