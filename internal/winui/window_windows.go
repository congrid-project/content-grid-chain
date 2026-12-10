// Package winui implements the small native Win32 surface shared by the
// verifier controller and installer. It requires no WebView or GUI runtime.
package winui

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user         = windows.NewLazySystemDLL("user32.dll")
	gdi          = windows.NewLazySystemDLL("gdi32.dll")
	shell        = windows.NewLazySystemDLL("shell32.dll")
	createWindow = user.NewProc("CreateWindowExW")
	sendMessage  = user.NewProc("SendMessageW")
	postMessage  = user.NewProc("PostMessageW")
)

func utf16(s string) *uint16 {
	return windows.StringToUTF16Ptr(strings.ReplaceAll(s, "\x00", "\uFFFD"))
}

type windowClass struct {
	Size, Style                        uint32
	Procedure                          uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, ClassName                    *uint16
	SmallIcon                          uintptr
}
type point struct{ X, Y int32 }
type message struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          point
	Private        uint32
}

type Window struct {
	Handle  uintptr
	font    uintptr
	scale   float64
	OnClick func(int)
	OnClose func() bool
	OnTimer func()
	mu      sync.Mutex
	queue   []func()
}

func New(title string, width, height int) (*Window, error) {
	runtime.LockOSThread()
	user.NewProc("SetProcessDPIAware").Call()
	w := &Window{scale: 1}
	dpiProc := user.NewProc("GetDpiForSystem")
	if dpiProc.Find() == nil {
		dpi, _, _ := dpiProc.Call()
		if dpi > 0 {
			w.scale = float64(dpi) / 96
		}
	}
	// Keep the complete form reachable on smaller laptop displays and high-DPI
	// desktops. Scale the form as a unit when it exceeds the work area.
	var workArea struct{ Left, Top, Right, Bottom int32 }
	if ok, _, _ := user.NewProc("SystemParametersInfoW").Call(0x0030, 0, uintptr(unsafe.Pointer(&workArea)), 0); ok != 0 {
		for _, limit := range []float64{float64(workArea.Right-workArea.Left-20) / float64(width), float64(workArea.Bottom-workArea.Top-20) / float64(height)} {
			if limit > 0 && limit < w.scale {
				w.scale = limit
			}
		}
	}
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return nil, err
	}
	callback := syscall.NewCallback(func(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
		switch msg {
		case 0x0111: // WM_COMMAND: only button clicks, not edit changes.
			if wp>>16 == 0 && w.OnClick != nil {
				w.OnClick(int(wp & 0xffff))
			}
			return 0
		case 0x0113:
			if w.OnTimer != nil {
				w.OnTimer()
			}
			return 0
		case 0x0010:
			if w.OnClose == nil || w.OnClose() {
				user.NewProc("DestroyWindow").Call(hwnd)
			}
			return 0
		case 0x0002:
			user.NewProc("PostQuitMessage").Call(0)
			return 0
		case 0x8001:
			w.mu.Lock()
			queue := w.queue
			w.queue = nil
			w.mu.Unlock()
			for _, f := range queue {
				f()
			}
			return 0
		}
		r, _, _ := user.NewProc("DefWindowProcW").Call(hwnd, uintptr(msg), wp, lp)
		return r
	})
	className := windows.StringToUTF16Ptr("CongridWindow" + title)
	cursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32512)
	icon, _, _ := user.NewProc("LoadIconW").Call(0, 32512)
	class := windowClass{Size: uint32(unsafe.Sizeof(windowClass{})), Procedure: callback, Instance: uintptr(instance), Cursor: cursor, Icon: icon, Background: 16, ClassName: className}
	if atom, _, err := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return nil, fmt.Errorf("register window: %w", err)
	}
	// Fixed client layout; minimize is available for unattended operation.
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(utf16(title))), 0x00CA0000,
		0x80000000, 0x80000000, w.px(width), w.px(height), 0, 0, uintptr(instance), 0)
	if hwnd == 0 {
		return nil, fmt.Errorf("create window: %w", err)
	}
	w.Handle = hwnd
	font, _, _ := gdi.NewProc("CreateFontW").Call(uintptr(int32(-int(w.px(16)))), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(utf16("Segoe UI"))))
	w.font = font
	return w, nil
}

func (w *Window) px(n int) uintptr { return uintptr(float64(n) * w.scale) }

func (w *Window) Control(class, text string, id, x, y, width, height int, style uint32) uintptr {
	h, _, _ := createWindow.Call(0, uintptr(unsafe.Pointer(utf16(class))), uintptr(unsafe.Pointer(utf16(text))), uintptr(0x50000000|style), w.px(x), w.px(y), w.px(width), w.px(height), w.Handle, uintptr(id), 0, 0)
	if h == 0 {
		panic("could not create " + class)
	}
	sendMessage.Call(h, 0x0030, w.font, 1)
	if class == "EDIT" {
		sendMessage.Call(h, 0x00C5, 1<<20, 0)
	}
	return h
}
func (w *Window) Label(text string, x, y, width, height int) uintptr {
	return w.Control("STATIC", text, 0, x, y, width, height, 0)
}
func (w *Window) Edit(text string, id, x, y, width, height int, extra uint32) uintptr {
	style := uint32(0x00810080) | extra
	if extra&0x0004 != 0 {
		style &^= 0x0080
	} // Wrap multiline status/log text.
	return w.Control("EDIT", text, id, x, y, width, height, style)
}
func (w *Window) Button(text string, id, x, y, width, height int) uintptr {
	return w.Control("BUTTON", text, id, x, y, width, height, 0x10000)
}
func Text(h uintptr) string {
	n, _, _ := user.NewProc("GetWindowTextLengthW").Call(h)
	b := make([]uint16, n+1)
	user.NewProc("GetWindowTextW").Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return windows.UTF16ToString(b)
}
func SetText(h uintptr, text string) {
	user.NewProc("SetWindowTextW").Call(h, uintptr(unsafe.Pointer(utf16(text))))
}

func ScrollEnd(h uintptr) {
	sendMessage.Call(h, 0x00B1, ^uintptr(0), ^uintptr(0)) // EM_SETSEL
	sendMessage.Call(h, 0x00B7, 0, 0)                     // EM_SCROLLCARET
}
func Enable(h uintptr, enable bool) {
	n := uintptr(0)
	if enable {
		n = 1
	}
	user.NewProc("EnableWindow").Call(h, n)
}
func Checked(h uintptr) bool { r, _, _ := sendMessage.Call(h, 0x00F0, 0, 0); return r == 1 }
func Check(h uintptr, checked bool) {
	n := uintptr(0)
	if checked {
		n = 1
	}
	sendMessage.Call(h, 0x00F1, n, 0)
}
func (w *Window) Info(text string) {
	user.NewProc("MessageBoxW").Call(w.Handle, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16("Congrid Verifier"))), 0x40)
}
func (w *Window) Confirm(text string) bool {
	r, _, _ := user.NewProc("MessageBoxW").Call(w.Handle, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16("Congrid Verifier"))), 0x24)
	return r == 6
}
func Error(text string) {
	user.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16("Congrid Verifier"))), 0x10)
}
func (w *Window) Post(f func()) {
	w.mu.Lock()
	w.queue = append(w.queue, f)
	w.mu.Unlock()
	postMessage.Call(w.Handle, 0x8001, 0, 0)
}
func (w *Window) Close() { postMessage.Call(w.Handle, 0x0010, 0, 0) }
func Open(path string) error {
	r, _, err := shell.NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(utf16("open"))), uintptr(unsafe.Pointer(utf16(path))), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("open %s: %v", path, err)
	}
	return nil
}
func (w *Window) Run(minimized bool) {
	show := uintptr(1)
	if minimized {
		show = 2
	}
	user.NewProc("ShowWindow").Call(w.Handle, show)
	user.NewProc("UpdateWindow").Call(w.Handle)
	user.NewProc("SetTimer").Call(w.Handle, 1, 3000, 0)
	var msg message
	for {
		r, _, _ := user.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if handled, _, _ := user.NewProc("IsDialogMessageW").Call(w.Handle, uintptr(unsafe.Pointer(&msg))); handled != 0 {
			continue
		}
		user.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
		user.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
	}
	gdi.NewProc("DeleteObject").Call(w.font)
}
