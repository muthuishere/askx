package main

// bubble.exe TITLE COMMAND SECONDS [press 1|2|3] [shot FILE.png]
import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

var (
	u  = syscall.NewLazyDLL("user32.dll")
	g  = syscall.NewLazyDLL("gdi32.dll")
	k  = syscall.NewLazyDLL("kernel32.dll")
	gp = syscall.NewLazyDLL("gdiplus.dll")
)

type P = unsafe.Pointer

func w(s string) uintptr { p, _ := syscall.UTF16PtrFromString(s); return uintptr(P(p)) }
func call(d *syscall.LazyDLL, n string, a ...uintptr) uintptr {
	r, _, _ := d.NewProc(n).Call(a...)
	return r
}
func gd(n string, a ...uintptr) {
	if r := call(gp, n, a...); r != 0 {
		fmt.Println("gdiplus", n, "status", r)
	}
}

type pmc struct {
	cb, faults                                       uint32
	peakWS, ws, qpp, qp, qpnp, qnp, pf, peakPF, priv uintptr
}

func mem() float64 {
	var m pmc
	m.cb = uint32(unsafe.Sizeof(m))
	call(k, "K32GetProcessMemoryInfo", ^uintptr(0), uintptr(P(&m)), uintptr(m.cb))
	return float64(m.priv) / 1048576
}

type rect struct{ l, t, r, b int32 }
type rectf struct{ x, y, w, h float32 }
type pt struct{ x, y int32 }
type wc struct {
	size, style                        uint32
	proc                               uintptr
	ce, we                             int32
	inst, icon, cursor, bg, menu, name uintptr
	iconSm                             uintptr
}
type button struct {
	name, id   string
	x, y, w, h int
}

const winW, winH = 480, 220

var (
	dpi        int
	title, cmd string
	cut        bool
	btns       []button
	gr, bmp    uintptr
	mdc        uintptr
	fonts      = map[string]uintptr{}
)

func z(n int) int { return n * dpi / 96 }
func brush(c uint32) (b uintptr) {
	gd("GdipCreateSolidFill", uintptr(c), uintptr(P(&b)))
	return
}
func round(x, y, cx, cy, r int, c uint32) { // already in pixels
	var p uintptr
	gd("GdipCreatePath", 0, uintptr(P(&p)))
	d := 2 * r
	gd("GdipAddPathArcI", p, uintptr(x), uintptr(y), uintptr(d), uintptr(d), f(180), f(90))
	gd("GdipAddPathArcI", p, uintptr(x+cx-d), uintptr(y), uintptr(d), uintptr(d), f(270), f(90))
	gd("GdipAddPathArcI", p, uintptr(x+cx-d), uintptr(y+cy-d), uintptr(d), uintptr(d), f(0), f(90))
	gd("GdipAddPathArcI", p, uintptr(x), uintptr(y+cy-d), uintptr(d), uintptr(d), f(90), f(90))
	gd("GdipClosePathFigure", p)
	b := brush(c)
	gd("GdipFillPath", gr, b, p)
	call(gp, "GdipDeleteBrush", b)
	call(gp, "GdipDeletePath", p)
}
func box(x, y, cx, cy, r int, line, fill uint32) {
	round(z(x), z(y), z(cx), z(cy), z(r), line)
	e := max(1, z(1))
	round(z(x)+e, z(y)+e, z(cx)-2*e, z(cy)-2*e, z(r)-e, fill)
}
func f(v float32) uintptr { return uintptr(*(*uint32)(P(&v))) }
func font(face string, px, weight int) uintptr {
	key := fmt.Sprint(face, px, weight)
	if fonts[key] == 0 {
		h := call(g, "CreateFontW", uintptr(-z(px)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, w(face))
		old := call(g, "SelectObject", mdc, h)
		var fo uintptr
		gd("GdipCreateFontFromDC", mdc, uintptr(P(&fo)))
		call(g, "SelectObject", mdc, old)
		call(g, "DeleteObject", h)
		fonts[key] = fo
	}
	return fonts[key]
}
func text(s string, fo uintptr, x, y, cx, cy, align int, c uint32, measure bool) float32 {
	var sf uintptr
	gd("GdipCreateStringFormat", 0, 0, uintptr(P(&sf)))
	gd("GdipSetStringFormatAlign", sf, uintptr(align))
	if align == 1 {
		gd("GdipSetStringFormatLineAlign", sf, 1)
	}
	r := rectf{float32(z(x)), float32(z(y)), float32(z(cx)), float32(z(cy))}
	var out rectf
	if measure {
		gd("GdipMeasureString", gr, w(s), ^uintptr(0), fo, uintptr(P(&r)), sf, uintptr(P(&out)), 0, 0)
	} else {
		b := brush(c)
		gd("GdipDrawString", gr, w(s), ^uintptr(0), fo, uintptr(P(&r)), sf, b)
		call(gp, "GdipDeleteBrush", b)
	}
	call(gp, "GdipDeleteStringFormat", sf)
	return out.h
}

func draw(h uintptr, hot int) {
	gd("GdipGraphicsClear", gr, 0)
	for i := 10; i > 0; i-- {
		round(z(16)-z(i), z(15)-z(i), z(390)+2*z(i), z(190)+2*z(i), z(18)+z(i), 0x05000000)
	}
	round(z(16), z(12), z(390), z(190), z(18), 0xffffffff)
	tail := []pt{{int32(z(404)), int32(z(152))}, {int32(z(423)), int32(z(175))}, {int32(z(404)), int32(z(176))}}
	b := brush(0xffffffff)
	gd("GdipFillPolygonI", gr, b, uintptr(P(&tail[0])), 3, 0)
	call(gp, "GdipDeleteBrush", b)
	round(z(427), z(157), z(38), z(38), z(19), 0xff151515)
	text("A", font("Georgia", 19, 700), 427, 158, 38, 38, 1, 0xffffffff, false)
	text(title, font("Segoe UI", 15, 700), 31, 25, 360, 24, 0, 0xff151515, false)
	box(34, 54, 354, 74, 9, 0xffdfdbd3, 0xfffaf8f4)
	text(cmd, font("Consolas", 13, 400), 41, 60, 340, 62, 0, 0xff151515, false)
	note, nc := "This command, one time.", uint32(0xff6b665f)
	if cut {
		note, nc = "Too long to show here. Open the chat to see all of it.", 0xff9a3d00
	}
	text(note, font("Segoe UI", 12, 400), 31, 132, 360, 20, 0, nc, false)
	for i, q := range btns {
		line, fill, fg := uint32(0xffdfdbd3), uint32(0xffffffff), uint32(0xff151515)
		if hot == i+1 {
			fill = 0xffefece4
		}
		if q.id == "block" {
			fg = 0xff9a3d00
		}
		if q.id == "allow" {
			line, fill, fg = 0xff151515, 0xff151515, 0xffffffff
			if hot == i+1 {
				line, fill = 0xff444444, 0xff444444
			}
		}
		box(q.x, q.y, q.w, q.h, 16, line, fill)
		text(q.name, font("Segoe UI", 13, 600), q.x, q.y, q.w, q.h, 1, fg, false)
	}
	gd("GdipFlush", gr, 1)
	var wa rect
	call(u, "SystemParametersInfoW", 0x30, 0, uintptr(P(&wa)), 0)
	pos := pt{wa.r - int32(z(winW+8)), wa.b - int32(z(winH+4))}
	size, src := pt{int32(z(winW)), int32(z(winH))}, pt{}
	blend := uint32(255<<16 | 1<<24)
	if call(u, "UpdateLayeredWindow", h, 0, uintptr(P(&pos)), uintptr(P(&size)), mdc, uintptr(P(&src)), 0, uintptr(P(&blend)), 2) == 0 {
		fmt.Println("UpdateLayeredWindow failed")
	}
}
func hit(lp uintptr) int {
	x, y := int(int16(lp)), int(int16(lp>>16))
	for i, q := range btns {
		if x >= z(q.x) && x < z(q.x+q.w) && y >= z(q.y) && y < z(q.y+q.h) {
			return i + 1
		}
	}
	return 0
}

func main() {
	runtime.LockOSThread()
	title, cmd = os.Args[1], os.Args[2]
	secs, _ := strconv.Atoi(os.Args[3])
	press, file := 0, ""
	for i := 4; i+1 < len(os.Args); i += 2 {
		if os.Args[i] == "press" {
			press, _ = strconv.Atoi(os.Args[i+1])
		} else {
			file = os.Args[i+1]
		}
	}
	p0 := mem()
	call(u, "SetProcessDpiAwarenessContext", ^uintptr(3))
	dpi = int(call(u, "GetDpiForSystem"))
	in := [4]uint64{1}
	var tok uintptr
	gd("GdiplusStartup", uintptr(P(&tok)), uintptr(P(&in)), 0)
	mdc = call(g, "CreateCompatibleDC", 0)
	W, H := z(winW), z(winH)
	hd := [11]uint32{40, uint32(W), uint32(-H), 1 | 32<<16}
	var bits uintptr
	dib := call(g, "CreateDIBSection", mdc, uintptr(P(&hd)), 0, uintptr(P(&bits)), 0, 0)
	call(g, "SelectObject", mdc, dib)
	gd("GdipCreateBitmapFromScan0", uintptr(W), uintptr(H), uintptr(W*4), 0xE200B, bits, uintptr(P(&bmp)))
	gd("GdipGetImageGraphicsContext", bmp, uintptr(P(&gr)))
	gd("GdipSetSmoothingMode", gr, 4)
	gd("GdipSetTextRenderingHint", gr, 3)
	cut = text(cmd, font("Consolas", 13, 400), 41, 60, 340, 9000, 0, 0, true) > float32(z(62))
	btns = []button{{"Chat", "chat", 34, 158, 76, 32}, {"Block", "block", 182, 158, 84, 32}, {"Allow once", "allow", 274, 158, 114, 32}}
	if cut {
		btns = btns[:2]
		btns[1].x = 304
	}
	inst := call(k, "GetModuleHandleW", 0)
	ans, hot, down := "timeout", 0, 0
	proc := syscall.NewCallback(func(h, m, wp, lp uintptr) uintptr {
		switch uint32(m) {
		case 0x21: // WM_MOUSEACTIVATE: take the click, not the focus
			return 3
		case 0x200:
			if n := hit(lp); n != hot {
				hot = n
				draw(h, hot)
			}
			return 0
		case 0x201:
			down = hit(lp)
			return 0
		case 0x202:
			if n := hit(lp); n != 0 && n == down {
				ans = btns[n-1].id
				call(u, "DestroyWindow", h)
			}
			return 0
		case 0x113:
			call(u, "KillTimer", h, wp)
			if wp == 1 {
				call(u, "DestroyWindow", h)
				return 0
			}
			fmt.Printf("private MB before %.1f, showing %.1f, allow offered %v, dpi %d, took focus %v\n", p0, mem(), !cut, dpi, call(u, "GetForegroundWindow") == h)
			if file != "" {
				id := [16]byte{0x06, 0xF4, 0x7C, 0x55, 0x04, 0x1A, 0xD3, 0x11, 0x9A, 0x73, 0, 0, 0xF8, 0x1E, 0xF3, 0x2E}
				gd("GdipSaveImageToFile", bmp, w(file), uintptr(P(&id)), 0)
			}
			if press > 0 && press <= len(btns) {
				q := btns[press-1]
				at := uintptr(z(q.x+12) | z(q.y+14)<<16)
				call(u, "PostMessageW", h, 0x201, 1, at)
				call(u, "PostMessageW", h, 0x202, 0, at)
			}
			return 0
		case 2:
			call(u, "PostQuitMessage", 0)
			return 0
		}
		return call(u, "DefWindowProcW", h, m, wp, lp)
	})
	c := wc{proc: proc, inst: inst, cursor: call(u, "LoadCursorW", 0, 32649), name: w("AskxBubbleTrial")}
	c.size = uint32(unsafe.Sizeof(c))
	call(u, "RegisterClassExW", uintptr(P(&c)))
	h := call(u, "CreateWindowExW", 0x08080088, w("AskxBubbleTrial"), w("Askx"), 0x80000000, 0, 0, uintptr(W), uintptr(H), 0, 0, inst, 0)
	draw(h, 0)
	call(u, "ShowWindow", h, 4)
	call(u, "SetTimer", h, 1, uintptr(secs*1000), 0)
	call(u, "SetTimer", h, 2, 1000, 0)
	t := time.Now()
	var msg [64]byte
	for int32(call(u, "GetMessageW", uintptr(P(&msg[0])), 0, 0, 0)) > 0 {
		call(u, "DispatchMessageW", uintptr(P(&msg[0])))
	}
	fmt.Printf("answer %s after %.1fs\n", ans, time.Since(t).Seconds())
}
