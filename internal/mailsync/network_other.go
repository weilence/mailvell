//go:build !windows

package mailsync

func networkOnline() (bool, error) { return interfaceOnline() }
