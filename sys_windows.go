package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	k32        = syscall.NewLazyDLL("kernel32.dll")
	pDrives    = k32.NewProc("GetLogicalDrives")
	pDriveType = k32.NewProc("GetDriveTypeW")
	pFree      = k32.NewProc("GetDiskFreeSpaceExW")
	pVolume    = k32.NewProc("GetVolumeInformationW")
	u32        = syscall.NewLazyDLL("user32.dll")
	pMsgBox    = u32.NewProc("MessageBoxW")
)

func hideWindow(c *exec.Cmd) {
	// CREATE_NO_WINDOW | IDLE_PRIORITY_CLASS : 작업과 렌더를 방해하지 않는다
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | 0x40}
}

func spaceOf(path string) (free, total uint64) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	pFree.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)), 0)
	return
}

func listMounts() (out []Mount) {
	sys := strings.ToUpper(os.Getenv("SystemDrive"))
	mask, _, _ := pDrives.Call()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		l := string(rune('A'+i)) + ":"
		path := l + `\`
		p, _ := syscall.UTF16PtrFromString(path)
		t, _, _ := pDriveType.Call(uintptr(unsafe.Pointer(p)))
		if (t != 2 && t != 3) || l == sys { // 이동식, 고정 디스크
			continue
		}
		var name, fs [261]uint16
		r, _, _ := pVolume.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&name[0])), 261, 0, 0, 0, uintptr(unsafe.Pointer(&fs[0])), 261)
		if r == 0 {
			continue
		}
		m := Mount{Path: path, Name: syscall.UTF16ToString(name[:]), FS: syscall.UTF16ToString(fs[:])}
		m.Free, m.Total = spaceOf(path)
		out = append(out, m)
	}
	return
}

func sameVolume(a, b string) bool {
	return strings.EqualFold(filepath.VolumeName(a), filepath.VolumeName(b))
}

// openUncached: 윈도우 캐시를 거치지 않고 디스크에서 직접 읽는다(검증용).
func openUncached(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0x20000000|0x08000000, 0)
	if err != nil {
		return os.Open(path)
	}
	return os.NewFile(uintptr(h), path), nil
}

func renderRunning() bool {
	c := exec.Command("tasklist", "/FO", "CSV", "/NH")
	hideWindow(c)
	o, err := c.Output()
	if err != nil {
		return false
	}
	s := strings.ToLower(string(o))
	for _, n := range []string{`"aerender.exe"`, `"3dsmaxcmd.exe"`, `"vray.exe"`} {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// openEdge: 자체 창을 띄울 수 없는 PC에서만 쓴다.
func openEdge(url, dir string) {
	for _, b := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		edge := filepath.Join(b, "Microsoft", "Edge", "Application", "msedge.exe")
		if _, err := os.Stat(edge); err == nil {
			if exec.Command(edge, "--app="+url, "--user-data-dir="+filepath.Join(dir, "window"), "--no-first-run", "--window-size=1240,820").Start() == nil {
				return
			}
		}
	}
	openPath(url)
}

func utf16p(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func openPath(p string) { exec.Command("rundll32", "url.dll,FileProtocolHandler", p).Start() }

func alert(msg string) {
	t, _ := syscall.UTF16PtrFromString("SID Backup")
	m, _ := syscall.UTF16PtrFromString(msg)
	pMsgBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x30)
}

// setBoot: 윈도우를 켤 때 함께 실행(트레이에만)
func setBoot(on bool) error {
	const key = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	args := []string{"delete", key, "/v", "SID Backup", "/f"}
	if on {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args = []string{"add", key, "/v", "SID Backup", "/t", "REG_SZ", "/d", `"` + exe + `" --tray`, "/f"}
	}
	c := exec.Command("reg", args...)
	hideWindow(c)
	if err := c.Run(); err != nil && on {
		return err
	}
	return nil
}

// drives: 폴더 찾기에 보여 줄 드라이브
func drives() (out []place) {
	mask, _, _ := pDrives.Call()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		l := string(rune('A'+i)) + ":"
		p, _ := syscall.UTF16PtrFromString(l + `\`)
		t, _, _ := pDriveType.Call(uintptr(unsafe.Pointer(p)))
		if t != 2 && t != 3 && t != 4 {
			continue
		}
		var name [261]uint16
		if t != 4 {
			if r, _, _ := pVolume.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&name[0])), 261, 0, 0, 0, 0, 0); r == 0 {
				continue
			}
		}
		n := syscall.UTF16ToString(name[:])
		if n == "" {
			n = "디스크"
		}
		out = append(out, place{n + " (" + l + ")", l + `\`})
	}
	return
}

func hiddenDir(st os.FileInfo) bool {
	d, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&6 != 0
}
