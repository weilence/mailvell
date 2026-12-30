package mailhtml

import (
	"io"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

// Keep the licensed data outside the executable. Only the first authorized
// download needs to read the files. Readers share an immutable index.
var bundledRules = sync.OnceValue(func() ruleIndex {
	dir, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return nil
	}
	return loadRulePacks(os.DirFS(dir))
})

type endpoint struct {
	path, reason string
	query        bool
}

type ruleIndex map[string][]endpoint

func loadRulePacks(root fs.FS) ruleIndex {
	index := ruleIndex{}
	for _, pack := range []struct{ file, reason string }{
		{"tracking/easyprivacy/rules.txt", "EasyPrivacy 邮件跟踪规则"},
		{"tracking/trocker/rules.txt", "Trocker 邮件跟踪规则"},
	} {
		for host, entries := range readPack(root, pack.file, pack.reason) {
			index[host] = append(index[host], entries...)
		}
	}
	return index
}

var ruleLine = regexp.MustCompile(`^((?:\*?\.)?[a-z0-9-]+(?:\.[a-z0-9-]+)+) (/[a-zA-Z0-9_./-]+)(\??)$`)

// Discard a malformed pack as a unit. Other packs and built-in checks remain active.
func readPack(root fs.FS, file, reason string) ruleIndex {
	f, err := root.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	index := ruleIndex{}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := ruleLine.FindStringSubmatch(line)
		if m == nil {
			return nil
		}
		index[m[1]] = append(index[m[1]], endpoint{m[2], reason, m[3] != ""})
	}
	return index
}

func (index ruleIndex) match(host string, u *url.URL) string {
	check := func(key string) string {
		for _, rule := range index[key] {
			if rule.query && u.RawQuery == "" {
				continue
			}
			if u.Path == rule.path || strings.HasSuffix(rule.path, "/") && strings.HasPrefix(u.Path, rule.path) {
				return rule.reason
			}
		}
		return ""
	}
	if reason := check(host); reason != "" {
		return reason
	}
	// *.example.org includes the apex. .example.org needs another label.
	for domain := host; domain != ""; {
		if reason := check("*." + domain); reason != "" {
			return reason
		}
		_, domain, _ = strings.Cut(domain, ".")
		if reason := check("." + domain); reason != "" {
			return reason
		}
	}
	return ""
}
