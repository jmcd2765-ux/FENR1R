package win

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	enumWindows      = user32.NewProc("EnumWindows")
	isVisible        = user32.NewProc("IsWindowVisible")
	getText          = user32.NewProc("GetWindowTextW")
	getForeground    = user32.NewProc("GetForegroundWindow")
	getWindowLong    = user32.NewProc("GetWindowLongPtrW")
	getThreadProcess = user32.NewProc("GetWindowThreadProcessId")
	setForeground    = user32.NewProc("SetForegroundWindow")
)

func describe(h uintptr) (Window, bool) {
	var b [256]uint16
	n, _, _ := getText.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	w := Window{Title: windows.UTF16ToString(b[:n])}
	getThreadProcess.Call(h, uintptr(unsafe.Pointer(&w.PID)))
	if w.PID == 0 {
		return w, false
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, w.PID)
	if err != nil {
		return w, true
	}
	defer windows.CloseHandle(p)
	var path [1024]uint16
	size := uint32(len(path))
	if windows.QueryFullProcessImageName(p, 0, &path[0], &size) == nil {
		w.Path = windows.UTF16ToString(path[:size])
		w.Exe = filepath.Base(w.Path)
	}
	return w, true
}

var enumCallback = syscall.NewCallback(func(h, arg uintptr) uintptr {
	list := *(**[]Window)(unsafe.Pointer(&arg))
	if v, _, _ := isVisible.Call(h); v == 0 {
		return 1
	}
	const exStyle, toolWindow = ^uintptr(19), 0x80 // GWL_EXSTYLE is -20
	if s, _, _ := getWindowLong.Call(h, exStyle); s&toolWindow != 0 {
		return 1
	}
	if w, ok := describe(h); ok && w.Title != "" && w.Exe != "" && int(w.PID) != os.Getpid() {
		*list = append(*list, w)
	}
	return 1
})

// Windows lists open programs, for choosing which one is the game.
func Windows() []Window {
	list := []Window{}
	enumWindows.Call(enumCallback, uintptr(unsafe.Pointer(&list)))
	seen := map[string]bool{"explorer.exe": true, "textinputhost.exe": true, "applicationframehost.exe": true, "systemsettings.exe": true}
	out := list[:0]
	for _, w := range list {
		if k := strings.ToLower(w.Exe); !seen[k] {
			seen[k] = true
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	return out
}

// Foreground returns the window the user is in.
func Foreground() (Window, bool) {
	h, _, _ := getForeground.Call()
	if h == 0 {
		return Window{}, false
	}
	return describe(h)
}

// Message shows a message box.
func Message(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND)
}

func appPath(exe string) string {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`+exe, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		p, _, err := k.GetStringValue("")
		k.Close()
		if p = strings.Trim(p, `"`); err == nil && p != "" {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// OpenPanel shows the control panel in its own window using Edge or Chrome, or in
// the default browser if neither is installed.
func OpenPanel(url string) error {
	for _, exe := range []string{"msedge.exe", "chrome.exe", "brave.exe"} {
		if p := appPath(exe); p != "" {
			if exec.Command(p, "--app="+url, "--window-size=1080,900").Start() == nil {
				return nil
			}
		}
	}
	u, _ := windows.UTF16PtrFromString(url)
	open, _ := windows.UTF16PtrFromString("open")
	return windows.ShellExecute(0, open, u, nil, nil, windows.SW_SHOWNORMAL)
}

// Single makes sure only one copy runs.
func Single(name string) (func(), bool) {
	n, _ := windows.UTF16PtrFromString(`Local\` + name)
	h, err := windows.CreateMutex(nil, false, n)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return func() {}, false
	}
	return func() { windows.CloseHandle(h) }, true
}

// DataDir is where settings are kept.
func DataDir() string {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		d, _ = os.UserConfigDir()
	}
	return filepath.Join(d, "Fenr1r-Game")
}

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func take(b windows.DataBlob) []byte {
	out := append([]byte(nil), unsafe.Slice(b.Data, b.Size)...)
	windows.LocalFree(windows.Handle(unsafe.Pointer(b.Data)))
	return out
}

var entropy = []byte("Fenr1r Game Control v1")

// Seal encrypts with a key that belongs to this Windows account.
func Seal(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(b), nil, blob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return take(out), nil
}

// Unseal reverses Seal.
func Unseal(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(b), nil, blob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return take(out), nil
}
