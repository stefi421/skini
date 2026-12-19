package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	pGetForeground = user32.NewProc("GetForegroundWindow")
	pMessageBox    = user32.NewProc("MessageBoxW")
	pOpenClip      = user32.NewProc("OpenClipboard")
	pCloseClip     = user32.NewProc("CloseClipboard")
	pGetClip       = user32.NewProc("GetClipboardData")
	pGlobalLock    = kernel32.NewProc("GlobalLock")
	pGlobalUnlock  = kernel32.NewProc("GlobalUnlock")
	pMoveMemory    = kernel32.NewProc("RtlMoveMemory")
	pLstrlen       = kernel32.NewProc("lstrlenW")
	pKnownFolder   = shell32.NewProc("SHGetKnownFolderPath")
	pCoInit        = ole32.NewProc("CoInitializeEx")
	pCoUninit      = ole32.NewProc("CoUninitialize")
	pCoCreate      = ole32.NewProc("CoCreateInstance")
	pCoFree        = ole32.NewProc("CoTaskMemFree")
)

func command(n string, a ...string) *exec.Cmd {
	c := exec.Command(n, a...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // bez crnog prozora
	return c
}
func killTree(pid int) { _ = command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run() }

// readWide kopira UTF-16 tekst sa adrese koju je vratio Windows.
func readWide(p uintptr, max int) string {
	if p == 0 {
		return ""
	}
	n, _, _ := pLstrlen.Call(p)
	if int(n) > max {
		n = uintptr(max)
	}
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n)
	pMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), p, n*2)
	return syscall.UTF16ToString(buf)
}

var folderIDs = map[string]syscall.GUID{
	"downloads": {Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}},
	"desktop":   {Data1: 0xB4BFCC3A, Data2: 0xDB2C, Data3: 0x424C, Data4: [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}},
	"videos":    {Data1: 0x18989B1D, Data2: 0x99B5, Data3: 0x455B, Data4: [8]byte{0x84, 0x1C, 0xAB, 0x7C, 0x74, 0xE4, 0xDD, 0xFC}},
	"music":     {Data1: 0x4BD8D571, Data2: 0x6D19, Data3: 0x48D3, Data4: [8]byte{0xBE, 0x97, 0x42, 0x22, 0x20, 0x08, 0x0E, 0x43}},
}

func knownFolder(k string) string {
	id := folderIDs[k]
	var p uintptr
	if hr, _, _ := pKnownFolder.Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&p))); hr == 0 && p != 0 {
		defer pCoFree.Call(p)
		return readWide(p, 4096)
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, map[string]string{"downloads": "Downloads", "desktop": "Desktop", "videos": "Videos", "music": "Music"}[k])
}

func alert(s string) {
	t, _ := syscall.UTF16PtrFromString(s)
	c, _ := syscall.UTF16PtrFromString("Skini")
	pMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x10)
}

func clipboardText() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for i := 0; ; i++ {
		if ok, _, _ := pOpenClip.Call(0); ok != 0 {
			break
		}
		if i == 10 {
			return ""
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer pCloseClip.Call()
	h, _, _ := pGetClip.Call(13) // CF_UNICODETEXT
	if h == 0 {
		return ""
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer pGlobalUnlock.Call(h)
	return readWide(p, 20000)
}

type comObj struct{ vtbl *[40]uintptr }

func (o *comObj) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

// pickFolder otvara pravi Windows prozor za izbor fascikle.
func pickFolder() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	owner, _, _ := pGetForeground.Call()
	if hr, _, _ := pCoInit.Call(0, 2|4); int32(hr) >= 0 {
		defer pCoUninit.Call()
	}
	clsid := syscall.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iid := syscall.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	var d *comObj
	if hr, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&d))); hr != 0 || d == nil {
		return "", errors.New("Windows didn't allow it")
	}
	defer d.call(2)
	var opts uint32
	d.call(10, uintptr(unsafe.Pointer(&opts)))
	d.call(9, uintptr(opts|0x20|0x40)) // samo fascikle sa diska
	title, _ := syscall.UTF16PtrFromString("Where should downloads go?")
	d.call(17, uintptr(unsafe.Pointer(title)))
	if d.call(3, owner) != 0 {
		return "", nil // odustao
	}
	var item *comObj
	if d.call(20, uintptr(unsafe.Pointer(&item))) != 0 || item == nil {
		return "", errors.New("the folder couldn't be read")
	}
	defer item.call(2)
	var p uintptr
	if item.call(5, 0x80058000, uintptr(unsafe.Pointer(&p))) != 0 || p == 0 {
		return "", errors.New("that isn't a folder on this PC")
	}
	defer pCoFree.Call(p)
	return readWide(p, 32000), nil
}

func showInFolder(p string) error {
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + p + `"`}
	return c.Start()
}

func openFile(p string) error {
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe "` + p + `"`}
	return c.Start()
}

func hide(p string) {
	if u, err := syscall.UTF16PtrFromString(p); err == nil {
		_ = syscall.SetFileAttributes(u, syscall.FILE_ATTRIBUTE_HIDDEN)
	}
}

// openWindow koristi Edge, koji svaki Windows 10 i 11 već ima, kao prozor bez kartica i adrese.
func openWindow(url, dir string) (*exec.Cmd, error) {
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		for _, rel := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
			base := os.Getenv(env)
			if base == "" || !exists(filepath.Join(base, rel)) {
				continue
			}
			c := exec.Command(filepath.Join(base, rel), "--app="+url, "--user-data-dir="+filepath.Join(dir, "prozor"),
				"--window-size=1120,820", "--no-first-run", "--no-default-browser-check", "--disable-background-mode", "--disable-sync", "--disable-extensions")
			if c.Start() == nil {
				return c, nil
			}
		}
	}
	c := command("rundll32", "url.dll,FileProtocolHandler", url)
	return c, c.Start()
}
