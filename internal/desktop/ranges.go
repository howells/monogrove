package desktop

import (
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

// satisfiesRange handles common npm stable ranges. Unsupported syntax returns
// false, so a security plan never treats an unproved constraint as compatible.
func satisfiesRange(version, expression string) bool {
	v := semver.Canonical("v" + strings.TrimPrefix(version, "v"))
	if v == "" || semver.Prerelease(v) != "" {
		return false
	}
	if strings.HasPrefix(expression, "npm:") {
		if r, ok := aliasTargetVersion(expression); ok {
			expression = r
		} else {
			return false
		}
	}
	for _, alternative := range strings.Split(expression, "||") {
		tokens := strings.Fields(strings.TrimSpace(alternative))
		if len(tokens) == 0 {
			continue
		}
		match := true
		for _, token := range tokens {
			if !satisfiesToken(v, token) {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
func satisfiesToken(v, token string) bool {
	if token == "*" || token == "x" || token == "X" {
		return true
	}
	operator := ""
	for _, op := range []string{">=", "<=", "^", "~", ">", "<", "="} {
		if strings.HasPrefix(token, op) {
			operator = op
			token = strings.TrimPrefix(token, op)
			break
		}
	}
	token = strings.TrimPrefix(token, "v")
	if operator == "" && (strings.ContainsAny(token, "xX*") || strings.Count(token, ".") < 2) {
		parts := strings.Split(token, ".")
		actual := strings.Split(strings.TrimPrefix(v, "v"), ".")
		for i, p := range parts {
			if p == "x" || p == "X" || p == "*" {
				return true
			}
			if i >= 3 || actual[i] != p {
				return false
			}
		}
		return true
	}
	if (operator == ">" || operator == "<" || operator == ">=" || operator == "<=") && strings.Count(token, ".") != 2 {
		return false
	}
	lower := semver.Canonical("v" + token)
	if lower == "" {
		return false
	}
	cmp := semver.Compare(v, lower)
	switch operator {
	case "":
		return cmp == 0
	case "=":
		return cmp == 0
	case ">=":
		return cmp >= 0
	case ">":
		return cmp > 0
	case "<=":
		return cmp <= 0
	case "<":
		return cmp < 0
	case "^", "~":
		parts := strings.Split(strings.TrimPrefix(lower, "v"), ".")
		numbers := make([]int, 3)
		for i := range 3 {
			n, err := strconv.Atoi(parts[i])
			if err != nil {
				return false
			}
			numbers[i] = n
		}
		index := 0
		if operator == "~" {
			index = 1
			if strings.Count(token, ".") == 0 {
				index = 0
			}
		} else if numbers[0] == 0 {
			index = 1
			if numbers[1] == 0 {
				index = 2
			}
		}
		numbers[index]++
		for i := index + 1; i < 3; i++ {
			numbers[i] = 0
		}
		upper := "v" + strconv.Itoa(numbers[0]) + "." + strconv.Itoa(numbers[1]) + "." + strconv.Itoa(numbers[2])
		return cmp >= 0 && semver.Compare(v, upper) < 0
	}
	return false
}
