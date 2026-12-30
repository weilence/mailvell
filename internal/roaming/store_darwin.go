package roaming

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

// The data protection keychain requires a signed application with a keychain
// access group. Keep the existing local keyring for unentitled Go builds.
const service = "io.github.weilence.mailvell.mailbox.v1"
const utf8 = 0x08000100

type ref = uintptr

var (
	create       func(ref, ref, ref, ref) ref
	put          func(ref, ref, ref)
	lookup       func(ref, ref) ref
	str          func(ref, string, uint32) ref
	readString   func(ref, *byte, int, uint32) bool
	data         func(ref, *byte, int) ref
	length       func(ref) int
	bytesOf      func(ref) ref
	count        func(ref) int
	at           func(ref, int) ref
	release      func(ref)
	copyMatching func(ref, *ref) int32
	add          func(ref, ref) int32
	update       func(ref, ref) int32
	remove       func(ref) int32
	memcpy       func(*byte, ref, int) ref
	symbols      = map[string]ref{}
)
var load = sync.OnceValue(func() error {
	for _, lib := range []string{"CoreFoundation", "Security"} {
		_, err := purego.Dlopen("/System/Library/Frameworks/"+lib+".framework/"+lib, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return ErrUnavailable
		}
	}
	for name, dst := range map[string]any{
		"CFDictionaryCreateMutable": &create, "CFDictionarySetValue": &put, "CFDictionaryGetValue": &lookup,
		"CFStringCreateWithCString": &str, "CFStringGetCString": &readString, "CFDataCreate": &data,
		"CFDataGetLength": &length, "CFDataGetBytePtr": &bytesOf, "CFArrayGetCount": &count, "CFArrayGetValueAtIndex": &at,
		"CFRelease": &release, "SecItemCopyMatching": &copyMatching, "SecItemAdd": &add, "SecItemUpdate": &update, "SecItemDelete": &remove, "memcpy": &memcpy,
	} {
		p, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return ErrUnavailable
		}
		purego.RegisterFunc(dst, p)
	}
	var readRef func(*ref, ref, int) ref
	purego.RegisterLibFunc(&readRef, purego.RTLD_DEFAULT, "memcpy")
	for _, key := range []string{"Class", "ClassGenericPassword", "AttrService", "AttrAccount", "AttrSynchronizable", "ReturnAttributes", "ReturnData", "ValueData", "MatchLimit", "MatchLimitAll", "True"} {
		name := "kSec" + key
		if key == "True" {
			name = "kCFBooleanTrue"
		}
		p, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return ErrUnavailable
		}
		var v ref
		readRef(&v, p, 8)
		symbols[key] = v
	}
	return nil
})

func status(code int32) error {
	switch code {
	case 0:
		return nil
	case -25300:
		return ErrMissing
	case -34018:
		return ErrUnavailable
	default:
		return fmt.Errorf("系统钥匙串访问失败 (%d)", code)
	}
}

// These dictionaries borrow their values for the duration of a single call.
func query(id string, fn func(ref) error) error {
	if err := load(); err != nil {
		return err
	}
	q := create(0, 0, 0, 0)
	defer release(q)
	svc := str(0, service, utf8)
	defer release(svc)
	put(q, symbols["Class"], symbols["ClassGenericPassword"])
	put(q, symbols["AttrService"], svc)
	put(q, symbols["AttrSynchronizable"], symbols["True"])
	if id != "" {
		key := str(0, id, utf8)
		defer release(key)
		put(q, symbols["AttrAccount"], key)
	}
	return fn(q)
}

func List() ([]string, error) {
	var ids []string
	err := query("", func(q ref) error {
		put(q, symbols["ReturnAttributes"], symbols["True"])
		put(q, symbols["MatchLimit"], symbols["MatchLimitAll"])
		var items ref
		if err := status(copyMatching(q, &items)); err != nil {
			if err == ErrMissing {
				return nil
			}
			return err
		}
		defer release(items)
		buf := make([]byte, 16384)
		for i, n := 0, count(items); i < n; i++ {
			key := lookup(at(items, i), symbols["AttrAccount"])
			if key != 0 && readString(key, &buf[0], len(buf), utf8) {
				for j, b := range buf {
					if b == 0 {
						ids = append(ids, string(buf[:j]))
						break
					}
				}
			}
		}
		return nil
	})
	return ids, err
}

func Get(id string) (string, error) {
	var value string
	err := query(id, func(q ref) error {
		put(q, symbols["ReturnData"], symbols["True"])
		var d ref
		if err := status(copyMatching(q, &d)); err != nil {
			return err
		}
		defer release(d)
		n := length(d)
		if n <= 0 {
			return ErrMissing
		}
		buf := make([]byte, n)
		memcpy(&buf[0], bytesOf(d), n)
		value = string(buf)
		return nil
	})
	return value, err
}

func Set(id, value string) error {
	if value == "" {
		return ErrMissing
	}
	return query(id, func(q ref) error {
		b := []byte(value)
		d := data(0, &b[0], len(b))
		defer release(d)
		attrs := create(0, 0, 0, 0)
		defer release(attrs)
		put(attrs, symbols["ValueData"], d)
		if err := status(update(q, attrs)); err != ErrMissing {
			return err
		}
		put(q, symbols["ValueData"], d)
		return status(add(q, 0))
	})
}

func Delete(id string) error {
	if id == "" {
		return ErrMissing
	}
	return query(id, func(q ref) error {
		err := status(remove(q))
		if err == ErrMissing {
			return nil
		}
		return err
	})
}
