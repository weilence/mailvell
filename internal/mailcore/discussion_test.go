package mailcore

import "testing"

func TestGitHubDiscussion(t *testing.T) {
	const sender = `"Example (via GitHub) via list" <list@example.org>`
	for _, tc := range []struct {
		name, from, body, want string
	}{
		{"comment fragment", sender, "GitHub link: https://github.com/Example/Project/discussions/123#discussioncomment-4", "example/project/discussions/123"},
		{"formatted link", "<notifications@github.com>", "GitHub link:\n<https://github.com/example/project/discussions/123?query=yes>", "example/project/discussions/123"},
		{"generic forwarded link", "friend@example.org", "GitHub link: https://github.com/example/project/discussions/123", ""},
		{"body link without label", sender, "See https://github.com/example/project/discussions/123", ""},
		{"different host", sender, "GitHub link: https://github.com.example.org/example/project/discussions/123", ""},
		{"different resource", sender, "GitHub link: https://github.com/example/project/issues/123", ""},
		{"invalid discussion number", sender, "GitHub link: https://github.com/example/project/discussions/123abc", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := GitHubDiscussion(tc.from, tc.body); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
