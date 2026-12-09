// Tests that a restarted Admiral listens where the open page expects it.
package main

import (
	"slices"
	"testing"
)

func TestRestartArgsPutsTheBoundAddressWhereAPortZeroWas(t *testing.T) {
	const bound = "127.0.0.1:52341"
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"two arguments", []string{"admiral", "--listen", "127.0.0.1:0"}, []string{"admiral", "--listen", bound}},
		{"one argument", []string{"admiral", "--listen=127.0.0.1:0"}, []string{"admiral", "--listen=" + bound}},
		{"single dash", []string{"admiral", "-listen", "127.0.0.1:0"}, []string{"admiral", "-listen", bound}},
		{"single dash and equals", []string{"admiral", "-listen=127.0.0.1:0"}, []string{"admiral", "-listen=" + bound}},
		{"other arguments stay", []string{"admiral", "--home", "/h", "--listen", "127.0.0.1:0", "--quiet"}, []string{"admiral", "--home", "/h", "--listen", bound, "--quiet"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := slices.Clone(c.args)
			if got := restartArgs(in, bound); !slices.Equal(got, c.want) {
				t.Fatalf("restartArgs(%q) = %q, want %q", c.args, got, c.want)
			}
			if !slices.Equal(in, c.args) {
				t.Fatalf("restartArgs changed its input: %q", in)
			}
		})
	}
}

func TestRestartArgsLeavesAFixedPortAndAMissingListenAlone(t *testing.T) {
	for _, args := range [][]string{
		{"admiral", "--listen", "127.0.0.1:7420"},
		{"admiral", "--listen=0.0.0.0:7420"},
		{"admiral"},
		{"admiral", "--home", "/h"},
	} {
		if got := restartArgs(args, "127.0.0.1:52341"); !slices.Equal(got, args) {
			t.Fatalf("restartArgs(%q) = %q, want it unchanged", args, got)
		}
	}
}
