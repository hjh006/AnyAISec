package dataformat

import (
	"regexp"
	"strings"
)

var credentialShapes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bbearer\s+[a-z0-9+/_.=-]{8,}`),
	regexp.MustCompile(`(?:sgw_[a-f0-9]{64}|(?:spr|spl|spai|spcd)_[a-zA-Z0-9_-]{43}|sk-[a-zA-Z0-9_-]{20,})`),
	regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA |ENCRYPTED )?PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)\bauthorization["']?\s*[:=]\s*["']?(?:bearer|basic)\s+[a-z0-9+/_.=-]{8,}`),
	regexp.MustCompile(`(?i)\b(?:api[_-]?key|client[_-]?secret|access[_-]?token)["']?\s*[:=]\s*["']?[a-z0-9+/_.=-]{12,}`),
	regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|refresh[_-]?token)["']?\s*[:=]\s*["']?[^\s"',}]+`),
	regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s/@:]*:[^\s/@]+@`),
	regexp.MustCompile(`(?:密码|口令|密钥)\s*[:：=]\s*["']?[^\s"',}]+`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`),
}

// ContainsCredential uses the same credential patterns at the configuration
// boundary and on the approved external model text path.
func ContainsCredential(value string) bool {
	for _, re := range credentialShapes {
		if re.MatchString(value) {
			return true
		}
	}
	return false
}

var labelToken = regexp.MustCompile(`[A-Za-z0-9@._+%-]+`)
var labelNumber = regexp.MustCompile(`[0-9]+[Xx]?`)

// SensitiveLabel checks bounded administrative names that must remain readable.
// Business text and observations have separate result-only representations.
func SensitiveLabel(values ...string) bool {
	for _, v := range values {
		if ContainsCredential(v) {
			return true
		}
		if !strings.ContainsAny(v, "@0123456789") {
			continue
		}
		for _, token := range labelToken.FindAllString(v, -1) {
			if Matches("email", strings.TrimRight(token, ".")) {
				return true
			}
		}
		for _, num := range labelNumber.FindAllString(v, -1) {
			if Matches("phone", num) || Matches("national_id", num) || Matches("financial_account", num) {
				return true
			}
		}
	}
	return false
}
