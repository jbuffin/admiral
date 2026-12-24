package main

import (
	"fmt"
	"os"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func terminal(commands, report string) {
	// Held by the reader, or the collector closes the console's handle once os.Stdin is replaced.
	keys := os.Stdin
	in, out := windows.Handle(keys.Fd()), windows.Handle(os.Stdout.Fd())
	// Every byte as it arrives, unechoed, Ctrl+C included.
	mode(in, windows.ENABLE_PROCESSED_INPUT|windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT, windows.ENABLE_VIRTUAL_TERMINAL_INPUT|windows.ENABLE_WINDOW_INPUT)
	mode(out, windows.DISABLE_NEWLINE_AUTO_RETURN, windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_WRAP_AT_EOL_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	size := func() string {
		var i windows.ConsoleScreenBufferInfo
		check(windows.GetConsoleScreenBufferInfo(out, &i))
		return fmt.Sprintf("%dx%d", i.Window.Right-i.Window.Left+1, i.Window.Bottom-i.Window.Top+1)
	}
	read, write, err := os.Pipe()
	check(err)
	os.Stdin = read
	winch := make(chan os.Signal, 1)
	// The size is read before the pane says it is ready, so no resize can come first.
	go console(keys, write, size(), size, winch)
	p := &tty{eol: "\r\n", size: size}
	p.serve(commands, report, winch)
}

func mode(h windows.Handle, off, on uint32) {
	var m uint32
	check(windows.GetConsoleMode(h, &m))
	check(windows.SetConsoleMode(h, m&^off|on))
}

// keyRecord is an INPUT_RECORD read as a key event.
type keyRecord struct {
	kind                    uint16
	_                       uint16
	down                    int32
	repeat, key, scan, char uint16
	state                   uint32
}

const (
	keyEvent  = 1
	sizeEvent = 4
)

// typed says whether the record carries a character, NUL included.
func (r keyRecord) typed() bool {
	const alt, space, two, ctrlHeld = 0x12, 0x20, 0x32, 0x04 | 0x08
	switch {
	case r.down == 0:
		// A character entered with Alt held arrives as Alt comes up.
		return r.key == alt && r.char != 0
	case r.char != 0:
		return true
	default:
		return r.key == 0 || r.state&ctrlHeld != 0 && (r.key == space || r.key == two)
	}
}

var readConsoleInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")

// console reads input records, which alone give typed characters and resizes without asking over and over.
func console(keys, to *os.File, last string, size func() string, winch chan<- os.Signal) {
	in := windows.Handle(keys.Fd())
	var pending []uint16
	records := make([]keyRecord, 512)
	for {
		var n uint32
		if ok, _, err := readConsoleInput.Call(uintptr(in), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&n))); ok == 0 {
			check(err)
		}
		for _, r := range records[:n] {
			switch {
			case r.kind == sizeEvent:
				if now := size(); now != last {
					last = now
					winch <- os.Interrupt
				}
			case r.kind == keyEvent && r.typed():
				for range max(r.repeat, 1) {
					pending = append(pending, r.char)
				}
			}
		}
		// Half a surrogate pair waits for the rest.
		whole := len(pending)
		if whole > 0 && pending[whole-1] >= 0xd800 && pending[whole-1] < 0xdc00 {
			whole--
		}
		_, err := to.WriteString(string(utf16.Decode(pending[:whole])))
		check(err)
		pending = append(pending[:0], pending[whole:]...)
	}
}
