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

const winW, winH = 460, 340

var shape string
var armed bool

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

func fillBall(x, y, r int, c uint32) {
	b := brush(c)
	gd("GdipFillEllipseI", gr, b, uintptr(z(x-r)), uintptr(z(y-r)), uintptr(z(2*r)), uintptr(z(2*r)))
	call(gp, "GdipDeleteBrush", b)
}
func shadowBall(x, y, r int, c uint32) {
	for i := 5; i > 0; i-- {
		fillBall(x, y+2, r+i, 0x0c000000)
	}
	fillBall(x, y, r, c)
}
func outline(dy int) (p uintptr) {
	gd("GdipCreatePath", 1, uintptr(P(&p)))
	e := func(x, y, r int) {
		gd("GdipAddPathEllipseI", p, uintptr(z(x-r)), uintptr(z(y+dy-r)), uintptr(z(2*r)), uintptr(z(2*r)))
	}
	switch shape {
	case "moon":
		e(230, 152, 134)
	case "cloud":
		for _, q := range [][3]int{{112, 152, 68}, {160, 92, 64}, {240, 74, 62}, {318, 98, 64}, {356, 160, 62}, {300, 206, 62}, {220, 216, 64}, {146, 206, 60}, {230, 150, 90}} {
			e(q[0], q[1], q[2])
		}
	default:
		for _, q := range [][8]int{{64, 96, 96, 24, 176, 52, 248, 26}, {248, 26, 334, -4, 420, 22, 424, 108}, {424, 108, 430, 184, 404, 250, 330, 262}, {330, 262, 250, 278, 196, 290, 120, 256}, {120, 256, 26, 216, 26, 160, 64, 96}} {
			a := []uintptr{p}
			for i, v := range q {
				if i%2 == 1 {
					v += dy
				}
				a = append(a, uintptr(z(v)))
			}
			gd("GdipAddPathBezierI", a...)
		}
		gd("GdipClosePathFigure", p)
	}
	return
}

func draw(h uintptr, hot int) {
	gd("GdipGraphicsClear", gr, 0)
	sp := outline(4)
	for i := 12; i > 0; i-- {
		var pen uintptr
		gd("GdipCreatePen1", 0x05000000, f(float32(z(2*i))), 2, uintptr(P(&pen)))
		gd("GdipDrawPath", gr, pen, sp)
		call(gp, "GdipDeletePen", pen)
	}
	call(gp, "GdipDeletePath", sp)
	bp := outline(0)
	b := brush(0xffffffff)
	gd("GdipFillPath", gr, b, bp)
	call(gp, "GdipDeleteBrush", b)
	call(gp, "GdipDeletePath", bp)
	bx, by, tx, tw, cy := 78, 62, 105, 270, 114
	switch shape {
	case "moon":
		bx, by, tx, tw, cy = 128, 56, 120, 220, 128
	case "cloud":
		bx, by, tx = 100, 70, 99
	}
	fillBall(bx, by, 25, 0xff151515)
	text("A", font("Georgia", 25, 700), bx-25, by-24, 50, 50, 1, 0xffffffff, false)
	t := title
	if shape == "moon" {
		t = "askx-ops\nwants to run this"
	}
	text(t, font("Segoe UI", 16, 700), tx, 80, tw, cy-80, 1, 0xff151515, false)
	text(cmd, font("Consolas", 13, 400), tx, cy, tw, 52, 1, 0xff3b3833, false)
	for i, q := range btns {
		fill, fg := uint32(0xfff3f0e8), uint32(0xff151515)
		if hot == i+1 {
			fill = 0xffe6e1d5
		}
		if q.id == "block" {
			fill, fg = 0xfffff1e4, 0xff9a3d00
			if hot == i+1 {
				fill = 0xffffe3cc
			}
		}
		if q.id == "allow" {
			fill, fg = 0xff151515, 0xffffffff
			if hot == i+1 {
				fill = 0xff444444
			}
		}
		shadowBall(q.x, q.y, q.w, fill)
		text(q.name, font("Segoe UI", 13, 700), q.x-q.w, q.y-q.w, 2*q.w, 2*q.w, 1, fg, false)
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
		dx, dy := x-z(q.x), y-z(q.y)
		if dx*dx+dy*dy <= z(q.w)*z(q.w) && (q.id != "allow" || armed) {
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
	shape = os.Getenv("SHAPE")
	btns = []button{{"Chat", "chat", 146, 248, 33, 0}, {"Block", "block", 226, 264, 33, 0}, {"Allow\nonce", "allow", 320, 248, 42, 0}}
	if shape == "moon" {
		btns = []button{{"Chat", "chat", 138, 256, 33, 0}, {"Block", "block", 222, 284, 33, 0}, {"Allow\nonce", "allow", 318, 250, 42, 0}}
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
			armed = true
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
	if file != "" {
		id := [16]byte{0x06, 0xF4, 0x7C, 0x55, 0x04, 0x1A, 0xD3, 0x11, 0x9A, 0x73, 0, 0, 0xF8, 0x1E, 0xF3, 0x2E}
		gd("GdipSaveImageToFile", bmp, w(file), uintptr(P(&id)), 0)
		file = ""
	}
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
