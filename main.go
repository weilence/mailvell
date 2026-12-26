package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

type key struct {
	Box, Folder   string
	Validity, UID uint32
}

type row struct {
	mc.Summary
	Key   key
	Depth int
}

type mailbox struct {
	Account mc.Account
	Folder  string
	Folders []mc.Folder
	Items   []mc.Summary
	More    bool
}

func (b mailbox) key(s mc.Summary) key { return key{b.Account.ID, b.Folder, s.Validity, uint32(s.UID)} }
func (b mailbox) find(k key) int {
	for j, s := range b.Items {
		if b.key(s) == k {
			return j
		}
	}
	return -1
}

// Put replies directly below their parent, keeping newest conversations first.
// Message IDs are untrusted and may be duplicated or cyclic.
func (b mailbox) rows(query string) []row {
	q := strings.ToLower(strings.TrimSpace(query))
	ids := map[string]int{}
	for j, s := range b.Items {
		if s.MessageID != "" {
			ids[s.MessageID] = j
		}
	}
	children := map[int][]int{}
	parents := map[int]int{}
	for j, s := range b.Items {
		if p, ok := ids[s.Parent]; ok && p != j {
			parents[j] = p
			children[p] = append(children[p], j)
		}
	}
	done := map[int]bool{}
	out := []row{}
	var visit func(int, int)
	visit = func(j, d int) {
		if done[j] {
			return
		}
		done[j] = true
		s := b.Items[j]
		if q == "" || strings.Contains(strings.ToLower(s.Subject+" "+s.From+" "+s.To+" "+s.Cc), q) {
			out = append(out, row{s, b.key(s), d})
		}
		for _, n := range children[j] {
			visit(n, min(4, d+1))
		}
	}
	for j := range b.Items {
		if done[j] {
			continue
		}
		p := j
		for n := 0; n < len(b.Items); n++ {
			v, ok := parents[p]
			if !ok {
				break
			}
			p = v
		}
		visit(p, 0)
	}
	return out
}

type app struct {
	store               mc.Store
	client              mc.Client
	config              *ui.Signal[*mc.Config]
	box                 *ui.Signal[*mailbox]
	chosen              *ui.Signal[key]
	message             *ui.Signal[*mc.Message]
	status, mode, query *ui.Signal[string]
	locked              *ui.Signal[bool]
	cancel              context.CancelFunc
	serial              int
	cache               map[[2]string]*mailbox
	editID              string
	pending             *ui.Signal[*copyJob]
}

type copyJob struct {
	next     *copyJob
	account  mc.Account
	identity mc.Identity
	raw      []byte
}

func newApp(st mc.Store, c mc.Config) *app {
	b := &mailbox{Folder: "INBOX"}
	if len(c.Accounts) > 0 {
		b.Account = c.Accounts[0]
	}
	return &app{
		store:   st,
		client:  mc.Client{Secrets: st.Secrets},
		config:  ui.NewSignal(&c),
		box:     ui.NewSignal(b),
		chosen:  ui.NewSignal(key{}),
		message: ui.NewSignal[*mc.Message](nil),
		status:  ui.NewSignal("就绪"),
		mode:    ui.NewSignal(""),
		query:   ui.NewSignal(""),
		locked:  ui.NewSignal(false),
		cache:   map[[2]string]*mailbox{},
		pending: ui.NewSignal[*copyJob](nil),
	}
}

func (a *app) stop() {
	a.serial++
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}

// Browse requests supersede one another. Mutations hold the UI lock until
// their completion so navigation cannot hide a delivery or move result.
func (a *app) run(label string, lock bool, work func(context.Context) (func(), error)) {
	if a.locked.Peek() {
		return
	}
	a.stop()
	id := a.serial
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	a.cancel = cancel
	a.status.Set(label + "…")
	a.locked.Set(lock)
	c := ui.Current()
	go func() {
		defer cancel()
		apply, err := work(ctx)
		c.Post(func() {
			if id != a.serial {
				return
			}
			a.cancel = nil
			a.locked.Set(false)
			if err != nil {
				a.status.Set(label + "失败 · " + err.Error())
				return
			}
			a.status.Set(label + "完成")
			if apply != nil {
				apply()
			}
		})
	}()
}

func (a *app) open(ac mc.Account, folder string) {
	if a.locked.Peek() {
		return
	}
	b := &mailbox{Account: ac, Folder: folder}
	if old := a.box.Peek(); old.Account.ID == ac.ID {
		b.Folders = old.Folders
	}
	if cached := a.cache[[2]string{ac.ID, folder}]; cached != nil {
		b = cached
	}
	a.chosen.Set(key{})
	a.message.Set(nil)
	a.query.Set("")
	a.box.Set(b)
	a.sync(false)
}

func (a *app) publish(b *mailbox) {
	if len(a.cache) >= 12 {
		clear(a.cache)
	}
	a.cache[[2]string{b.Account.ID, b.Folder}] = b
	a.box.Set(b)
	if b.find(a.chosen.Peek()) < 0 {
		a.chosen.Set(key{})
		a.message.Set(nil)
	}
}

func (a *app) sync(more bool) {
	b := *a.box.Peek()
	if b.Account.ID == "" {
		return
	}
	a.run("同步", false, func(ctx context.Context) (func(), error) {
		var err error
		if !more {
			b.Folders, err = a.client.Folders(ctx, b.Account)
			if err != nil {
				return nil, err
			}
			b.Items = nil
		}
		items, err := a.client.List(ctx, b.Account, b.Folder, uint32(len(b.Items)), 100)
		if err != nil {
			return nil, err
		}
		if len(b.Items) > 0 && len(items) > 0 && items[0].Validity != b.Items[0].Validity {
			return nil, fmt.Errorf("文件夹已变更，请刷新")
		}
		b.More = len(items) == 100
		b.Items = append([]mc.Summary(nil), b.Items...)
		for _, s := range items {
			if b.find(b.key(s)) < 0 {
				b.Items = append(b.Items, s)
			}
		}
		return func() { a.publish(&b) }, nil
	})
}

func (a *app) read(k key) {
	if a.locked.Peek() {
		return
	}
	a.message.Set(nil)
	b := *a.box.Peek()
	j := b.find(k)
	if j < 0 {
		return
	}
	a.run("读取邮件", false, func(ctx context.Context) (func(), error) {
		m, err := a.client.Read(ctx, b.Account, b.Folder, b.Items[j])
		return func() {
			b.Items = append([]mc.Summary(nil), b.Items...)
			b.Items[j] = m.Summary
			a.publish(&b)
			a.message.Set(&m)
		}, err
	})
}

func (a *app) change(dest, role string) {
	b := *a.box.Peek()
	original := a.chosen.Peek()
	j := b.find(original)
	if j < 0 {
		return
	}
	if role != "" {
		dest = mc.Special(b.Folders, role)
		if dest == "" {
			a.status.Set("未识别目标文件夹，请手动选择移动位置")
			return
		}
	}
	a.run("更新邮件", true, func(ctx context.Context) (func(), error) {
		err := a.client.Change(ctx, b.Account, b.Folder, b.Items[j], dest)
		return func() {
			b.Items = append([]mc.Summary(nil), b.Items...)
			if dest != "" {
				delete(a.cache, [2]string{b.Account.ID, dest})
				b.Items = append(b.Items[:j], b.Items[j+1:]...)
			} else {
				b.Items[j].Seen = !b.Items[j].Seen
			}
			a.publish(&b)
			if k := a.chosen.Peek(); k.UID != 0 && k != original {
				a.read(k)
			}
		}, err
	})
}

func (a *app) start() {
	a.view()
	a.sync(false)
	c := ui.Current()
	var tick func()
	var cancel func()
	tick = func() {
		b := a.box.Peek()
		// Do not replace older pages or interrupt a read, draft or retry.
		if a.cancel == nil && a.mode.Peek() == "" && a.query.Peek() == "" && len(b.Items) <= 100 && a.pending.Peek() == nil && a.chosen.Peek().UID == 0 {
			a.sync(false)
		}
		cancel = c.After(3*time.Minute, tick)
	}
	cancel = c.After(3*time.Minute, tick)
	ui.OnCleanup(func() { cancel() })
}

func main() {
	st, err := mc.DefaultStore()
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := st.Load()
	if err != nil {
		log.Fatal(err)
	}
	a := newApp(st, cfg)
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: "Mailvell", Width: 1280, Height: 820, MinWidth: 1080, MinHeight: 700, StateKey: "mail", Content: ui.View(a.start)})
	})
	if err = mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
