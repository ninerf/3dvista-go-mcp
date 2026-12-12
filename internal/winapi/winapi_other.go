//go:build !windows

package winapi

import "fmt"

// WindowInfo describes a native Win32 top-level window (stub on non-Windows hosts).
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

var errUnsupportedOS = fmt.Errorf("Win32 desktop automation is only supported on Windows")

// Get3DVistaStatus is unsupported on non-Windows hosts.
func Get3DVistaStatus() (AppProcessStatus, error) {
	return AppProcessStatus{}, errUnsupportedOS
}

// EnumTopWindows is unsupported on non-Windows hosts.
func EnumTopWindows(visibleOnly bool) []WindowInfo {
	return nil
}

// LaunchApp is unsupported on non-Windows hosts.
func LaunchApp(appExe string, vtpPath string) (int, error) {
	return 0, errUnsupportedOS
}

// FocusWindow is a no-op on non-Windows hosts.
func FocusWindow(hwnd uintptr) {}

// CaptureWindow is unsupported on non-Windows hosts.
func CaptureWindow(hwnd uintptr, asJPEG bool) ([]byte, int, int, error) {
	return nil, 0, 0, errUnsupportedOS
}

// ClickNormalized is unsupported on non-Windows hosts.
func ClickNormalized(hwnd uintptr, normX, normY float64, rightClick, doubleClick bool) (int32, int32, error) {
	return 0, 0, errUnsupportedOS
}

// ScrollAt is unsupported on non-Windows hosts.
func ScrollAt(hwnd uintptr, normX, normY float64, wheelDelta int32) error {
	return errUnsupportedOS
}

// TypeText is a no-op on non-Windows hosts.
func TypeText(hwnd uintptr, text string) {}

// SendHotkey is unsupported on non-Windows hosts.
func SendHotkey(hwnd uintptr, combo string) error {
	return errUnsupportedOS
}
