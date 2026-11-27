package license

import (
	"fmt"
	"strings"
)

// defaultConfidence is the minimum percentage a file needs, both for its
// lowest match score and for the share of it that is license text, unless
// license_confidence says otherwise.
const defaultConfidence = 90.0

// Detection is the outcome of reading a license file with ScanCode.
type Detection struct {
	// IDs are the distinct SPDX identifiers found, in order of first appearance.
	IDs []string
	// Expression is the SPDX license expression of the file, as ScanCode
	// reports it (see joinDetections).
	Expression string
	// Percent is the lower of the lowest match score and the share of the file
	// ScanCode recognizes as license text.
	Percent float64
	// Copyrights are the copyright notices found in the text.
	Copyrights []string
	// Confident reports whether Percent reached the requested minimum, that is
	// whether the file is made of licenses ScanCode recognizes, standard SPDX
	// ones or not.
	Confident bool
	// Names maps the non-SPDX ids found to their full names.
	Names map[string]string
}

// validateConfidence checks a minimum percentage.
func validateConfidence(percent float64) error {
	if percent <= 0 || percent > 100 {
		return fmt.Errorf("license confidence must be in (0, 100], got %v", percent)
	}
	return nil
}

// Detect reads text with the ScanCode Toolkit. minPercent is the confidence
// needed for the text to count as made of known licenses; a value <= 0 selects
// defaultConfidence. It needs the scancode executable (see scancodeBinary).
func Detect(text []byte, minPercent float64) (Detection, error) {
	if minPercent <= 0 {
		minPercent = defaultConfidence
	}
	if err := validateConfidence(minPercent); err != nil {
		return Detection{}, err
	}
	return detectScancode(text, minPercent)
}

func appendUnique(ids []string, id string) []string {
	id = strings.TrimSpace(id)
	for _, have := range ids {
		if have == id {
			return ids
		}
	}
	return append(ids, id)
}
