package main

import (
	"context"
	"errors"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This process owns the sign-in window. It only paints the server's sign-in
// code from memory. It never inspects, captures or controls a Weixin window.
var xQRView func([][]bool) error

type xRect struct{ L, T, R, B int32 }
type xPoint struct{ X, Y int32 }
type xWinMsg struct {
	H       uintptr
	M       uint32
	W, L    uintptr
	Time    uint32
	Point   xPoint
	Private uint32
}
type xPaint struct {
	DC           uintptr
	Erase        int32
	Rect         xRect
	Restore, Inc int32
	Reserved     [32]byte
}
type xClass struct {
	Size, Style                 uint32
	Proc                        uintptr
	ClassExtra, WindowExtra     int32
	Module, Icon, Cursor, Brush uintptr
	Menu, Class                 *uint16
	SmallIcon                   uintptr
}

var xUI = windows.NewLazySystemDLL("user32.dll")
var xGDI = windows.NewLazySystemDLL("gdi32.dll")

func uProc(name string, args ...uintptr) uintptr {
	r, _, _ := xUI.NewProc(name).Call(args...)
	return r
}
func xPresentQR(ctx context.Context, cancel context.CancelFunc, bits [][]bool) error {
	if len(bits) < 21 || len(bits) > 200 {
		return errors.New("invalid QR size")
	}
	for _, row := range bits {
		if len(row) != len(bits) {
			return errors.New("invalid QR dimensions")
		}
	}
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		name, _ := windows.UTF16PtrFromString("XChatLocalAccountLogin")
		title, _ := windows.UTF16PtrFromString("x_chat   ·   微信扫码登录   /   请在手机上核验设备后确认")
		module, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
		white, _, _ := xGDI.NewProc("GetStockObject").Call(0)
		black, _, _ := xGDI.NewProc("GetStockObject").Call(4)
		fill := xUI.NewProc("FillRect")
		var handle uintptr
		proc := syscall.NewCallback(func(h uintptr, m uint32, w, l uintptr) uintptr {
			switch m {
			case 0x000f:
				var p xPaint
				dc := uProc("BeginPaint", h, uintptr(unsafe.Pointer(&p)))
				var bounds xRect
				uProc("GetClientRect", h, uintptr(unsafe.Pointer(&bounds)))
				fill.Call(dc, uintptr(unsafe.Pointer(&bounds)), white)
				count := int32(len(bits))
				cell := min(bounds.R, bounds.B) / count
				left, top := (bounds.R-cell*count)/2, (bounds.B-cell*count)/2
				for y, row := range bits {
					for x, b := range row {
						if !b {
							continue
						}
						xx, yy := left+int32(x)*cell, top+int32(y)*cell
						square := xRect{xx, yy, xx + cell, yy + cell}
						fill.Call(dc, uintptr(unsafe.Pointer(&square)), black)
					}
				}
				uProc("EndPaint", h, uintptr(unsafe.Pointer(&p)))
				return 0
			case 0x0010:
				cancel()
				uProc("DestroyWindow", h)
				return 0
			case 0x0002:
				uProc("PostQuitMessage", 0)
				return 0
			}
			return uProc("DefWindowProcW", h, uintptr(m), w, l)
		})
		class := xClass{Size: uint32(unsafe.Sizeof(xClass{})), Module: module, Proc: proc, Class: name, Brush: white, Cursor: uProc("LoadCursorW", 0, 32512)}
		if uProc("RegisterClassExW", uintptr(unsafe.Pointer(&class))) == 0 {
			ready <- errors.New("cannot create local QR class")
			return
		}
		defer uProc("UnregisterClassW", uintptr(unsafe.Pointer(name)), module)
		sw, sh := uProc("GetSystemMetrics", 0), uProc("GetSystemMetrics", 1)
		size := min(uintptr(520), sh*3/4, sw*3/4)
		handle = uProc("CreateWindowExW", 0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)), 0x00ca0000,
			(sw-size)/2, (sh-size)/2, size, size+32, 0, 0, module, 0)
		runtime.KeepAlive(title)
		if handle == 0 {
			ready <- errors.New("cannot display local QR")
			return
		}
		uProc("ShowWindow", handle, 5)
		uProc("UpdateWindow", handle)
		ready <- nil
		stopped := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				uProc("PostMessageW", handle, 0x0010, 0, 0)
			case <-stopped:
			}
		}()
		var msg xWinMsg
		for {
			res := int32(uProc("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0))
			if res <= 0 {
				break
			}
			uProc("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
			uProc("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
		}
		close(stopped)
		runtime.KeepAlive(name)
	}()
	return <-ready
}
