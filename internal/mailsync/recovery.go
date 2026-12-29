package mailsync

import (
	"net"
	"time"
)

const recoveryInterval = 5 * time.Second

// Use wall time: the monotonic clock can pause during system sleep.
type recoveryState struct {
	at     time.Time
	online bool
}

func (s *recoveryState) observe(now time.Time, online bool) bool {
	now = now.UTC()
	recovered := !s.at.IsZero() && (now.Sub(s.at) > 2*recoveryInterval || online && !s.online)
	s.at, s.online = now, online
	return recovered
}

func interfaceOnline() (bool, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false, err
	}
	for _, addr := range addrs {
		if ip, ok := addr.(*net.IPNet); ok && ip.IP.IsGlobalUnicast() {
			return true, nil
		}
	}
	return false, nil
}

func (c *Coordinator) monitorRecovery() {
	var state recoveryState
	tick := time.NewTicker(recoveryInterval)
	defer tick.Stop()
	for {
		if online, err := networkOnline(); err == nil && state.observe(time.Now(), online) {
			c.refreshAfterRecovery()
		}
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (c *Coordinator) refreshAfterRecovery() {
	c.mu.Lock()
	workers := make([]*accountSyncWorker, 0, len(c.workers))
	for _, w := range c.workers {
		workers = append(workers, w)
	}
	c.mu.Unlock()
	for _, w := range workers {
		w.addRequest("INBOX", Request{Force: true, Priority: 4, reconnect: true})
	}
}
