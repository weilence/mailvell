package mailcore

import (
	"regexp"
	"strings"
)

var githubDiscussionLink = regexp.MustCompile(
	`(?i)\bgithub link:\s*<?https://github\.com/([a-z0-9-]+/[a-z0-9_.-]+/discussions/[1-9][0-9]*)(?:$|[#?\s<>"\]\)])`,
)

// GitHubDiscussion identifies the discussion named by a GitHub notification.
// A comment anchor is not part of the discussion identity.
func GitHubDiscussion(from, body string) string {
	from = strings.ToLower(from)
	if !strings.Contains(from, "(via github)") && !strings.Contains(from, "notifications@github.com") {
		return ""
	}
	if match := githubDiscussionLink.FindStringSubmatch(body); match != nil {
		return strings.ToLower(match[1])
	}
	return ""
}
