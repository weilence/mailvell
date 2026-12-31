package ui

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"maps"
	stdmail "net/mail"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/mail/html"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
)

//go:embed reader/index.html
var readerTemplate string

var readerHTML = strings.ReplaceAll(readerTemplate, "{{IMAGE_ORIGIN}}", mailhtml.ImageOrigin())

//go:embed reader/reader.js
var readerSource string

//go:embed reader/darkmode.js
var readerColors string

const nativeFrameLinks = runtime.GOOS == "darwin"

var readerJS = "(" + readerSource + ")(" + readerColors + "," + strconv.FormatBool(nativeFrameLinks) + ")"

// Snapshots contain immutable references. Only the wire types below are
// serialized. In particular, raw MIME and attachment bytes never cross.
type readerAnchor struct{ ID, Offset int }

type readerSnapshot struct {
	grants          map[int]uint64
	resume          *readerAnchor
	scope           Key
	Thread          int
	Selected, Focus int
	Dark, Locked    bool
	Scale           float32
	Items           []readerItem
}
type readerItem struct {
	External                           mc.ExternalResources
	TrackerHosts                       []string
	ImageMode                          string
	ID                                 int
	Row                                mail.Summary
	Open, Allow, Invalid, Retry, Plain bool
	Message                            *mail.Message
}
type wireCard struct {
	ID                                    int
	Open, Retry, Unread                   bool
	Name, Initial, Date, Preview, Subject string
	From, To, Cc                          []stdmail.Address
	Details                               [][2]string
	Body                                  *wireBody `json:",omitempty"`
}
type wireBody struct {
	HTML            string
	Plain           []wireBlock
	Notice          string
	Sender, CanLoad bool
	Files           []wireFile
	Total           string `json:",omitempty"`
	resources       map[string]mailhtml.ImageResource
	embedded        map[string]bool
}
type wireFile struct {
	Index      int
	Name, Size string
	Message    *wireMessage `json:",omitempty"`
}
type wireMessage struct {
	Subject, From, To, Date string
	LinkOffset              int
	Body                    *wireBody
}
type wireBlock struct {
	Depth int
	Runs  []wireRun
}
type wireRun struct {
	Text string
	Link int // one-based, zero means ordinary text
}

func embeddedFile(m *mail.Message, file mail.Attachment, embedded map[string]bool) bool {
	return embedded[file.ContentID] && bytes.Equal(file.Data, m.InlineImages[file.ContentID])
}

func renderBody(item readerItem, dark bool) (*wireBody, []string) {
	body, links := renderContent(item, dark)
	m := item.Message
	total := 0
	for i, file := range m.Attachments {
		if embeddedFile(m, file, body.embedded) {
			continue
		}
		total += len(file.Data)
		f := wireFile{Index: i, Name: file.Name, Size: attachmentSize(len(file.Data))}
		if file.IsMessage {
			// Only preview one level. Never inherit image grants from the enclosing sender.
			h := codec.ParseHeaders(file.Data)
			if nested, err := codec.DecodeMessage(mail.Summary{}, file.Data); err == nil && h.Headers.Complete {
				preview, urls := renderContent(readerItem{Message: &nested, Plain: item.Plain}, dark)
				preview.CanLoad, preview.Sender = false, false
				f.Message = &wireMessage{
					Subject: title(h.Subject),
					From:    codec.AddressDisplay(h.From, true), To: codec.AddressDisplay(h.To, true),
					Body: preview, LinkOffset: len(links),
				}
				if !h.Date.IsZero() {
					f.Message.Date = h.Date.Local().Format("2006-01-02 15:04")
				}
				links = append(links, urls...)
			}
		}
		body.Files = append(body.Files, f)
	}
	if len(body.Files) > 0 {
		body.Total = attachmentSize(total)
	}
	return body, links
}

func renderContent(item readerItem, dark bool) (*wireBody, []string) {
	m := item.Message
	body := &wireBody{}
	if item.Plain {
		body.Notice = "HTML 预览不可用，显示纯文本"
	} else if m.HTML != "" {
		doc, err := mailhtml.RenderWithResources(m.HTML, m.InlineImages, item.Allow, dark, item.External)
		if err == nil {
			body.HTML = doc.HTML
			body.embedded = doc.Embedded
			body.resources = doc.Resources
			if doc.Remote && !item.Allow {
				body.Notice = "远程图片未加载"
				body.CanLoad = !item.Invalid
				body.Sender = mc.ImageSenderAddress(item.Row.From) != ""
				if item.Invalid {
					body.Notice = "图片代理配置不受支持，请在网络与代理中重新设置。"
					body.Sender = false
				}
			}
			links := make([]string, len(doc.Links))
			for i := range links {
				links[i] = doc.Links["https://mailvell-preview.invalid/link/"+strconv.Itoa(i)]
			}
			return body, links
		}
		body.Notice = "HTML 预览不可用，显示纯文本"
	}

	if strings.TrimSpace(m.Body) == "" {
		return body, nil
	}
	var links []string
	budget := 512
	for _, block := range plainBlocks(m.Body) {
		b := wireBlock{Depth: block.depth}
		mailhtml.SplitLinks(block.text, &budget, func(text, url string) {
			run := wireRun{Text: text}
			if url != "" {
				links = append(links, url)
				run.Link = len(links)
			}
			b.Runs = append(b.Runs, run)
		})
		body.Plain = append(body.Plain, b)
	}
	return body, links
}

// Order is sent only on structural changes. Cards holds replacements for
// changed rows only. An omitted Body preserves the existing iframe.
type readerPatch struct {
	Resume          *readerAnchor `json:",omitempty"`
	Reset           bool          `json:",omitempty"`
	Selected, Focus int
	Dark, Locked    bool
	Scale           float32
	Order           []int
	Cards           []wireCard
}

type readerVersion struct {
	grants          map[int]uint64
	scope           Key
	order           []int
	items           map[int]readerItem
	dark, locked    bool
	scale           float32
	selected, focus int
}

func sameReaderBody(a, b readerItem) bool {
	if a.External != b.External || a.ImageMode != b.ImageMode || a.Allow != b.Allow || a.Invalid != b.Invalid || a.Plain != b.Plain || a.Row.From != b.Row.From {
		return false
	}
	if a.Message == b.Message {
		return true
	}
	// Selected and thread reads can deliver different copies of the same MIME.
	x, y := a.Message, b.Message
	if x == nil || y == nil {
		return false
	}
	return x.HTML == y.HTML && x.Body == y.Body &&
		maps.EqualFunc(x.InlineImages, y.InlineImages, bytes.Equal) &&
		slices.EqualFunc(x.Attachments, y.Attachments, func(left, right mail.Attachment) bool {
			if left.IsMessage || right.IsMessage {
				if left.IsMessage != right.IsMessage || !bytes.Equal(left.Data, right.Data) {
					return false
				}
			}
			return left.Name == right.Name && left.ContentID == right.ContentID && len(left.Data) == len(right.Data)
		})
}

func (s readerSnapshot) patch(prev *readerVersion) (readerPatch, *readerVersion, map[int][]string) {
	if prev == nil {
		prev = &readerVersion{}
	}
	p := readerPatch{Reset: s.scope != prev.scope, Selected: s.Selected, Focus: s.Focus, Dark: s.Dark, Locked: s.Locked, Scale: s.Scale}
	if s.Focus != prev.focus {
		p.Resume = s.resume
	}
	version := &readerVersion{
		grants: s.grants,
		scope:  s.scope,
		dark:   s.Dark, locked: s.Locked, scale: s.Scale, selected: s.Selected, focus: s.Focus,
		order: make([]int, 0, len(s.Items)), items: make(map[int]readerItem, len(s.Items)),
	}
	links := make(map[int][]string)
	for _, item := range s.Items {
		version.order = append(version.order, item.ID)
		version.items[item.ID] = item
		old, exists := prev.items[item.ID]
		bodyChanged := !exists || s.grants[item.ID] != prev.grants[item.ID] || !sameReaderBody(old, item) || prev.dark != s.Dark
		if !bodyChanged && old.Row == item.Row && old.Open == item.Open && old.Retry == item.Retry {
			continue
		}
		r := item.Row
		name, _ := codec.AddressParts(r.From)
		if name == "" {
			name = "未知发件人"
		}
		w := wireCard{
			ID: item.ID, Open: item.Open, Retry: item.Retry, Unread: !r.Seen,
			Name: name, Initial: avatarInitial(name), Preview: r.Preview, Subject: title(r.Subject),
			From: codec.AddressList(r.From), To: codec.AddressList(r.To), Cc: codec.AddressList(r.Cc),
		}
		if !r.Date.IsZero() {
			w.Date = r.Date.Local().Format("2006-01-02 15:04 MST")
		}
		if w.Preview == "" {
			w.Preview = title(r.Subject)
		}
		for _, f := range headerFields(r) {
			if f.label != "发件人" && f.label != "收件人" && f.label != "抄送" {
				w.Details = append(w.Details, [2]string{f.label, f.value})
			}
		}
		if item.Open && item.Message != nil && bodyChanged {
			w.Body, links[item.ID] = renderBody(item, s.Dark)
		}
		p.Cards = append(p.Cards, w)
	}
	if !slices.Equal(prev.order, version.order) {
		p.Order = version.order
	}
	return p, version, links
}

func (p readerPatch) unchanged(prev *readerVersion) bool {
	return prev != nil && !p.Reset && p.Order == nil && len(p.Cards) == 0 && p.Selected == prev.selected && p.Focus == prev.focus && p.Dark == prev.dark && p.Scale == prev.scale && p.Locked == prev.locked
}

// Publish headers immediately. Only complete snapshots can supersede a
// queued update. Deltas are computed against the last delivered snapshot.
func queueReaderUpdate(updates chan readerSnapshot, next readerSnapshot) {
	select {
	case <-updates:
	default:
	}
	updates <- next
}

func (c *conversation) mount(web *mygo.WebView, proxy mc.ImageProxySettings, fail func()) func(readerSnapshot) {
	host := ui.Current()
	c.openURL = browserOpener(host)
	life, cancel := context.WithCancel(context.Background())
	page := web.Page()
	images := mailhtml.NewImages(page, proxy)
	if c.view != nil && c.view.actions.ImageStore != nil {
		images.SetImageStore(c.view.actions.ImageStore())
	}
	c.allowTracker = images.AllowTracker
	c.trackerFor = images.TrackerFor
	c.retryImages = images.RetryFailed
	ui.OnCleanup(func() {
		cancel()
		images.Close()
		web.Destroy()
	})
	// Keep the native surface composited across selections. Disable commands
	// until the new thread replaces the old DOM in one browser task.
	active := ui.NewSignal(false)
	thread := 0
	var scope Key
	inactive := func() bool { return !active.Get() }
	ui.WebView(web).Label("邮件会话").Style(wide, grow).IgnoreInput(inactive).AccessHidden(inactive)
	ui.OnCleanup(page.OnContextMenu(func(e *mygo.ContextMenuEvent) {
		if !active.Peek() {
			e.PreventDefault()
			return
		}
		c.readerMenu(host, e)
	}))
	ui.OnCleanup(page.OnConsoleMessage(func(m mygo.ConsoleMessage) {
		if strings.HasPrefix(m.Text, "mailvell:") {
			host.Post(func() {
				if life.Err() != nil {
					return
				}
				if raw, ok := strings.CutPrefix(m.Text, "mailvell:shown:"); ok {
					id, err := strconv.Atoi(raw)
					if err == nil && id == thread && c.showSubject(id) {
						images.Show(id)
						active.Set(true)
					}
				} else if active.Peek() {
					c.command(m.Text)
				}
			})
		}
	}))
	ui.OnCleanup(page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		id, index, ok := readerNavigation(e)
		if nativeFrameLinks && ok {
			host.Post(func() {
				if life.Err() == nil && active.Peek() {
					c.dispatch(id, "link", index)
				}
			})
		}
	}))
	reportFailure := func() {
		host.Post(func() {
			if life.Err() == nil {
				fail()
			}
		})
	}
	ui.OnCleanup(page.OnRenderProcessGone(func(string) { reportFailure() }))
	// Coalesce snapshots while the browser is busy. A single writer keeps all
	// incremental patches in order, even across rapid keyboard navigation.
	updates := make(chan readerSnapshot, 1)
	// Drop old partitions even when the mailbox is empty and no patch is sent.
	ui.WatchFunc(func() *mc.Config { return c.view.state.Config.Get() }, func(cfg, _ *mc.Config) {
		scopes := make(map[string]bool, len(cfg.Accounts))
		for _, ac := range cfg.Accounts {
			scopes[storage.Scope(ac)] = true
		}
		images.RetainImageScopes(scopes)
	}, nil)
	send := func(s readerSnapshot) {
		if thread != s.Thread {
			thread = s.Thread
			active.Set(false)
		}
		if scope != s.scope || s.Thread == 0 {
			scope = s.scope
			c.displayedSubject.Set("")
		} else if active.Peek() {
			c.showSubject(s.Thread)
		}
		var accountScope string
		if ac, ok := c.view.state.Config.Peek().AccountByID(s.scope.Box); ok {
			accountScope = storage.Scope(ac)
		}
		allowed := make(map[int]mailhtml.ImageAccess)
		for _, item := range s.Items {
			if (item.Allow || item.External.Styles || item.External.Fonts) && item.Open && !item.Plain && item.Message != nil && accountScope != "" {
				allowed[item.ID] = mailhtml.ImageAccess{External: item.External, BlockImages: !item.Allow, Scope: accountScope, Mode: item.ImageMode, Sender: mc.ImageSenderAddress(item.Row.From), Hosts: item.TrackerHosts}
			}
		}
		s.grants = images.Select(s.Thread, allowed)
		queueReaderUpdate(updates, s)
	}
	loaded := make(chan struct{}, 1)
	ui.OnCleanup(page.OnDidFinishLoad(func() {
		select {
		case loaded <- struct{}{}:
		default:
		}
	}))
	page.LoadHTML(readerHTML, "")
	go func() {
		timeout := time.NewTimer(8 * time.Second)
		defer timeout.Stop()
		eval := func(script string) bool {
			ctx, stop := context.WithTimeout(life, 8*time.Second)
			defer stop()
			result, err := page.EvalContext(ctx, script)
			return err == nil && result == true
		}
		for {
			select {
			case <-life.Done():
				return
			case <-timeout.C:
				reportFailure()
				return
			case <-loaded:
				// The initial about:blank can finish before LoadHTML.
				if eval(readerJS) {
					goto ready
				}
			}
		}
	ready:
		var previous *readerVersion
		for {
			select {
			case <-life.Done():
				return
			case <-images.Changes():
				changes := images.TrackerUpdates()
				if len(changes) == 0 {
					continue
				}
				data, err := json.Marshal(changes)
				if err != nil || !eval("window.updateTrackers("+string(data)+")") {
					reportFailure()
					return
				}
			case next := <-updates:
				patch, versions, links := next.patch(previous)
				// A newer complete snapshot may have arrived during HTML cleaning.
				if life.Err() != nil || len(updates) > 0 || patch.unchanged(previous) {
					continue
				}
				for _, card := range patch.Cards {
					if card.Body != nil {
						images.Replace(card.ID, next.grants[card.ID], card.Body.resources)
					}
				}

				data, err := json.Marshal(patch)
				if err != nil || !eval("window.renderConversation("+string(data)+")") {
					reportFailure()
					return
				}
				host.Post(func() {
					if life.Err() != nil || thread != next.Thread {
						return
					}
					c.view.state.readerReady.Set(true)
					for id := range c.links {
						if versions.items[id].Message == nil {
							delete(c.links, id)
							delete(c.embedded, id)
						}
					}
					for id, urls := range links {
						c.links[id] = urls
					}
					for _, r := range patch.Cards {
						if r.Body != nil {
							c.embedded[r.ID] = r.Body.embedded
						}
					}
				})
				previous = versions
			}
		}
	}()
	return send
}

// Cancel synchronously, before the WebView can leave the reader. Only a
// user gesture on a local placeholder can request an external browser.
func readerNavigation(e *mygo.NavigateEvent) (int, int, bool) {
	if !e.UserInitiated && (mailhtml.PreviewNavigation(e.URL, readerHTML) || e.URL == "about:srcdoc") {
		return 0, 0, false
	}
	e.PreventDefault()
	if !e.UserInitiated {
		return 0, 0, false
	}
	return readerLinkID(e.URL)
}

func readerLinkID(raw string) (int, int, bool) {
	ref, ok := strings.CutPrefix(raw, "https://mailvell-preview.invalid/link/")
	if !ok {
		return 0, 0, false
	}
	index, card, ok := strings.Cut(ref, "#")
	id, idErr := strconv.Atoi(card)
	n, indexErr := strconv.Atoi(index)
	return id, n, ok && idErr == nil && indexErr == nil && id > 0 && n >= 0 && strconv.Itoa(id) == card && strconv.Itoa(n) == index
}

// Link indices are local to a message. Resolve only current placeholders.
func (c *conversation) readerLink(raw string) string {
	id, n, ok := readerLinkID(raw)
	if !ok || n >= len(c.links[id]) {
		return ""
	}
	return c.links[id][n]
}

func (c *conversation) readerMenu(host *ui.Context, e *mygo.ContextMenuEvent) {
	var items []*mygo.MenuItem
	// Keep native commands so selection and focus stay in the clicked frame.
	native := func(id, label string) {
		if item := e.Menu.ItemByID(id); item != nil && !item.Disabled && !item.Hidden && item.Submenu == nil {
			item.Label = label
			items = append(items, item)
		}
	}
	if e.SelectionText != "" {
		native(mygo.ContextMenuCopy, "复制")
	}
	ref := e.LinkURL
	if url := c.readerLink(ref); url != "" {
		action := func(label string, run func(string)) {
			items = append(items, &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) {
				host.Post(func() {
					if c.readerLink(ref) == url {
						run(url)
					}
				})
			}})
		}
		action("打开链接", c.openURL)
		action("复制链接地址", func(url string) {
			host.WriteClipboardThen(url, func(err error) {
				if err != nil {
					host.AddToast(ui.Toast{Title: "写入剪贴板失败，请重试"})
				}
			})
		})
	}
	native(mygo.ContextMenuSelectAll, "全选")
	if len(items) == 0 {
		e.PreventDefault()
		return
	}
	e.Menu = mygo.NewMenu(items)
}

func browserOpener(host *ui.Context) func(string) {
	return func(raw string) {
		target, ok := mailhtml.WebURL(raw)
		if !ok {
			return
		}
		host.OpenURLThen(target, func(err error) {
			if err != nil {
				host.AddToast(ui.Toast{Title: "无法打开浏览器，请检查默认浏览器设置或右键复制链接地址"})
			}
		})
	}
}
