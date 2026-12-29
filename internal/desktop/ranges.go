package desktop

import (
	"cmp"
	"errors"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// satisfiesRange reports whether an npm range allows a stable version. It returns
// false for a range it can't read, so a security plan never treats an unproved
// constraint as compatible.
func satisfiesRange(version, expression string) bool {
	v, err := semver.StrictNewVersion(strings.TrimPrefix(version, "v"))
	if err != nil || v.Prerelease() != "" {
		return false
	}
	if strings.HasPrefix(expression, "npm:") {
		var ok bool
		if expression, ok = aliasTargetVersion(expression); !ok {
			return false
		}
	}
	allowed, err := parseRange(expression)
	return err == nil && allowed.Check(v)
}

func parseRange(expression string) (*semver.Constraints, error) {
	if strings.Contains(expression, ",") {
		return nil, errors.New("npm has no commas in a range")
	}
	return semver.NewConstraint(cmp.Or(strings.TrimSpace(expression), "*"))
}

var tagName = regexp.MustCompile(`^[a-zA-Z][\w.-]*$`)

// isTag reports whether a range is instead the name of a tag, such as latest.
func isTag(expression string) bool {
	_, err := parseRange(expression)
	return err != nil && tagName.MatchString(expression)
}
