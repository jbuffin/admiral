//go:build darwin || linux

package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type tty struct {
	report   *os.File
	counting bool
	count    int
	// unfocused starts false, as a harness assumes it is focused until it is told otherwise.
	unfocused bool
	held      bool // a ring waits for focus-out
	tail      []byte
}

// terminal runs each complete line of commands once and appends to report: "ready", "in <hex>", "held", "winch CxR" and "size <id> CxR".
func terminal(commands, report string) {
	raw()
	f, err := os.OpenFile(report, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	check(err)
	p := &tty{report: f}
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	in := make(chan []byte)
	go func() {
		for {
			b := make([]byte, 4096)
			n, err := os.Stdin.Read(b)
			if err != nil {
				return
			}
			in <- b[:n]
		}
	}()
	p.say("ready")
	tick := time.NewTicker(5 * time.Millisecond)
	done := 0
	for {
		select {
		case b := <-in:
			p.got(b)
		case <-winch:
			p.say("winch " + size())
		case <-tick.C:
			body, _ := os.ReadFile(commands)
			for {
				line, _, whole := bytes.Cut(body[done:], []byte("\n"))
				if !whole {
					break
				}
				done += len(line) + 1
				p.run(string(line))
			}
			if p.counting {
				var next strings.Builder
				for range 4 {
					p.count++
					fmt.Fprintf(&next, "<%d>", p.count)
				}
				write(next.String()) // no newlines: rows wrap, so no cut of the stream can fall inside a line ending
			}
		}
	}
}

func (p *tty) run(line string) {
	what, arg, _ := strings.Cut(line, " ")
	switch what {
	case "print":
		write(strings.ReplaceAll(arg, `\e`, "\x1b"))
	case "lines":
		n, err := strconv.Atoi(arg)
		check(err)
		var rows strings.Builder
		for i := range n {
			fmt.Fprintf(&rows, "<row %d>\n", i+1)
		}
		write(rows.String())
	case "set":
		write("\x1b[?" + arg + "h<set " + arg + ">\r\n") // the marker shows the host has read the mode
	case "count":
		p.counting = true
	case "stop":
		p.counting = false
		write("<end>")
	case "ring":
		write("\a")
	case "notify": // as a harness does: ring only while unfocused
		if p.unfocused {
			write("\a")
		} else {
			p.held = true
			p.say("held")
		}
	case "size":
		p.say("size " + arg + " " + size())
	case "exit":
		status, err := strconv.Atoi(arg)
		check(err)
		os.Exit(status)
	default:
		check(fmt.Errorf("unknown command %q", line))
	}
}

func (p *tty) got(b []byte) {
	p.say("in " + hex.EncodeToString(b))
	seen := append(p.tail, b...)
	if in, out := bytes.LastIndex(seen, []byte("\x1b[I")), bytes.LastIndex(seen, []byte("\x1b[O")); in >= 0 || out >= 0 {
		p.unfocused = out > in
	}
	p.tail = bytes.Clone(seen[max(0, len(seen)-2):])
	if p.unfocused && p.held {
		p.held = false
		write("\a")
	}
}

func (p *tty) say(line string) {
	_, err := p.report.WriteString(line + "\n")
	check(err)
}

func write(s string) {
	_, err := os.Stdout.WriteString(s)
	check(err)
}

// raw hands every byte over as it arrives, unechoed, and keeps what was typed before it.
func raw() {
	t, err := unix.IoctlGetTermios(0, getTermios)
	check(err)
	t.Iflag &^= unix.ICRNL | unix.INLCR | unix.IGNCR | unix.IXON | unix.ISTRIP
	t.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	check(unix.IoctlSetTermios(0, setTermios, t))
}

func size() string {
	w, err := unix.IoctlGetWinsize(0, unix.TIOCGWINSZ)
	check(err)
	return fmt.Sprintf("%dx%d", w.Col, w.Row)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "panebot:", err)
		os.Exit(2)
	}
}
