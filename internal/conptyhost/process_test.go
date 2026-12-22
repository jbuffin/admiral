// The plain Process against a real child, on every platform.
package conptyhost

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"testing"
)

const closesInput = "ADMIRAL_TEST_CLOSES_INPUT"

// Not a test: it is the child of the one below.
func TestChildThatClosesItsInput(t *testing.T) {
	if os.Getenv(closesInput) == "" {
		return
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	_ = os.Stdin.Close()
	fmt.Println("closed")
	<-stop
}

func TestWritingToAProgramThatClosedItsInputIsErrClosed(t *testing.T) {
	env := map[string]string{closesInput: "1", "SystemRoot": os.Getenv("SystemRoot")}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := spawnPlain(Command{Argv: []string{self, "-test.run=^TestChildThatClosesItsInput$"}, Dir: t.TempDir(), Env: env})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { defer close(ended); p.Wait() }()
	t.Cleanup(func() { _ = p.Kill(); <-ended })
	line, err := bufio.NewReader(p).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "closed" {
		t.Fatalf("the child said %q, %v", line, err)
	}
	if _, err := p.Write([]byte("into nothing")); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Write = %v, want os.ErrClosed", err)
	}
}
