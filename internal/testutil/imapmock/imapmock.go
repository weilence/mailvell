// Package imapmock provides a small in-process IMAP server for synthetic
// protocol and client tests. It is not used by the application.
package imapmock

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	netmail "net/mail"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Options struct {
	ListAttributes map[string]string
	// ListDelimiters overrides the default slash for individual mailboxes. Empty means NIL.
	ListDelimiters        map[string]string
	TLSConfig             *tls.Config
	Caps                  []string
	NoModSeq              bool
	OmitModSeq            bool
	OmitEnvelopeInReplyTo bool
}

type Message struct {
	GmailID, GmailThread, GmailLabels         string
	UID                                       uint32
	Flags                                     []string
	Subject                                   string
	From                                      string
	To                                        string
	Cc                                        string
	ReplyTo                                   string
	MessageID                                 string
	InReplyTo                                 string
	References                                string
	Sender, ListID, ListPost, ListUnsubscribe string
	EnvelopeFrom                              string
	Date                                      time.Time
	Raw                                       []byte
	ModSeq                                    uint64
}

type mailbox struct {
	name       string
	validity   uint32
	nextUID    uint32
	highestMod uint64
	messages   []*Message
}

func (m *mailbox) nextModSeqLocked() uint64 {
	m.highestMod++
	return m.highestMod
}

func (m *mailbox) sortLocked() {
	sort.SliceStable(m.messages, func(i, j int) bool { return m.messages[i].UID < m.messages[j].UID })
}

type clientConn struct {
	conn     net.Conn
	writeMu  sync.Mutex
	selected string
	idling   bool
	closed   bool
}

func (c *clientConn) writeLine(line string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err := c.conn.Write([]byte(line))
	return err
}

func (c *clientConn) writeRaw(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err := c.conn.Write(data)
	return err
}

type Server struct {
	mu        sync.Mutex
	ln        net.Listener
	opts      Options
	mailboxes map[string]*mailbox
	commands  []string
	conns     map[*clientConn]struct{}
	available bool
	hook      func(rest string) error
	failures  map[string]int
	nextValid uint32
	accepted  int
	closed    bool
	wg        sync.WaitGroup
}

func Start(opts Options) (*Server, error) {
	if opts.TLSConfig == nil {
		return nil, errors.New("imapmock: TLSConfig is required")
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", opts.TLSConfig)
	if err != nil {
		return nil, err
	}
	caps := append([]string(nil), opts.Caps...)
	if len(caps) == 0 {
		caps = []string{"IMAP4rev1"}
	}
	hasRev1 := false
	for _, c := range caps {
		if strings.EqualFold(c, "IMAP4rev1") || strings.EqualFold(c, "IMAP4rev2") {
			hasRev1 = true
		}
	}
	if !hasRev1 {
		caps = append([]string{"IMAP4rev1"}, caps...)
	}
	opts.Caps = caps
	s := &Server{
		ln: ln, opts: opts, mailboxes: make(map[string]*mailbox),
		conns: make(map[*clientConn]struct{}), available: true,
		failures: make(map[string]int), nextValid: 100,
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.accept()
	}()
	return s, nil
}

func (s *Server) Addr() string { return s.ln.Addr().String() }

// Accepted reports how many TCP connections the listener has accepted,
// including connections rejected while the server was unavailable.
func (s *Server) Accepted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted
}

func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	conns := make([]*clientConn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	s.ln.Close()
	for _, c := range conns {
		c.conn.Close()
	}
	s.wg.Wait()
}

func (s *Server) SetAvailable(available bool) {
	s.mu.Lock()
	s.available = available
	var conns []*clientConn
	if !available {
		for c := range s.conns {
			conns = append(conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.conn.Close()
	}
}

func (s *Server) SetHook(hook func(rest string) error) {
	s.mu.Lock()
	s.hook = hook
	s.mu.Unlock()
}

func (s *Server) FailNext(prefix string, count int) {
	s.mu.Lock()
	s.failures[strings.ToUpper(prefix)] += count
	s.mu.Unlock()
}

func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

func (s *Server) ResetCommands() {
	s.mu.Lock()
	s.commands = nil
	s.mu.Unlock()
}

func (s *Server) CommandCount(prefix string) int {
	prefix = strings.ToUpper(prefix)
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.commands {
		if strings.HasPrefix(strings.ToUpper(c), prefix) {
			n++
		}
	}
	return n
}

func (s *Server) CreateFolder(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mailboxes[name] != nil {
		return
	}
	s.nextValid++
	s.mailboxes[name] = &mailbox{name: name, validity: s.nextValid, nextUID: 1}
}

func (s *Server) Append(folder string, msg Message) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mailboxes[folder]
	if m == nil {
		s.nextValid++
		m = &mailbox{name: folder, validity: s.nextValid, nextUID: 1}
		s.mailboxes[folder] = m
	}
	msg.UID = m.nextUID
	m.nextUID++
	msg.ModSeq = m.nextModSeqLocked()
	if len(msg.Flags) == 0 {
		msg.Flags = nil
	} else {
		msg.Flags = append([]string(nil), msg.Flags...)
	}
	m.messages = append(m.messages, &msg)
	m.sortLocked()
	return msg.UID
}

func (s *Server) SetSeen(folder string, uid uint32, seen bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mailboxes[folder]
	if m == nil {
		return false
	}
	for _, msg := range m.messages {
		if msg.UID != uid {
			continue
		}
		changed := false
		has := false
		for _, f := range msg.Flags {
			if strings.EqualFold(f, `\Seen`) {
				has = true
				break
			}
		}
		if seen && !has {
			msg.Flags = append(msg.Flags, `\Seen`)
			changed = true
		} else if !seen && has {
			var flags []string
			for _, f := range msg.Flags {
				if !strings.EqualFold(f, `\Seen`) {
					flags = append(flags, f)
				}
			}
			msg.Flags = flags
			changed = true
		}
		if changed {
			msg.ModSeq = m.nextModSeqLocked()
		}
		return changed
	}
	return false
}

func (s *Server) Expunge(folder string, uid uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mailboxes[folder]
	if m == nil {
		return false
	}
	for i, msg := range m.messages {
		if msg.UID == uid {
			m.messages = append(m.messages[:i], m.messages[i+1:]...)
			m.nextModSeqLocked()
			return true
		}
	}
	return false
}

func (s *Server) SetValidity(folder string, validity uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.mailboxes[folder]; m != nil {
		m.validity = validity
		m.nextModSeqLocked()
	}
}

func (s *Server) Update(folder string, uid uint32, fn func(*Message)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mailboxes[folder]
	if m == nil {
		return false
	}
	for _, msg := range m.messages {
		if msg.UID == uid {
			fn(msg)
			msg.ModSeq = m.nextModSeqLocked()
			return true
		}
	}
	return false
}

func (s *Server) Messages(folder string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mailboxes[folder]
	if m == nil {
		return nil
	}
	out := make([]Message, 0, len(m.messages))
	for _, msg := range m.messages {
		cp := *msg
		cp.Flags = append([]string(nil), msg.Flags...)
		out = append(out, cp)
	}
	return out
}

func (s *Server) Missing(folder string, uid uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mailboxes[folder]
	if m == nil {
		return true
	}
	for _, msg := range m.messages {
		if msg.UID == uid {
			return false
		}
	}
	return true
}

func (s *Server) IdleCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for c := range s.conns {
		if c.idling {
			n++
		}
	}
	return n
}

// PushExists sends an unsolicited EXISTS to IDLE sessions on folder. It does
// not mutate the mailbox; callers Append first and then push the new count.
func (s *Server) PushExists(folder string) {
	s.mu.Lock()
	m := s.mailboxes[folder]
	count := 0
	if m != nil {
		count = len(m.messages)
	}
	var targets []*clientConn
	for c := range s.conns {
		if c.idling && c.selected == folder {
			targets = append(targets, c)
		}
	}
	s.mu.Unlock()
	for _, c := range targets {
		_ = c.writeLine(fmt.Sprintf("* %d EXISTS\r\n", count))
	}
}

func (s *Server) PushExpunge(folder string, seq uint32) {
	s.mu.Lock()
	var targets []*clientConn
	for c := range s.conns {
		if c.idling && c.selected == folder {
			targets = append(targets, c)
		}
	}
	s.mu.Unlock()
	for _, c := range targets {
		_ = c.writeLine(fmt.Sprintf("* %d EXPUNGE\r\n", seq))
	}
}

func (s *Server) accept() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.accepted++
		available := s.available
		closed := s.closed
		s.mu.Unlock()
		if closed {
			conn.Close()
			return
		}
		if !available {
			_, _ = conn.Write([]byte("* BYE server unavailable\r\n"))
			conn.Close()
			continue
		}
		cc := &clientConn{conn: conn}
		s.mu.Lock()
		s.conns[cc] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.serve(cc)
		}()
	}
}

func (s *Server) capabilityLineLocked() string {
	return "* OK [CAPABILITY " + strings.Join(s.opts.Caps, " ") + "] mock ready\r\n"
}

func (s *Server) hasCapLocked(cap string) bool {
	for _, c := range s.opts.Caps {
		if strings.EqualFold(c, cap) {
			return true
		}
	}
	return false
}

func (s *Server) serve(c *clientConn) {
	defer func() {
		c.conn.Close()
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	s.mu.Lock()
	greeting := s.capabilityLineLocked()
	s.mu.Unlock()
	if err := c.writeLine(greeting); err != nil {
		return
	}
	r := bufio.NewReader(c.conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		space := strings.IndexByte(line, ' ')
		if space <= 0 {
			continue
		}
		tag, rest := line[:space], line[space+1:]
		if err := s.handle(c, r, tag, rest); err != nil {
			return
		}
	}
}

func (s *Server) logCommand(rest string) {
	upper := strings.ToUpper(rest)
	if strings.HasPrefix(upper, "LOGIN") {
		rest = "LOGIN"
	}
	s.mu.Lock()
	s.commands = append(s.commands, rest)
	s.mu.Unlock()
}

func (s *Server) checkFailureAndHook(rest string) error {
	upper := strings.ToUpper(rest)
	s.mu.Lock()
	hook := s.hook
	var matched string
	for prefix, n := range s.failures {
		if n > 0 && strings.HasPrefix(upper, prefix) {
			matched = prefix
			s.failures[prefix] = n - 1
			break
		}
	}
	s.mu.Unlock()
	if matched != "" {
		return errors.New("injected command failure")
	}
	if hook != nil {
		return hook(rest)
	}
	return nil
}

func (s *Server) handle(c *clientConn, r *bufio.Reader, tag, rest string) error {
	s.logCommand(rest)
	upper := strings.ToUpper(rest)
	if err := s.checkFailureAndHook(rest); err != nil {
		return c.writeLine(tag + " NO " + err.Error() + "\r\n")
	}
	switch {
	case upper == "CAPABILITY":
		s.mu.Lock()
		line := "* CAPABILITY " + strings.Join(s.opts.Caps, " ") + "\r\n"
		s.mu.Unlock()
		_ = c.writeLine(line)
		return c.writeLine(tag + " OK CAPABILITY completed\r\n")
	case strings.HasPrefix(upper, "LOGIN"):
		return c.writeLine(tag + " OK LOGIN completed\r\n")
	case upper == "NOOP":
		return c.writeLine(tag + " OK NOOP completed\r\n")
	case strings.HasPrefix(upper, "LOGOUT"):
		_ = c.writeLine("* BYE mock logging out\r\n")
		return c.writeLine(tag + " OK LOGOUT completed\r\n")
	case strings.HasPrefix(upper, "LIST ") || strings.HasPrefix(upper, "LSUB "):
		return s.handleList(c, tag, rest)
	case strings.HasPrefix(upper, "STATUS "):
		return s.handleStatus(c, tag, rest)
	case strings.HasPrefix(upper, "EXAMINE ") || strings.HasPrefix(upper, "SELECT "):
		return s.handleSelect(c, tag, rest, strings.HasPrefix(upper, "EXAMINE "))
	case strings.HasPrefix(upper, "UID FETCH "):
		return s.handleFetch(c, tag, rest[len("UID FETCH "):], true)
	case strings.HasPrefix(upper, "FETCH "):
		return s.handleFetch(c, tag, rest[len("FETCH "):], false)
	case strings.HasPrefix(upper, "UID SEARCH "):
		return s.handleSearch(c, tag, rest[len("UID SEARCH "):])
	case strings.HasPrefix(upper, "UID STORE "):
		return s.handleStore(c, tag, rest[len("UID STORE "):], true)
	case strings.HasPrefix(upper, "STORE "):
		return s.handleStore(c, tag, rest[len("STORE "):], false)
	case upper == "IDLE":
		return s.handleIdle(c, r, tag)
	case upper == "UNSELECT":
		s.mu.Lock()
		c.selected = ""
		s.mu.Unlock()
		return c.writeLine(tag + " OK UNSELECT completed\r\n")
	default:
		return c.writeLine(tag + " BAD unsupported mock command\r\n")
	}
}

func unseenCount(msg *Message) uint32 {
	for _, flag := range msg.Flags {
		if strings.EqualFold(flag, `\Seen`) {
			return 0
		}
	}
	return 1
}

func (s *Server) statusLineLocked(name string, m *mailbox, includeModSeq bool) string {
	var unseen uint32
	for _, msg := range m.messages {
		unseen += unseenCount(msg)
	}
	line := fmt.Sprintf("* STATUS %s (MESSAGES %d UIDNEXT %d UIDVALIDITY %d UNSEEN %d",
		quote(name), len(m.messages), m.nextUID, m.validity, unseen)
	if includeModSeq && !s.opts.NoModSeq && !s.opts.OmitModSeq {
		line += fmt.Sprintf(" HIGHESTMODSEQ %d", m.highestMod)
	}
	return line + ")\r\n"
}

func (s *Server) handleStatus(c *clientConn, tag, rest string) error {
	args := rest[len("STATUS "):]
	name := parseMailbox(args)
	upper := strings.ToUpper(args)
	s.mu.Lock()
	m := s.mailboxes[name]
	if m == nil {
		s.mu.Unlock()
		return c.writeLine(tag + " NO [NONEXISTENT] no such mailbox\r\n")
	}
	line := s.statusLineLocked(name, m, strings.Contains(upper, "HIGHESTMODSEQ"))
	s.mu.Unlock()
	if err := c.writeLine(line); err != nil {
		return err
	}
	return c.writeLine(tag + " OK STATUS completed\r\n")
}

func (s *Server) handleList(c *clientConn, tag, rest string) error {
	upper := strings.ToUpper(rest)
	returnStatus := strings.Contains(upper, "RETURN") && strings.Contains(upper, "STATUS")
	includeModSeq := returnStatus && strings.Contains(upper, "HIGHESTMODSEQ")
	s.mu.Lock()
	names := make([]string, 0, len(s.mailboxes))
	for name := range s.mailboxes {
		names = append(names, name)
	}
	sort.Strings(names)
	lines := make([]string, 0, len(names))
	for _, name := range names {
		delimiter := quote("/")
		if sep, ok := s.opts.ListDelimiters[name]; ok {
			delimiter = "NIL"
			if sep != "" {
				delimiter = quote(sep)
			}
		}
		lines = append(lines, "* LIST ("+s.opts.ListAttributes[name]+") "+delimiter+" "+quote(name)+"\r\n")
		if returnStatus {
			lines = append(lines, s.statusLineLocked(name, s.mailboxes[name], includeModSeq))
		}
	}
	s.mu.Unlock()
	for _, line := range lines {
		if err := c.writeLine(line); err != nil {
			return err
		}
	}
	return c.writeLine(tag + " OK LIST completed\r\n")
}

func parseMailbox(rest string) string {
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, `"`) {
		if end := strings.Index(rest[1:], `"`); end >= 0 {
			return rest[1 : end+1]
		}
	}
	if sp := strings.IndexByte(rest, ' '); sp >= 0 {
		return rest[:sp]
	}
	return rest
}

func (s *Server) handleSelect(c *clientConn, tag, rest string, readOnly bool) error {
	command := "SELECT "
	if readOnly {
		command = "EXAMINE "
	}
	args := rest[len(command):]
	name := parseMailbox(args)
	argsUpper := strings.ToUpper(args)
	condStore := strings.Contains(argsUpper, "CONDSTORE")
	s.mu.Lock()
	m := s.mailboxes[name]
	if m == nil {
		s.mu.Unlock()
		return c.writeLine(tag + " NO [NONEXISTENT] no such mailbox\r\n")
	}
	count := len(m.messages)
	validity, uidNext, highest := m.validity, m.nextUID, m.highestMod
	noModSeq := s.opts.NoModSeq
	omitModSeq := s.opts.OmitModSeq
	hasCondStore := s.hasCapLocked("CONDSTORE") || s.hasCapLocked("QRESYNC")
	c.selected = name
	c.idling = false
	s.mu.Unlock()
	_ = c.writeLine(fmt.Sprintf("* %d EXISTS\r\n", count))
	_ = c.writeLine("* FLAGS (\\Seen \\Answered \\Flagged \\Deleted \\Draft)\r\n")
	_ = c.writeLine("* OK [PERMANENTFLAGS (\\Seen \\Answered \\Flagged \\Deleted \\Draft \\*)] flags\r\n")
	_ = c.writeLine(fmt.Sprintf("* OK [UIDVALIDITY %d] validity\r\n", validity))
	_ = c.writeLine(fmt.Sprintf("* OK [UIDNEXT %d] next\r\n", uidNext))
	if !noModSeq && !omitModSeq && (hasCondStore || condStore) {
		_ = c.writeLine(fmt.Sprintf("* OK [HIGHESTMODSEQ %d] highest\r\n", highest))
	} else if noModSeq {
		_ = c.writeLine("* OK [NOMODSEQ] no modification sequence\r\n")
	}
	if readOnly {
		return c.writeLine(tag + " OK [READ-ONLY] EXAMINE completed\r\n")
	}
	return c.writeLine(tag + " OK [READ-WRITE] SELECT completed\r\n")
}

type rangeSpec struct {
	start, end uint32
	star       bool
}

func parseSet(spec string, max uint32) []rangeSpec {
	var out []rangeSpec
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		a, b, has := strings.Cut(part, ":")
		var r rangeSpec
		if a == "*" {
			r.start, r.star = max, true
		} else if v, err := strconv.ParseUint(a, 10, 32); err == nil {
			r.start = uint32(v)
		}
		if has {
			if b == "*" {
				r.end, r.star = max, true
			} else if v, err := strconv.ParseUint(b, 10, 32); err == nil {
				r.end = uint32(v)
			}
		} else {
			r.end = r.start
		}
		if r.end < r.start && !has {
			r.end = r.start
		}
		out = append(out, r)
	}
	return out
}

func inSet(ranges []rangeSpec, n, max uint32) bool {
	for _, r := range ranges {
		start, end := r.start, r.end
		if start == 0 {
			start = max
		}
		if end == 0 {
			end = max
		}
		if start > end {
			start, end = end, start
		}
		if n >= start && n <= end {
			return true
		}
	}
	return false
}

func firstSetToken(s string) (string, string) {
	s = strings.TrimSpace(s)
	if sp := strings.IndexAny(s, " \t"); sp >= 0 {
		return s[:sp], strings.TrimSpace(s[sp+1:])
	}
	return s, ""
}

func containsWords(upper, words string) bool {
	for _, word := range strings.Fields(words) {
		if strings.Contains(upper, word) {
			return true
		}
	}
	return false
}

func parseChangedSince(upper string) uint64 {
	idx := strings.Index(upper, "CHANGEDSINCE ")
	if idx < 0 {
		return 0
	}
	rest := upper[idx+len("CHANGEDSINCE "):]
	token, _ := firstSetToken(rest)
	token = strings.Trim(token, "()")
	v, _ := strconv.ParseUint(token, 10, 64)
	return v
}

func (s *Server) handleFetch(c *clientConn, tag, args string, uid bool) error {
	setSpec, remainder := firstSetToken(args)
	upper := strings.ToUpper(remainder)
	changedSince := parseChangedSince(upper)
	s.mu.Lock()
	m := s.mailboxes[c.selected]
	if m == nil {
		s.mu.Unlock()
		return c.writeLine(tag + " NO no mailbox selected\r\n")
	}
	maxUID := uint32(0)
	if len(m.messages) > 0 {
		maxUID = m.messages[len(m.messages)-1].UID
	}
	maxSeq := uint32(len(m.messages))
	ranges := parseSet(setSpec, maxUID)
	var selected []struct {
		seq uint32
		msg Message
	}
	for i, msg := range m.messages {
		n := msg.UID
		max := maxUID
		if !uid {
			n = uint32(i + 1)
			max = maxSeq
		}
		if !inSet(ranges, n, max) {
			continue
		}
		if changedSince > 0 && (msg.ModSeq == 0 || msg.ModSeq <= changedSince) {
			continue
		}
		cp := *msg
		cp.Flags = append([]string(nil), msg.Flags...)
		cp.Raw = append([]byte(nil), msg.Raw...)
		selected = append(selected, struct {
			seq uint32
			msg Message
		}{uint32(i + 1), cp})
	}
	noModSeq := s.opts.NoModSeq
	s.mu.Unlock()

	wantUID := containsWords(upper, "UID")
	wantFlags := containsWords(upper, "FLAGS")
	wantModSeq := containsWords(upper, "MODSEQ") && !noModSeq
	wantDate := containsWords(upper, "INTERNALDATE")
	wantSize := strings.Contains(upper, "RFC822.SIZE")
	wantEnvelope := containsWords(upper, "ENVELOPE")
	wantThreadHeaders := strings.Contains(upper, "HEADER.FIELDS") && strings.Contains(upper, "REFERENCES")
	wantBody := strings.Contains(upper, "BODY.PEEK[]") || strings.Contains(upper, "BODY[]")
	partialSize := int64(-1)
	if wantBody {
		if idx := strings.Index(upper, "[]<0."); idx >= 0 {
			rest := upper[idx+len("[]<0."):]
			if end := strings.IndexByte(rest, '>'); end >= 0 {
				if n, err := strconv.ParseInt(rest[:end], 10, 64); err == nil {
					partialSize = n
				}
			}
		}
	}
	for _, item := range selected {
		fields := []string{}
		if strings.Contains(upper, "X-GM-MSGID") && item.msg.GmailID != "" {
			fields = append(fields, "X-GM-MSGID "+item.msg.GmailID, "X-GM-THRID "+item.msg.GmailThread, "X-GM-LABELS ("+item.msg.GmailLabels+")")
		}
		if uid || wantUID {
			fields = append(fields, fmt.Sprintf("UID %d", item.msg.UID))
		}
		if wantFlags {
			flags := ""
			if len(item.msg.Flags) > 0 {
				flags = " " + strings.Join(item.msg.Flags, " ")
			}
			fields = append(fields, "FLAGS ("+strings.TrimLeft(flags, " ")+")")
		}
		if wantModSeq {
			fields = append(fields, fmt.Sprintf("MODSEQ (%d)", item.msg.ModSeq))
		}
		if wantDate {
			d := item.msg.Date
			if d.IsZero() {
				d = time.Unix(1700000000, 0).UTC()
			}
			fields = append(fields, `INTERNALDATE "`+d.Format("02-Jan-2006 15:04:05 -0700")+`"`)
		}
		if wantSize {
			fields = append(fields, fmt.Sprintf("RFC822.SIZE %d", len(item.msg.Raw)))
		}
		if wantEnvelope {
			msg := item.msg
			if msg.EnvelopeFrom != "" {
				msg.From = msg.EnvelopeFrom
			}
			if s.opts.OmitEnvelopeInReplyTo {
				msg.InReplyTo = ""
			}
			fields = append(fields, "ENVELOPE "+envelope(msg))
		}
		prefix := fmt.Sprintf("* %d FETCH (", item.seq)
		var b strings.Builder
		b.WriteString(prefix)
		if wantBody {
			raw := item.msg.Raw
			section := "BODY[]"
			if partialSize >= 0 {
				if int64(len(raw)) > partialSize {
					raw = raw[:partialSize]
				}
				section = "BODY[]<0>"
			}
			if len(fields) > 0 {
				b.WriteString(strings.Join(fields, " "))
				b.WriteByte(' ')
			}
			b.WriteString(section)
			b.WriteString(fmt.Sprintf(" {%d}\r\n", len(raw)))
			b.Write(raw)
			b.WriteString(")\r\n")
		} else if wantThreadHeaders {
			if len(fields) > 0 {
				b.WriteString(strings.Join(fields, " "))
				b.WriteByte(' ')
			}
			var hdr strings.Builder
			// Mirror the requested field list in the FETCH response.
			i := strings.Index(upper, "HEADER.FIELDS (") + len("HEADER.FIELDS (")
			end := i + strings.Index(upper[i:], ")")
			names := strings.Fields(upper[i:end])
			values := map[string]string{
				"MESSAGE-ID": item.msg.MessageID, "IN-REPLY-TO": item.msg.InReplyTo, "REFERENCES": item.msg.References,
				"FROM": item.msg.From, "TO": item.msg.To, "CC": item.msg.Cc, "REPLY-TO": item.msg.ReplyTo,
				"SUBJECT": item.msg.Subject, "SENDER": item.msg.Sender, "LIST-ID": item.msg.ListID,
				"LIST-POST": item.msg.ListPost, "LIST-UNSUBSCRIBE": item.msg.ListUnsubscribe,
			}
			for j, name := range names {
				names[j] = strings.Trim(name, `"`)
				if value := values[names[j]]; value != "" {
					fmt.Fprintf(&hdr, "%s: %s\r\n", names[j], value)
				}
			}
			hdr.WriteString("\r\n")
			raw := hdr.String()
			fmt.Fprintf(&b, "BODY[HEADER.FIELDS (%s)] {%d}\r\n%s)\r\n", strings.Join(names, " "), len(raw), raw)
		} else {
			b.WriteString(strings.Join(fields, " "))
			b.WriteString(")\r\n")
		}
		if err := c.writeRaw([]byte(b.String())); err != nil {
			return err
		}
	}
	return c.writeLine(tag + " OK FETCH completed\r\n")
}

func (s *Server) handleSearch(c *clientConn, tag, args string) error {
	upper := strings.ToUpper(args)
	var uids []uint32
	s.mu.Lock()
	m := s.mailboxes[c.selected]
	if m != nil {
		maxUID := uint32(0)
		if len(m.messages) > 0 {
			maxUID = m.messages[len(m.messages)-1].UID
		}
		ranges := []rangeSpec{{start: 1, end: maxUID}}
		if idx := strings.Index(upper, "UID "); idx >= 0 {
			rest := args[idx+len("UID "):]
			token, _ := firstSetToken(rest)
			ranges = parseSet(token, maxUID)
		}
		for _, msg := range m.messages {
			if strings.HasPrefix(upper, "X-GM-MSGID ") && msg.GmailID != strings.TrimPrefix(upper, "X-GM-MSGID ") {
				continue
			}
			if strings.HasPrefix(upper, "X-GM-LABELS ") {
				arg := strings.TrimSpace(args[len("X-GM-LABELS "):])
				if label, err := strconv.Unquote(arg); err == nil {
					arg = label
				}
				if !strings.Contains(" "+msg.GmailLabels+" ", " "+arg+" ") {
					continue
				}
			}
			if inSet(ranges, msg.UID, maxUID) {
				uids = append(uids, msg.UID)
			}
		}
	}
	s.mu.Unlock()
	line := "* SEARCH"
	for _, uid := range uids {
		line += fmt.Sprintf(" %d", uid)
	}
	if err := c.writeLine(line + "\r\n"); err != nil {
		return err
	}
	return c.writeLine(tag + " OK SEARCH completed\r\n")
}

func (s *Server) handleStore(c *clientConn, tag, args string, uid bool) error {
	setSpec, remainder := firstSetToken(args)
	upper := strings.ToUpper(remainder)
	add, remove, silent := strings.Contains(upper, "+FLAGS"), strings.Contains(upper, "-FLAGS"), strings.Contains(upper, ".SILENT")
	start := strings.IndexByte(remainder, '(')
	end := strings.LastIndexByte(remainder, ')')
	var flags []string
	if start >= 0 && end > start {
		flags = strings.Fields(remainder[start+1 : end])
	}
	s.mu.Lock()
	m := s.mailboxes[c.selected]
	if m == nil {
		s.mu.Unlock()
		return c.writeLine(tag + " NO no mailbox selected\r\n")
	}
	maxUID := uint32(0)
	if len(m.messages) > 0 {
		maxUID = m.messages[len(m.messages)-1].UID
	}
	maxSeq := uint32(len(m.messages))
	ranges := parseSet(setSpec, maxUID)
	var changed []struct {
		seq   uint32
		flags []string
	}
	for i, msg := range m.messages {
		n, max := msg.UID, maxUID
		if !uid {
			n, max = uint32(i+1), maxSeq
		}
		if !inSet(ranges, n, max) {
			continue
		}
		before := map[string]bool{}
		for _, f := range msg.Flags {
			before[strings.ToLower(f)] = true
		}
		changedFlags := false
		if add {
			for _, f := range flags {
				if !before[strings.ToLower(f)] {
					msg.Flags = append(msg.Flags, f)
					changedFlags = true
				}
			}
		} else if remove {
			var kept []string
			for _, f := range msg.Flags {
				drop := false
				for _, want := range flags {
					if strings.EqualFold(f, want) {
						drop = true
					}
				}
				if drop {
					changedFlags = true
				} else {
					kept = append(kept, f)
				}
			}
			msg.Flags = kept
		} else {
			msg.Flags = append([]string(nil), flags...)
			changedFlags = true
		}
		if changedFlags {
			msg.ModSeq = m.nextModSeqLocked()
			if !silent {
				changed = append(changed, struct {
					seq   uint32
					flags []string
				}{uint32(i + 1), append([]string(nil), msg.Flags...)})
			}
		}
	}
	s.mu.Unlock()
	for _, ch := range changed {
		_ = c.writeLine(fmt.Sprintf("* %d FETCH (FLAGS (%s))\r\n", ch.seq, strings.Join(ch.flags, " ")))
	}
	return c.writeLine(tag + " OK STORE completed\r\n")
}

func (s *Server) handleIdle(c *clientConn, r *bufio.Reader, tag string) error {
	s.mu.Lock()
	if c.selected == "" {
		s.mu.Unlock()
		return c.writeLine(tag + " NO no mailbox selected\r\n")
	}
	s.mu.Unlock()
	if err := c.writeLine("+ idling\r\n"); err != nil {
		return err
	}
	s.mu.Lock()
	c.idling = true
	s.mu.Unlock()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.TrimSpace(line) == "DONE" {
			break
		}
	}
	s.mu.Lock()
	c.idling = false
	s.mu.Unlock()
	return c.writeLine(tag + " OK IDLE terminated\r\n")
}

func quote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func nstring(s string) string {
	if s == "" {
		return "NIL"
	}
	return quote(s)
}

func addressList(s string) string {
	if strings.TrimSpace(s) == "" {
		return "NIL"
	}
	parsed, err := netmail.ParseAddressList(s)
	if err != nil {
		return "NIL"
	}
	var b strings.Builder
	b.WriteByte('(')
	for _, a := range parsed {
		local, host, _ := strings.Cut(a.Address, "@")
		b.WriteString("(")
		b.WriteString(nstring(a.Name))
		b.WriteString(" NIL ")
		b.WriteString(quote(local))
		b.WriteByte(' ')
		b.WriteString(quote(host))
		b.WriteByte(')')
	}
	b.WriteByte(')')
	return b.String()
}

func envelope(m Message) string {
	date := ""
	if !m.Date.IsZero() {
		date = m.Date.Format("Mon, 02 Jan 2006 15:04:05 -0700")
	}
	from := addressList(m.From)
	reply := addressList(m.ReplyTo)
	if reply == "NIL" {
		reply = from
	}
	return "(" + nstring(date) + " " + nstring(m.Subject) + " " + from + " " + from + " " + reply + " " +
		addressList(m.To) + " " + addressList(m.Cc) + " NIL " + nstring(m.InReplyTo) + " " + nstring(m.MessageID) + ")"
}
