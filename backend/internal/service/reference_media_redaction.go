package service

import (
	"regexp"
	"strings"
)

// Only removes signed R2 links from stored diagnostics; the actual video
// request and authorized upload response retain their complete query.
var referenceMediaR2Host = regexp.MustCompile(`(?i)r2\.cloudflarestorage\.com`)
var referenceMediaR2Link = regexp.MustCompile(`(?i)https?://[^\s"'<>\\/?]+\.r2\.cloudflarestorage\.com(?:/[^\s"'<>\\]*)?`)

func redactReferenceMediaSignedURLs(s string) string {
	if !referenceMediaR2Host.MatchString(s) {
		return s
	}
	lower := strings.ToLower(s)
	if !strings.Contains(lower, "x-amz-signature") && !strings.Contains(lower, "x-amz-credential") {
		return s
	}
	out := referenceMediaR2Link.ReplaceAllStringFunc(s, func(link string) string {
		lower := strings.ToLower(link)
		if strings.Contains(lower, "x-amz-signature") || strings.Contains(lower, "x-amz-credential") {
			return "[REDACTED R2 SIGNED URL]"
		}
		return link
	})
	// Malformed or escaped URL fragments are not safe to preserve.
	lower = strings.ToLower(out)
	if strings.Contains(lower, "r2.cloudflarestorage.com") &&
		(strings.Contains(lower, "x-amz-signature") || strings.Contains(lower, "x-amz-credential")) {
		return "[REDACTED R2 SIGNED URL]"
	}
	return out
}
