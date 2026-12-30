// Command updaterules prepares separately licensed, offline image filters.
// Run from the repository root. No upstream JavaScript is executed.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	easy    = "easylist/easylist/15016199c58c59ef454b487c0c0b1aaa18b239df/easyprivacy/easyprivacy_general_emailtrackers.txt"
	trocker = "trockerapp/trocker/079679ccc46a3fd8b4dc2c6db624d3131e4a6853/"
)

type source struct {
	path, sha, file, notice string
	extract                 func(string) []string
}

var sources = []source{
	{easy, "86ce78eb41911e4ddbb4b5662cc2b93b70df803318215f38f5aba20621b76c7d", "easyprivacy/rules.txt",
		`# EasyPrivacy email tracking pixels — The EasyList authors (https://easylist.to/)
# Adapted by Mailvell under CC BY-SA 3.0 Unported.
# https://creativecommons.org/licenses/by-sa/3.0/legalcode
# Selected image rules with literal hosts and paths. Narrowed to host and
# path boundaries, omitted generic filters, normalized, deduplicated and sorted.`, easyRules},
	{trocker + "chrome/tracker-data.js", "79168d5a68cc3e0eaafc16593be2221682d58a27417679b7f2b42bb6ede1657c", "trocker/rules.txt",
		`# Trocker — https://github.com/trockerapp/trocker
# Apache License 2.0 (see LICENSE.txt).
# Modified by Mailvell: extracted a subset of open tracker paths, restricted
# matching to host and path boundaries, deduplicated and sorted.`, trockerRules},
	{trocker + "LICENSE", "c6596eb7be8581c18be736c846fb9173b69eccf6ef94c5135893ec56bd92ba08", "trocker/LICENSE.txt", "", nil},
}

// Deliberately exclude general patterns, hostname-only rules, exceptions,
// context modifiers and internal wildcards. A leading dot needs a subdomain.
var easyPattern = regexp.MustCompile(`^([./])([a-z0-9-]+(?:\.[a-z0-9-]+)+)(/[a-zA-Z0-9_./-]+\??)(?:\*)?(?:\$image)?$`)

func easyRules(data string) []string {
	var out []string
	for line := range strings.Lines(data) {
		m := easyPattern.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		path := m[3]
		switch path {
		case "/click/", "/clicks/", "/img/", "/CMSModules/", "/lib/", "/images/":
			continue
		}
		host := m[2]
		if m[1] == "." {
			host = "." + host
		}
		out = append(out, host+" "+path)
	}
	return out
}

var openPattern = regexp.MustCompile(`'\*://(\*\.)?([a-z0-9.-]+)(/[a-zA-Z0-9_./-]+)\*'`)

func trockerRules(data string) []string {
	_, open, ok := strings.Cut(data, "export const DEFAULT_OPEN_TRACKERS = [")
	if !ok {
		return nil
	}
	open, _, ok = strings.Cut(open, "export const DEFAULT_CLICK_TRACKERS")
	if !ok {
		return nil
	}
	var out []string
	for _, m := range openPattern.FindAllStringSubmatch(open, -1) {
		out = append(out, m[1]+m[2]+" "+m[3])
	}
	return out
}

func (s source) convert(data []byte) ([]byte, error) {
	if fmt.Sprintf("%x", sha256.Sum256(data)) != s.sha {
		return nil, fmt.Errorf("%s: unexpected source digest", s.file)
	}
	if s.extract == nil {
		// Keep the license text with a single final newline.
		return append(bytes.TrimRight(data, "\r\n"), '\n'), nil
	}
	rows := s.extract(string(data))
	if len(rows) == 0 {
		return nil, fmt.Errorf("%s: no matching rules", s.file)
	}
	slices.Sort(rows)
	rows = slices.Compact(rows)
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%s\n# Source: https://raw.githubusercontent.com/%s\n# SHA256: %s\n", s.notice, s.path, s.sha)
	for _, r := range rows {
		fmt.Fprintln(&buf, r)
	}
	fmt.Printf("%s: %d rules\n", s.file, len(rows))
	return buf.Bytes(), nil
}

func fetch(ctx context.Context, s source) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://raw.githubusercontent.com/"+s.path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", s.file, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return s.convert(data)
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	outputs := map[string][]byte{}
	for _, s := range sources {
		data, err := fetch(ctx, s)
		if err != nil {
			return err
		}
		outputs[s.file] = data
	}
	for file, data := range outputs {
		name := filepath.Join("resources", "tracking", file)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(name, data, 0644); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
