//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

func terminal(commands, report string) {
	raw()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	p := &tty{eol: "\n", size: size}
	p.serve(commands, report, winch)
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
