// Package applicationresult projects customer-side configuration observations
// into bounded facts suitable for storage and assessment.
package applicationresult

import (
	"regexp"
	"strconv"
	"strings"
)

var days = regexp.MustCompile(`^([0-9]{1,5}) days?( configured)?$`)
var batchID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func ValidBatchID(value string) bool { return batchID.MatchString(value) }

func KnownKey(key string) bool {
	switch key {
	case "application_name", "application_vendor", "application_model", "application_region",
		"application_retention", "application_training_use", "application_service_audience",
		"application_knowledge_bases", "application_tools", "application_data_categories":
		return true
	}
	return false
}

func Project(key, value string) (string, bool) {
	if !KnownKey(key) {
		return "", false
	}
	v := strings.ToLower(strings.TrimSpace(value))
	switch v {
	case "", "unknown":
		return "unknown", true
	case "not_configured", "not configured", "not set", "none":
		return "not_configured", true
	}
	switch key {
	case "application_training_use":
		switch v {
		case "enabled", "true":
			return "enabled", true
		case "disabled", "false":
			return "disabled", true
		}
	case "application_service_audience":
		switch v {
		case "internal", "external", "public", "mixed":
			return v, true
		}
	case "application_region":
		switch v {
		case "cn", "us", "eu", "gb", "de", "fr", "sg", "jp", "hk", "au", "ca", "apac":
			return strings.ToUpper(v), true
		}
	case "application_retention":
		if match := days.FindStringSubmatch(v); match != nil {
			n, _ := strconv.Atoi(match[1])
			if n <= 36500 {
				return strconv.Itoa(n) + " days", true
			}
		}
	}
	return "configured", true
}

func Valid(key, value string) bool {
	canonical, ok := Project(key, value)
	return ok && canonical == value
}
