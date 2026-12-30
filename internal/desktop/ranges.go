package desktop

import (
	"errors"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// satisfiesRange reports whether an npm range allows a stable version. It returns
// false for a range it can't read, so a security plan never treats an unproved
// constraint as compatible.
func satisfiesRange(version, expression string) bool {
	allowed, err := parseSpec(expression)
	return err == nil && allows(allowed, version)
}

func allows(allowed *semver.Constraints, version string) bool {
	v, err := semver.StrictNewVersion(strings.TrimPrefix(version, "v"))
	return err == nil && v.Prerelease() == "" && allowed.Check(v)
}

// parseSpec reads the range in a package.json entry, which may be an alias.
func parseSpec(spec string) (*semver.Constraints, error) {
	if strings.HasPrefix(spec, "npm:") {
		aliased, ok := aliasTargetVersion(spec)
		if !ok {
			return nil, errors.New("not an alias that can be read")
		}
		spec = aliased
	}
	return parseRange(spec)
}

var (
	tildeZero    = regexp.MustCompile(`~>?\s*v?0\.0\.0([-+][\w.+-]*)?`)
	aboveAnyPart = regexp.MustCompile(`(^|[^~])>\s*v?[*xX]`)
)

// parseRange reads an npm range. The library differs from npm in a few places: it
// reads commas, takes ~0.0.0 and anything above * to allow every version, and has
// no empty range. An empty one is refused, since it can be one that is missing.
func parseRange(expression string) (*semver.Constraints, error) {
	if strings.TrimSpace(expression) == "" || strings.Contains(expression, ",") || aboveAnyPart.MatchString(expression) {
		return nil, errors.New("not a range that can be read")
	}
	return semver.NewConstraint(tildeZero.ReplaceAllString(expression, "0.0.x"))
}

var tagName = regexp.MustCompile(`^[a-zA-Z][\w.-]*$`)

// isTag reports whether a range is instead the name of a tag, such as latest.
func isTag(expression string) bool {
	_, err := parseRange(expression)
	return err != nil && tagName.MatchString(expression)
}
