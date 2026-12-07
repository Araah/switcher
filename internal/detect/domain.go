package detect

import (
	"strings"
	"unicode"
)

var topLevelDomains = map[string]bool{}

func init() {
	for _, zone := range strings.Fields(`com net org io dev app ai me co
		ru su ua by kz eu uk us de es pt br ar uy`) {
		topLevelDomains[zone] = true
	}
}

func isDomainLabel(label string) bool {
	if label == "" {
		return false
	}
	for _, char := range label {
		if !unicode.IsLetter(char) && !unicode.IsDigit(char) && char != '-' {
			return false
		}
	}
	return true
}

func domainName(text string) (string, bool) {
	parts := strings.Split(strings.ToLower(text), ".")
	if len(parts) < 2 || !topLevelDomains[parts[len(parts)-1]] {
		return "", false
	}
	for _, part := range parts {
		if !isDomainLabel(part) {
			return "", false
		}
	}
	return parts[len(parts)-2], true
}
