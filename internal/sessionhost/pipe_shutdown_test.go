package sessionhost

import (
	"errors"
	"net"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// answering is a host of the given protocol that gives the request after hello the reply made of fields, or hangs up on nil.
func answering(t *testing.T, protocol int, fields wireMsg) (net.Conn, <-chan wireMsg) {
	t.Helper()
	got := make(chan wireMsg, 1)
	conn := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err != nil || writeMsg(host, hello(protocol)) != nil {
			return
		}
		m, err := readRequest(host)
		if err != nil {
			return
		}
		got <- m
		if fields == nil {
			_ = host.Close()
			return
		}
		fields["id"] = m["id"]
		_ = writeMsg(host, fields)
	})
	return conn, got
}

func TestAHostOlderThanTheMinimumIsStillToldToShutDown(t *testing.T) {
	conn, got := answering(t, minHostProtocol-1, wireMsg{})
	if err := ShutdownHost(t.Context(), conn, "1.2.3", true); err != nil {
		t.Fatalf("ShutdownHost = %v", err)
	}
	m := <-got
	if m["op"] != pipeproto.OpShutdown || m["only_if_empty"] != true {
		t.Errorf("the host was sent %v, want shutdown with only_if_empty", m)
	}
}

func TestAnUnconditionalShutdownCarriesNoCondition(t *testing.T) {
	conn, got := answering(t, 1, wireMsg{})
	if err := ShutdownHost(t.Context(), conn, "1.2.3", false); err != nil {
		t.Fatalf("ShutdownHost = %v", err)
	}
	if m := <-got; m["only_if_empty"] != nil {
		t.Errorf("the host was sent %v, want no only_if_empty", m)
	}
}

func TestShutdownNamesWhyAHostStayed(t *testing.T) {
	for name, tc := range map[string]struct {
		reply wireMsg
		want  error
	}{
		"it holds something":       {wireMsg{"error": wireMsg{"code": "not_empty", "message": "busy"}}, ErrHostNotEmpty},
		"it has no such operation": {wireMsg{"error": wireMsg{"code": "unknown_op", "message": "no"}}, ErrNoShutdown},
		"it hung up unanswered":    {nil, ErrHostUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			conn, _ := answering(t, 1, tc.reply)
			err := ShutdownHost(t.Context(), conn, "1.2.3", true)
			if !errors.Is(err, tc.want) || errors.Is(err, ErrHostOutdated) {
				t.Errorf("ShutdownHost = %v, want %v and not ErrHostOutdated", err, tc.want)
			}
		})
	}
}
