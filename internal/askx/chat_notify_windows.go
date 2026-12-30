package askx

import (
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// notifyShown is how long the icon in the notification area stays. While it does, a click on the
// notification or on the icon opens the page.
const notifyShown = time.Minute

var (
	notifyUser32     = windows.NewLazySystemDLL("user32.dll")
	procCreateWindow = notifyUser32.NewProc("CreateWindowExW")
	procDestroyWin   = notifyUser32.NewProc("DestroyWindow")
	procSetWindowPtr = notifyUser32.NewProc("SetWindowLongPtrW")
	procDefWindow    = notifyUser32.NewProc("DefWindowProcW")
	procPeekMessage  = notifyUser32.NewProc("PeekMessageW")
	procDispatch     = notifyUser32.NewProc("DispatchMessageW")
	procLoadIcon     = notifyUser32.NewProc("LoadIconW")
	procShellNotify  = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
)

// notifyIconData is NOTIFYICONDATAW.
type notifyIconData struct {
	size        uint32
	wnd         windows.Handle
	id          uint32
	flags       uint32
	callback    uint32
	icon        windows.Handle
	tip         [128]uint16
	state       uint32
	stateMask   uint32
	info        [256]uint16
	timeout     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        windows.GUID
	balloonIcon windows.Handle
}

const (
	notifyMsg       = 0x8001 // WM_APP + 1: what the icon sends to its window
	balloonClicked  = 0x0405 // NIN_BALLOONUSERCLICK
	iconClicked     = 0x0202 // WM_LBUTTONUP
	idiInformation  = 32516
	notifyIconFlags = 0x1 | 0x2 | 0x4 | 0x10 // message, icon, tip, info
)

// notifyClicked is the window whose notification was clicked. Windows gives a program few callbacks,
// so there is one for all.
var (
	notifyClicked atomic.Uintptr
	notifyProc    = windows.NewCallback(func(wnd, msg, w, l uintptr) uintptr {
		if msg == notifyMsg {
			if e := l & 0xffff; e == balloonClicked || e == iconClicked {
				notifyClicked.Store(wnd)
			}
			return 0
		}
		r, _, _ := procDefWindow.Call(wnd, msg, w, l)
		return r
	})
)

// notifyOpen posts a notification that opens url when it is clicked.
func notifyOpen(_, title, body, url string) error {
	posted := make(chan error, 1)
	go showNotification(noticeLine(title), noticeLine(body), url, posted)
	return <-posted
}

func showNotification(title, body, url string, posted chan<- error) {
	runtime.LockOSThread() // a window belongs to the thread that made it
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	messageOnly := ^uintptr(2) // HWND_MESSAGE, -3
	wnd, _, err := procCreateWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, messageOnly, 0, 0, 0)
	if wnd == 0 {
		posted <- err
		return
	}
	defer procDestroyWin.Call(wnd)
	procSetWindowPtr.Call(wnd, ^uintptr(3), notifyProc) // GWLP_WNDPROC, -4
	icon, _, _ := procLoadIcon.Call(0, idiInformation)
	n := notifyIconData{wnd: windows.Handle(wnd), id: 1, flags: notifyIconFlags, callback: notifyMsg, icon: windows.Handle(icon), infoFlags: 1}
	n.size = uint32(unsafe.Sizeof(n))
	if body == "" {
		body = " " // one with an empty body is not shown
	}
	putUTF16(n.tip[:], "Askx")
	putUTF16(n.infoTitle[:], title)
	putUTF16(n.info[:], body)
	if ok, _, err := procShellNotify.Call(0, uintptr(unsafe.Pointer(&n))); ok == 0 { // NIM_ADD
		posted <- err
		return
	}
	defer procShellNotify.Call(2, uintptr(unsafe.Pointer(&n))) // NIM_DELETE
	posted <- nil
	var msg [8]uint64 // room for a MSG
	for end := time.Now().Add(notifyShown); time.Now().Before(end); {
		for {
			if ok, _, _ := procPeekMessage.Call(uintptr(unsafe.Pointer(&msg)), wnd, 0, 0, 1); ok == 0 {
				break
			}
			procDispatch.Call(uintptr(unsafe.Pointer(&msg)))
		}
		if notifyClicked.CompareAndSwap(wnd, 0) {
			openPage(url)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func openPage(url string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	u, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, u, nil, nil, windows.SW_SHOWNORMAL)
}

// putUTF16 writes s into a fixed buffer that ends with a zero, cut to fit.
func putUTF16(dst []uint16, s string) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	copy(dst[:len(dst)-1], u)
}
