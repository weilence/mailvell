package mailsync

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var connectivityHint = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetNetworkConnectivityHint")

func networkOnline() (bool, error) {
	// NL_NETWORK_CONNECTIVITY_HINT (nldef.h).
	var hint struct {
		level, cost                uint32
		approaching, over, roaming byte
	}
	if connectivityHint.Find() == nil {
		result, _, _ := connectivityHint.Call(uintptr(unsafe.Pointer(&hint)))
		if result == 0 && hint.level != 0 && hint.level != 5 {
			return hint.level == 3, nil // NetworkConnectivityLevelHintInternetAccess
		}
	}
	return interfaceOnline()
}
