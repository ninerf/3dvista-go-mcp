//go:build windows

package winapi

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	procEnumWindows         = user32.NewProc("EnumWindows")
	procGetWindowThreadPID  = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextW      = user32.NewProc("GetWindowTextW")
	procGetClassNameW       = user32.NewProc("GetClassNameW")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procIsIconic            = user32.NewProc("IsIconic")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procPrintWindow         = user32.NewProc("PrintWindow")
	procGetWindowDC         = user32.NewProc("GetWindowDC")
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSetCursorPos        = user32.NewProc("SetCursorPos")
	procSendInput           = user32.NewProc("SendInput")
	procSetProcessDPIAware  = user32.NewProc("SetProcessDPIAware")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
)

func init() {
	// Ensure Win32 coordinates and captures are DPI-aware (1:1 physical pixels)
	_, _, _ = procSetProcessDPIAware.Call()
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type keybdInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type winInput struct {
	Type uint32
	_    uint32
	Data [32]byte // union large enough for MOUSEINPUT/KEYBDINPUT on amd64
}

const (
	swRestore           = 9
	pwRenderFullContent = 0x00000002
	srccopy             = 0x00CC0020
	dibRGBColors        = 0
	biRGB               = 0

	inputMouse     = 0
	inputKeyboard  = 1
	mouseLeftDown  = 0x0002
	mouseLeftUp    = 0x0004
	mouseRightDown = 0x0008
	mouseRightUp   = 0x0010
	mouseWheel     = 0x0800
	keyEventKeyUp  = 0x0002
	keyEventUnicode = 0x0004

	smCXScreen = 0
	smCYScreen = 1
)

// WindowInfo describes a native Win32 top-level window.
type WindowInfo struct {
	HWND      uintptr `json:"hwnd"`
	PID       uint32  `json:"pid"`
	ClassName string  `json:"class_name"`
	Title     string  `json:"title"`
	Visible   bool    `json:"visible"`
	Minimized bool    `json:"minimized"`
	Left      int32   `json:"left"`
	Top       int32   `json:"top"`
	Right     int32   `json:"right"`
	Bottom    int32   `json:"bottom"`
	Width     int32   `json:"width"`
	Height    int32   `json:"height"`
}

// AppProcessStatus summarizes running 3DVista Virtual Tour.exe processes and their Win32 windows.
type AppProcessStatus struct {
	Running bool         `json:"running"`
	PIDs    []uint32     `json:"pids"`
	Windows []WindowInfo `json:"windows"`
}

// Get3DVistaStatus uses native Win32 CreateToolhelp32Snapshot + EnumWindows (zero subprocesses!)
// to inspect all running 3DVista Virtual Tour.exe instances and windows.
func Get3DVistaStatus() (AppProcessStatus, error) {
	pids, err := findProcessIDsByName("3dvista virtual tour.exe")
	if err != nil {
		return AppProcessStatus{}, err
	}
	pidSet := make(map[uint32]bool, len(pids))
	for _, p := range pids {
		pidSet[p] = true
	}

	allWins := EnumTopWindows(false)
	var matched []WindowInfo
	for _, w := range allWins {
		if pidSet[w.PID] || strings.Contains(strings.ToLower(w.Title), "3dvista") {
			matched = append(matched, w)
		}
	}

	return AppProcessStatus{
		Running: len(pids) > 0,
		PIDs:    pids,
		Windows: matched,
	}, nil
}

// EnumTopWindows enumerates top-level Windows desktop windows natively via user32.EnumWindows.
func EnumTopWindows(visibleOnly bool) []WindowInfo {
	var list []WindowInfo
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if visibleOnly && vis == 0 {
			return 1
		}
		var pid uint32
		_, _, _ = procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		var titleBuf [256]uint16
		_, _, _ = procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), 256)
		var clsBuf [128]uint16
		_, _, _ = procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), 128)
		var rc winRect
		_, _, _ = procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		minFlag, _, _ := procIsIconic.Call(hwnd)

		title := windows.UTF16ToString(titleBuf[:])
		cls := windows.UTF16ToString(clsBuf[:])
		if visibleOnly && title == "" && (rc.Right-rc.Left <= 0 || rc.Bottom-rc.Top <= 0) {
			return 1
		}
		list = append(list, WindowInfo{
			HWND:      hwnd,
			PID:       pid,
			ClassName: cls,
			Title:     title,
			Visible:   vis != 0,
			Minimized: minFlag != 0,
			Left:      rc.Left,
			Top:       rc.Top,
			Right:     rc.Right,
			Bottom:    rc.Bottom,
			Width:     rc.Right - rc.Left,
			Height:    rc.Bottom - rc.Top,
		})
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return list
}

// LaunchApp starts 3DVista Virtual Tour.exe (optionally opening a .vtp project file).
func LaunchApp(appExe string, vtpPath string) (int, error) {
	if appExe == "" {
		return 0, fmt.Errorf("3DVista Virtual Tour.exe path not configured")
	}
	var args []string
	if vtpPath != "" {
		args = append(args, vtpPath)
	}
	cmd := exec.Command(appExe, args...)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	return cmd.Process.Pid, nil
}

// FocusWindow restores (if minimized) and brings a native Win32 window to foreground.
func FocusWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, swRestore)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	time.Sleep(150 * time.Millisecond)
}

// CaptureWindow captures either a specific Win32 window (via PrintWindow PW_RENDERFULLCONTENT with BitBlt fallback)
// or the entire primary desktop (when hwnd == 0), returning raw PNG or JPEG bytes.
func CaptureWindow(hwnd uintptr, asJPEG bool) ([]byte, int, int, error) {
	var w, h int32
	var srcDC uintptr
	var releaseHWND uintptr

	if hwnd != 0 {
		var rc winRect
		r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		if r == 0 || rc.Right-rc.Left <= 0 || rc.Bottom-rc.Top <= 0 {
			return nil, 0, 0, fmt.Errorf("window HWND 0x%X has empty bounds (may be minimized or headless)", hwnd)
		}
		w = rc.Right - rc.Left
		h = rc.Bottom - rc.Top
		srcDC, _, _ = procGetWindowDC.Call(hwnd)
		releaseHWND = hwnd
	} else {
		sw, _, _ := procGetSystemMetrics.Call(smCXScreen)
		sh, _, _ := procGetSystemMetrics.Call(smCYScreen)
		w, h = int32(sw), int32(sh)
		srcDC, _, _ = procGetDC.Call(0)
		releaseHWND = 0
	}
	if srcDC == 0 {
		return nil, 0, 0, fmt.Errorf("GetDC failed")
	}
	defer procReleaseDC.Call(releaseHWND, srcDC)

	memDC, _, _ := procCreateCompatibleDC.Call(srcDC)
	if memDC == 0 {
		return nil, 0, 0, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(memDC)

	hBmp, _, _ := procCreateCompatibleBitmap.Call(srcDC, uintptr(w), uintptr(h))
	if hBmp == 0 {
		return nil, 0, 0, fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(memDC, hBmp)
	defer procSelectObject.Call(memDC, oldObj)

	captured := false
	if hwnd != 0 {
		ret, _, _ := procPrintWindow.Call(hwnd, memDC, pwRenderFullContent)
		if ret != 0 {
			captured = true
		}
	}
	if !captured {
		ret, _, _ := procBitBlt.Call(memDC, 0, 0, uintptr(w), uintptr(h), srcDC, 0, 0, srccopy)
		if ret == 0 {
			return nil, 0, 0, fmt.Errorf("BitBlt failed")
		}
	}

	bi := bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       w,
		BiHeight:      -h, // top-down DIB
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: biRGB,
	}
	pixelBuf := make([]byte, int(w)*int(h)*4)
	lines, _, _ := procGetDIBits.Call(
		memDC,
		hBmp,
		0,
		uintptr(h),
		uintptr(unsafe.Pointer(&pixelBuf[0])),
		uintptr(unsafe.Pointer(&bi)),
		dibRGBColors,
	)
	if lines == 0 {
		return nil, 0, 0, fmt.Errorf("GetDIBits failed")
	}

	// Convert BGRA -> RGBA
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	for i := 0; i < len(pixelBuf); i += 4 {
		img.Pix[i] = pixelBuf[i+2]   // R
		img.Pix[i+1] = pixelBuf[i+1] // G
		img.Pix[i+2] = pixelBuf[i]   // B
		img.Pix[i+3] = 255           // A
	}

	var out bytes.Buffer
	if asJPEG {
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}); err != nil {
			return nil, 0, 0, err
		}
	} else {
		if err := png.Encode(&out, img); err != nil {
			return nil, 0, 0, err
		}
	}
	return out.Bytes(), int(w), int(h), nil
}

// ClickNormalized clicks at window-relative normalized coordinates (normX, normY in [0..1])
// using native Win32 SetCursorPos + SendInput.
func ClickNormalized(hwnd uintptr, normX, normY float64, rightClick, doubleClick bool) (int32, int32, error) {
	x, y, err := resolvePoint(hwnd, normX, normY)
	if err != nil {
		return 0, 0, err
	}
	if hwnd != 0 {
		FocusWindow(hwnd)
	}
	_, _, _ = procSetCursorPos.Call(uintptr(x), uintptr(y))
	time.Sleep(40 * time.Millisecond)

	downFlag, upFlag := uint32(mouseLeftDown), uint32(mouseLeftUp)
	if rightClick {
		downFlag, upFlag = mouseRightDown, mouseRightUp
	}
	sendMouseFlags(downFlag)
	time.Sleep(25 * time.Millisecond)
	sendMouseFlags(upFlag)
	if doubleClick {
		time.Sleep(55 * time.Millisecond)
		sendMouseFlags(downFlag)
		time.Sleep(25 * time.Millisecond)
		sendMouseFlags(upFlag)
	}
	return x, y, nil
}

// ScrollAt scrolls the mouse wheel (delta > 0 scrolls up, delta < 0 scrolls down) at normalized coords.
func ScrollAt(hwnd uintptr, normX, normY float64, wheelDelta int32) error {
	x, y, err := resolvePoint(hwnd, normX, normY)
	if err != nil {
		return err
	}
	_, _, _ = procSetCursorPos.Call(uintptr(x), uintptr(y))
	var inp winInput
	inp.Type = inputMouse
	mi := mouseInput{MouseData: uint32(wheelDelta), DwFlags: mouseWheel}
	copy(inp.Data[:], unsafe.Slice((*byte)(unsafe.Pointer(&mi)), unsafe.Sizeof(mi)))
	_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&inp)), unsafe.Sizeof(inp))
	return nil
}

// TypeText sends Unicode text via Win32 SendInput (KEYEVENTF_UNICODE).
func TypeText(hwnd uintptr, text string) {
	if hwnd != 0 {
		FocusWindow(hwnd)
	}
	for _, r := range text {
		var down, up winInput
		down.Type = inputKeyboard
		kd := keybdInput{WScan: uint16(r), DwFlags: keyEventUnicode}
		copy(down.Data[:], unsafe.Slice((*byte)(unsafe.Pointer(&kd)), unsafe.Sizeof(kd)))

		up.Type = inputKeyboard
		ku := keybdInput{WScan: uint16(r), DwFlags: keyEventUnicode | keyEventKeyUp}
		copy(up.Data[:], unsafe.Slice((*byte)(unsafe.Pointer(&ku)), unsafe.Sizeof(ku)))

		inputs := [2]winInput{down, up}
		_, _, _ = procSendInput.Call(2, uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(down))
	}
}

// SendHotkey sends a keyboard shortcut combo such as "Ctrl+S", "Ctrl+O", "F5", "Enter", "Escape", "Alt+F4".
func SendHotkey(hwnd uintptr, combo string) error {
	if hwnd != 0 {
		FocusWindow(hwnd)
	}
	parts := strings.Split(combo, "+")
	var vks []uint16
	for _, raw := range parts {
		vk, ok := parseVK(strings.TrimSpace(raw))
		if !ok {
			return fmt.Errorf("unknown key %q in combo %q", raw, combo)
		}
		vks = append(vks, vk)
	}
	// Press all down
	for _, vk := range vks {
		sendVK(vk, false)
	}
	time.Sleep(35 * time.Millisecond)
	// Release in reverse order
	for i := len(vks) - 1; i >= 0; i-- {
		sendVK(vks[i], true)
	}
	return nil
}

func resolvePoint(hwnd uintptr, normX, normY float64) (int32, int32, error) {
	if hwnd != 0 {
		var rc winRect
		r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		if r == 0 || rc.Right <= rc.Left || rc.Bottom <= rc.Top {
			return 0, 0, fmt.Errorf("invalid window bounds for HWND 0x%X", hwnd)
		}
		x := rc.Left + int32(float64(rc.Right-rc.Left)*normX)
		y := rc.Top + int32(float64(rc.Bottom-rc.Top)*normY)
		return x, y, nil
	}
	sw, _, _ := procGetSystemMetrics.Call(smCXScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCYScreen)
	return int32(float64(sw) * normX), int32(float64(sh) * normY), nil
}

func sendMouseFlags(flags uint32) {
	var inp winInput
	inp.Type = inputMouse
	mi := mouseInput{DwFlags: flags}
	copy(inp.Data[:], unsafe.Slice((*byte)(unsafe.Pointer(&mi)), unsafe.Sizeof(mi)))
	_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&inp)), unsafe.Sizeof(inp))
}

func sendVK(vk uint16, up bool) {
	var inp winInput
	inp.Type = inputKeyboard
	flags := uint32(0)
	if up {
		flags = keyEventKeyUp
	}
	ki := keybdInput{WVk: vk, DwFlags: flags}
	copy(inp.Data[:], unsafe.Slice((*byte)(unsafe.Pointer(&ki)), unsafe.Sizeof(ki)))
	_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&inp)), unsafe.Sizeof(inp))
}

func parseVK(name string) (uint16, bool) {
	up := strings.ToUpper(name)
	if len(up) == 1 {
		ch := up[0]
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			return uint16(ch), true
		}
	}
	table := map[string]uint16{
		"CTRL": 0x11, "CONTROL": 0x11,
		"SHIFT": 0x10,
		"ALT":   0x12,
		"WIN":   0x5B,
		"ENTER": 0x0D, "RETURN": 0x0D,
		"ESC": 0x1B, "ESCAPE": 0x1B,
		"TAB":       0x09,
		"SPACE":     0x20,
		"BACKSPACE": 0x08,
		"DELETE":    0x2E, "DEL": 0x2E,
		"LEFT": 0x25, "UP": 0x26, "RIGHT": 0x27, "DOWN": 0x28,
		"F1": 0x70, "F2": 0x71, "F3": 0x72, "F4": 0x73, "F5": 0x74, "F6": 0x75,
		"F7": 0x76, "F8": 0x77, "F9": 0x78, "F10": 0x79, "F11": 0x7A, "F12": 0x7B,
	}
	vk, ok := table[up]
	return vk, ok
}

func findProcessIDsByName(targetLower string) ([]uint32, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	var pids []uint32
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil, err
	}
	for {
		exeName := strings.ToLower(windows.UTF16ToString(pe.ExeFile[:]))
		if exeName == targetLower {
			pids = append(pids, pe.ProcessID)
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return pids, nil
}
