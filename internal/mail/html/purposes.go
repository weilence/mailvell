package mailhtml

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// Explanations annotate an existing hit. They do not control blocking or grants.
type purposeRule struct {
	Sender        string `json:"sender"`
	Host          string `json:"host"`
	PathPrefix    string `json:"pathPrefix"`
	Description   string `json:"description"`
	Documentation string `json:"documentation"`
}

var bundledPurposes = sync.OnceValue(func() []purposeRule {
	dir, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return nil
	}
	return loadPurposes(os.DirFS(dir))
})

func loadPurposes(root fs.FS) []purposeRule {
	f, err := root.Open("tracking/purposes.json")
	if err != nil {
		return nil
	}
	defer f.Close()
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	var pack struct {
		Version  int           `json:"version"`
		Revision uint64        `json:"revision"`
		Rules    []purposeRule `json:"rules"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&pack) != nil || d.Decode(new(any)) != io.EOF || pack.Version != 1 || pack.Revision == 0 {
		return nil
	}
	for _, r := range pack.Rules {
		u, err := url.Parse(r.Documentation)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" ||
			(u.Hostname() != r.Host && !strings.HasSuffix(u.Hostname(), "."+r.Host)) ||
			!mc.ValidTrackerHost(r.Host) || r.Sender == "" || mc.ImageSenderAddress(r.Sender) != r.Sender ||
			!strings.HasPrefix(r.PathPrefix, "/") || !strings.HasSuffix(r.PathPrefix, "/") || len(r.PathPrefix) < 3 ||
			strings.TrimSpace(r.Description) == "" || len(r.Description) > 1200 {
			return nil
		}
	}
	return pack.Rules
}

func matchPurpose(rules []purposeRule, sender, target string) purposeRule {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return purposeRule{}
	}
	host := mc.TrackerHost(u.Hostname())
	for _, r := range rules {
		if sender == r.Sender && host == r.Host && strings.HasPrefix(u.EscapedPath(), r.PathPrefix) {
			return r
		}
	}
	return purposeRule{}
}
