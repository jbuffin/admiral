//go:build windows

package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	k32                       = syscall.NewLazyDLL("kernel32.dll")
	procSetFileInformation    = k32.NewProc("SetFileInformationByHandle")
	procCreateFileMapping     = k32.NewProc("CreateFileMappingW")
	procMapViewOfFile         = k32.NewProc("MapViewOfFile")
	procGetVolumeInformationW = k32.NewProc("GetVolumeInformationW")
)

const (
	fileRenameInfoEx         = 22 // FILE_INFO_BY_HANDLE_CLASS FileRenameInfoEx
	fileRenameInfo           = 3
	flagReplaceIfExists      = 0x1
	flagPosixSemantics       = 0x2
	shareRead                = 0x1
	shareWrite               = 0x2
	shareDelete              = 0x4
	accessDelete             = 0x00010000
	genericRead              = 0x80000000
	openExisting             = 3
	fileAttributeNormal      = 0x80
	pageReadonly             = 0x02
	fileMapRead              = 0x04
)

// Holder: opens path the given way and keeps it open until stdin closes.
func hold(mode, path string) {
	p, _ := syscall.UTF16PtrFromString(path)
	var h syscall.Handle
	var err error
	switch mode {
	case "go-os-open":
		f, e := os.Open(path)
		err = e
		if f != nil {
			defer f.Close()
		}
	case "share-rwd":
		h, err = syscall.CreateFile(p, genericRead, shareRead|shareWrite|shareDelete, nil, openExisting, fileAttributeNormal, 0)
	case "share-read-only":
		h, err = syscall.CreateFile(p, genericRead, shareRead, nil, openExisting, fileAttributeNormal, 0)
	case "mapped-share-rwd":
		h, err = syscall.CreateFile(p, genericRead, shareRead|shareWrite|shareDelete, nil, openExisting, fileAttributeNormal, 0)
		if err == nil {
			m, _, e := procCreateFileMapping.Call(uintptr(h), 0, pageReadonly, 0, 0, 0)
			if m == 0 {
				err = e
			} else if v, _, e := procMapViewOfFile.Call(m, fileMapRead, 0, 0, 0); v == 0 {
				err = e
			}
		}
	default:
		err = fmt.Errorf("unknown mode %s", mode)
	}
	if err != nil {
		fmt.Println("holderr", err)
		return
	}
	_ = h
	fmt.Println("ready")
	bufio.NewReader(os.Stdin).ReadString('\n')
}

func posixRename(from, to string, flags uint32) error {
	fp, _ := syscall.UTF16PtrFromString(from)
	h, err := syscall.CreateFile(fp, accessDelete|syscall.SYNCHRONIZE, shareRead|shareWrite|shareDelete, nil, openExisting, fileAttributeNormal, 0)
	if err != nil {
		return fmt.Errorf("open source: %w", err)
	}
	defer syscall.CloseHandle(h)
	name, _ := syscall.UTF16FromString(to)
	name = name[:len(name)-1]
	// FILE_RENAME_INFO on 64-bit: Flags(4) pad(4) RootDirectory(8) FileNameLength(4) FileName[]
	buf := make([]byte, 20+len(name)*2+2)
	binary.LittleEndian.PutUint32(buf[0:], flags)
	binary.LittleEndian.PutUint32(buf[16:], uint32(len(name)*2))
	for i, c := range name {
		binary.LittleEndian.PutUint16(buf[20+i*2:], c)
	}
	r, _, e := procSetFileInformation.Call(uintptr(h), fileRenameInfoEx, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return e
	}
	return nil
}

var methods = map[string]func(dir, from, to string) error{
	"os.Rename (MoveFileEx REPLACE_EXISTING)": func(_, from, to string) error { return os.Rename(from, to) },
	"FileRenameInfoEx REPLACE|POSIX": func(_, from, to string) error {
		return posixRename(from, to, flagReplaceIfExists|flagPosixSemantics)
	},
	"FileRenameInfoEx REPLACE only": func(_, from, to string) error { return posixRename(from, to, flagReplaceIfExists) },
	"os.Root.Rename": func(dir, from, to string) error {
		r, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer r.Close()
		return r.Rename(filepath.Base(from), filepath.Base(to))
	},
}
var methodOrder = []string{"os.Rename (MoveFileEx REPLACE_EXISTING)", "FileRenameInfoEx REPLACE|POSIX", "FileRenameInfoEx REPLACE only", "os.Root.Rename"}
var modes = []string{"none", "go-os-open", "share-rwd", "share-read-only", "mapped-share-rwd", "pwsh-FileShare.ReadWrite", "pwsh-FileShare.ReadWriteDelete"}

func startHolder(mode, path string) (func() string, error) {
	if mode == "none" {
		return func() string { return "" }, nil
	}
	var cmd *exec.Cmd
	if strings.HasPrefix(mode, "pwsh-") {
		share := strings.TrimPrefix(mode, "pwsh-FileShare.")
		if share == "ReadWriteDelete" {
			share = "ReadWrite, Delete"
		}
		script := fmt.Sprintf("$f=[IO.File]::Open('%s','Open','Read','%s'); 'ready'; [Console]::In.ReadLine() | Out-Null; $f.Close()", path, share)
		cmd = exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	} else {
		self, _ := os.Executable()
		cmd = exec.Command(self, "hold", mode, path)
	}
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	if strings.TrimSpace(line) != "ready" {
		cmd.Process.Kill()
		return nil, fmt.Errorf("holder: %q", line)
	}
	return func() string {
		in.Close()
		cmd.Wait()
		return ""
	}, nil
}

func fsName(path string) string {
	root := filepath.VolumeName(path) + `\`
	rp, _ := syscall.UTF16PtrFromString(root)
	buf := make([]uint16, 64)
	procGetVolumeInformationW.Call(uintptr(unsafe.Pointer(rp)), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&buf[0])), 64)
	return syscall.UTF16ToString(buf)
}

func main() {
	if len(os.Args) == 4 && os.Args[1] == "hold" {
		hold(os.Args[2], os.Args[3])
		return
	}
	base := os.Args[1]
	os.MkdirAll(base, 0o755)
	fmt.Printf("go=%s arch=%s fs(%s)=%s\n", runtime.Version(), runtime.GOARCH, base, fsName(base))
	fmt.Println("| holder | method | result | content at target after | target after holder closed |")
	fmt.Println("|---|---|---|---|---|")
	for _, mode := range modes {
		for i, m := range methodOrder {
			dir := filepath.Join(base, fmt.Sprintf("%s-%d", mode, i))
			os.RemoveAll(dir)
			os.MkdirAll(dir, 0o755)
			target := filepath.Join(dir, "state.json")
			tmp := filepath.Join(dir, "state.json.tmp")
			os.WriteFile(target, []byte("old"), 0o644)
			os.WriteFile(tmp, []byte("new"), 0o644)
			release, err := startHolder(mode, target)
			if err != nil {
				fmt.Printf("| %s | %s | holder failed: %v | | |\n", mode, m, err)
				continue
			}
			start := time.Now()
			rerr := methods[m](dir, tmp, target)
			el := time.Since(start)
			got, gerr := os.ReadFile(target)
			res := "ok"
			if rerr != nil {
				res = fmt.Sprintf("FAIL: %v (errno %d)", rerr, errnoOf(rerr))
			}
			after := string(got)
			if gerr != nil {
				after = "read err: " + gerr.Error()
			}
			release()
			got2, _ := os.ReadFile(target)
			entries, _ := os.ReadDir(dir)
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			fmt.Printf("| %s | %s | %s (%s) | %s | %s; dir=%v |\n", mode, m, res, el.Round(time.Millisecond), after, got2, names)
		}
	}
}

func errnoOf(err error) int {
	for err != nil {
		if e, ok := err.(syscall.Errno); ok {
			return int(e)
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return -1
		}
		err = u.Unwrap()
	}
	return -1
}
