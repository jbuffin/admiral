// Temporary: records what ConPTY does with the bytes the conformance suite depends on. It never fails.
package conpty_test

import (
	"bytes"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/conpty"
)

const (
	probeRole    = "CONPTY_PROBE_ROLE"
	probePayload = "CONPTY_PROBE_PAYLOAD"
	probeReport  = "CONPTY_PROBE_REPORT"
	probeBegin   = "<<begin>>"
	probeEnd     = "<<end>>"
	probeDone    = "ZZQQ"
)

// The child runs from init, so TestMain needs no change.
func init() {
	role := os.Getenv(probeRole)
	if role == "" {
		return
	}
	in, _ := windows.GetStdHandle(windows.STD_INPUT_HANDLE)
	out, _ := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	var mode uint32
	_ = windows.GetConsoleMode(out, &mode)
	note := func(what string, err error) {
		if err != nil {
			_, _ = os.Stderr.WriteString("probe: " + what + ": " + err.Error() + "\r\n")
		}
	}
	note("output mode", windows.SetConsoleMode(out, mode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.DISABLE_NEWLINE_AUTO_RETURN))
	note("input mode", windows.SetConsoleMode(in, windows.ENABLE_VIRTUAL_TERMINAL_INPUT))
	note("output code page", windows.SetConsoleOutputCP(65001))
	note("input code page", windows.SetConsoleCP(65001))
	write := func(s string) {
		var n uint32
		note("write", windows.WriteFile(out, []byte(s), &n, nil))
	}
	// Hex, since a variable cannot hold a NUL.
	payload, err := hex.DecodeString(os.Getenv(probePayload))
	note("payload", err)
	if role == "output" {
		write(probeBegin)
		write(string(payload))
		write(probeEnd)
		os.Exit(0)
	}
	report, err := os.Create(os.Getenv(probeReport))
	if err != nil {
		os.Exit(1)
	}
	write(string(payload) + probeBegin)
	var got []byte
	chunk := make([]byte, 4096)
	for !bytes.Contains(got, []byte(probeDone)) {
		var n int
		if role == "stdin" {
			n, err = os.Stdin.Read(chunk)
		} else {
			var read uint32
			err = windows.ReadFile(in, chunk, &read, nil)
			n = int(read)
		}
		if err != nil {
			note("read", err)
			break
		}
		got = append(got, chunk[:n]...)
		_, _ = report.Write(chunk[:n])
	}
	os.Exit(0)
}

// probePane runs the child, writes input once it says it is ready, and gives all the pane printed.
func probePane(env []string, input string) (printed string, note string) {
	self, err := os.Executable()
	if err != nil {
		return "", err.Error()
	}
	p, err := conpty.Start(conpty.Config{Path: self, Args: []string{self}, Dir: os.TempDir(), Cols: 100, Rows: 30,
		Env: append([]string{"SystemRoot=" + os.Getenv("SystemRoot")}, env...)})
	if err != nil {
		return "", "Start: " + err.Error()
	}
	ready, all, ended := make(chan struct{}), make(chan string, 1), make(chan int, 1)
	failed := make(chan error, 1)
	go func() {
		var out bytes.Buffer
		chunk := make([]byte, 4096)
		told := false
		for {
			n, err := p.Read(chunk)
			out.Write(chunk[:n])
			if !told && bytes.Contains(out.Bytes(), []byte(probeBegin)) {
				told = true
				close(ready)
			}
			if err != nil {
				all <- out.String()
				return
			}
		}
	}()
	go func() { ended <- p.Wait() }()
	if input != "" {
		select {
		case <-ready:
			go func() {
				_, err := io.WriteString(p, input)
				failed <- err
			}()
		case <-time.After(5 * time.Second):
			note = "never ready; "
		}
	}
	bound := time.After(5 * time.Second)
	select {
	case status := <-ended:
		if status != 0 {
			note += "exit status not 0; "
		}
	case <-bound:
		note += "killed after 5 s; "
		_ = p.Kill()
		<-ended
	}
	select {
	case printed = <-all:
	case <-time.After(5 * time.Second):
		note += "the output never ended; "
		_ = p.Stop()
	}
	select {
	case err := <-failed:
		if err != nil {
			note += "write: " + err.Error()
		}
	default:
	}
	return printed, note
}

func clip(s string) string {
	if len(s) <= 600 {
		return s
	}
	return s[:400] + " ... " + s[len(s)-200:]
}

func TestProbeWhatConPTYDoes(t *testing.T) {
	major, minor, build := windows.RtlGetNtVersionNumbers()
	t.Logf("Windows %d.%d build %d", major, minor, build)
	end := time.Now().Add(60 * time.Second)
	spent := func() bool {
		if time.Now().Before(end) {
			return false
		}
		t.Log("the probe's time is spent: the rest did not run")
		return true
	}

	// output logs what comes out of the pseudoconsole for what the pane's program writes.
	output := func(name, payload string) {
		if spent() {
			return
		}
		printed, note := probePane([]string{probeRole + "=output", probePayload + "=" + hex.EncodeToString([]byte(payload))}, "")
		t.Logf("output %s: wrote %q, pane printed %q %s", name, payload, clip(printed), note)
	}
	// input logs what the pane's program reads for what the host writes, after it turned on modes.
	input := func(name, modes, sent string) {
		for _, reader := range []string{"readfile", "stdin"} {
			if spent() {
				return
			}
			report := filepath.Join(t.TempDir(), "read")
			printed, note := probePane([]string{probeRole + "=" + reader, probePayload + "=" + hex.EncodeToString([]byte(modes)), probeReport + "=" + report}, sent+probeDone)
			got, err := os.ReadFile(report)
			if err != nil {
				note += err.Error()
			}
			read := strings.TrimSuffix(string(got), probeDone)
			if read == sent {
				t.Logf("input %s (%s): %d bytes arrived unchanged; pane printed %q %s", name, reader, len(read), clip(printed), note)
				continue
			}
			same := 0
			for same < len(read) && same < len(sent) && read[same] == sent[same] {
				same++
			}
			t.Logf("input %s (%s): CHANGED, wrote %d bytes %q, read %d bytes %q, first difference at %d; pane printed %q %s",
				name, reader, len(sent), clip(sent), len(read), clip(string(got)), same, clip(printed), note)
		}
	}

	output("nothing (baseline)", "")
	output("mode 2004 on", "\x1b[?2004h")
	output("mode 1004 on", "\x1b[?1004h")
	output("mode 1049 on", "\x1b[?1049h")
	input("the suite's raw bytes", "", "\x1b[A\x00\xff;'\"$-é"+strings.Repeat("0123456789", 2000)+"end")
	input("paste with 2004 on", "\x1b[?2004h", "\x1b[200~hello pane\x1b[201~\r\x1b[200~one\ntwo\x1b[201~\r")
	input("paste with 2004 off", "", "\x1b[200~hello pane\x1b[201~\r")
	input("focus with 1004 on", "\x1b[?1004h", "\x1b[O\x1b[I\x1b[O")
	input("focus with 1004 off", "", "\x1b[O\x1b[I\x1b[O")

	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	input("every byte value", "", string(all))
	input("ASCII controls one by one", "", "\x01.\x02.\x03.\x04.\x08.\x09.\x0a.\x0d.\x11.\x13.\x1a.\x7f.\x1b.")
	input("UTF-8", "", "é€😀")
	input("dash text", "", "-t nowhere")
	input("arrows and keys", "", "\x1b[A\x1b[B\x1bOA\x1b[1;5C\x1b[3~\x1b\r\x1b[Z")
	input("replies to queries", "", "\x1b[?62;22c\x1b[12;40R")

	output("text", "plain")
	output("SGR", "\x1b[31mred\x1b[0m")
	output("BEL", "a\ab")
	output("bare LF", "a\nb")
	output("CR LF", "a\r\nb")
	output("tab", "a\tb")
	output("UTF-8", "é€")
	output("NUL and DEL", "a\x00\x7fb")
	output("mode 2004 on and off", "\x1b[?2004h\x1b[?2004l")
	output("mode 1004 on and off", "\x1b[?1004h\x1b[?1004l")
	output("mouse modes", "\x1b[?1000h\x1b[?1002h\x1b[?1006h")
	output("cursor hidden", "\x1b[?25l")
	output("keypad and cursor keys", "\x1b[?1h\x1b=")
	output("synchronized output", "\x1b[?2026hx\x1b[?2026l")
	output("kitty keyboard", "\x1b[>1u")
	output("OSC title", "\x1b]0;title\a")
	output("OSC 9 notification", "\x1b]9;note\a")
	output("OSC 8 link", "\x1b]8;;http://example.invalid\x1b\\link\x1b]8;;\x1b\\")
	output("device attributes query", "\x1b[c")
	output("cursor position query", "\x1b[6n")
}
