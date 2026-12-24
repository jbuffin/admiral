package sessionhost

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// RolloutsOption lists, in encodeList's form, every Codex rollout a pane's hook has seen: /new and a resume each
// start a new one, and each keeps its own token total.
const RolloutsOption = Prefix + "rollouts"

// ConversationOption is `<unix ns> <source> <id>`: the conversation a ship's lead harness is in now.
const ConversationOption = Prefix + OptConversation

// OptClosedCrew is a session option holding the boats closed before their ship exited, as `name:harness:path`
// tokens in encodeList's form, so the ship's exit can still count what they used.
const OptClosedCrew = "closed-crew"

const (
	MaxRollouts   = 32
	MaxClosedCrew = 64
)

// encodedList starts a list whose items are percent-encoded. No item of a plain space-separated list, the
// only form older releases wrote, can equal it, so their values still read as they did.
const encodedList = "%"

var escapeItem = strings.NewReplacer("%", "%25", " ", "%20")

// encodeList writes a plain list when every item reads back from one unchanged.
func encodeList(items []string) string {
	plain := func(s string) bool {
		return !strings.ContainsFunc(s, func(r rune) bool { return r == '%' || unicode.IsSpace(r) })
	}
	if !slices.ContainsFunc(items, func(s string) bool { return !plain(s) }) {
		return strings.Join(items, " ")
	}
	out := []string{encodedList}
	for _, item := range items {
		out = append(out, escapeItem.Replace(item))
	}
	return strings.Join(out, " ")
}

func decodeList(raw string) []string {
	rest, ok := strings.CutPrefix(raw, encodedList+" ")
	if !ok {
		return strings.Fields(raw)
	}
	var out []string
	for _, item := range strings.Split(rest, " ") {
		if s, err := url.PathUnescape(item); err == nil {
			out = append(out, s)
		}
	}
	return out
}

// RolloutPathOK is a path that may be listed in a rollout or closed-crew option.
func RolloutPathOK(p string) bool { return ValidCrewTranscriptPath(p) }

// ParseRollouts keeps the valid, distinct paths of an option's text, newest MaxRollouts at most.
func ParseRollouts(raw string) []string { return parseRollouts(raw, hostWindows) }

func parseRollouts(raw string, windows bool) []string {
	var out []string
	for _, p := range decodeList(raw) {
		if validCrewTranscriptPath(p, windows) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	if len(out) > MaxRollouts {
		out = out[len(out)-MaxRollouts:]
	}
	return out
}

// AppendRollout returns the option text with p added last. A path already listed or not fit for the list
// leaves the list as it is.
func AppendRollout(raw, p string) string { return appendRollout(raw, p, hostWindows) }

func appendRollout(raw, p string, windows bool) string {
	cur := parseRollouts(raw, windows)
	if !validCrewTranscriptPath(p, windows) || slices.Contains(cur, p) {
		return encodeList(cur)
	}
	cur = append(cur, p)
	if len(cur) > MaxRollouts {
		cur = cur[len(cur)-MaxRollouts:]
	}
	return encodeList(cur)
}

// ClosedBoat is one transcript of a boat that was closed.
type ClosedBoat struct{ Name, Harness, Path string }

func (b ClosedBoat) token() string { return b.Name + ":" + b.Harness + ":" + b.Path }

// ParseClosed keeps the tokens whose name, harness and path are all valid, since any process in the ship
// can write the option.
func ParseClosed(raw string) []ClosedBoat { return parseClosed(raw, hostWindows) }

func parseClosed(raw string, windows bool) []ClosedBoat {
	var out []ClosedBoat
	for _, tok := range decodeList(raw) {
		f := strings.SplitN(tok, ":", 3)
		if len(f) != 3 || !CrewName.MatchString(f[0]) || !CrewName.MatchString(f[1]) || !validCrewTranscriptPath(f[2], windows) {
			continue
		}
		if b := (ClosedBoat{f[0], f[1], f[2]}); !slices.Contains(out, b) {
			out = append(out, b)
		}
	}
	if len(out) > MaxClosedCrew {
		out = out[len(out)-MaxClosedCrew:]
	}
	return out
}

// AppendClosed returns the option text with boats added last, the oldest dropped past MaxClosedCrew.
func AppendClosed(raw string, boats []ClosedBoat) string {
	return appendClosed(raw, boats, hostWindows)
}

func appendClosed(raw string, boats []ClosedBoat, windows bool) string {
	cur := parseClosed(raw, windows)
	for _, b := range boats {
		if CrewName.MatchString(b.Name) && CrewName.MatchString(b.Harness) && validCrewTranscriptPath(b.Path, windows) && !slices.Contains(cur, b) {
			cur = append(cur, b)
		}
	}
	if len(cur) > MaxClosedCrew {
		cur = cur[len(cur)-MaxClosedCrew:]
	}
	toks := make([]string, len(cur))
	for i, b := range cur {
		toks[i] = b.token()
	}
	return encodeList(toks)
}

// ReadSessionOption is "" when the option is unset.
func (s Server) ReadSessionOption(ctx context.Context, session, name string) (string, error) {
	out, err := s.run(call{ctx: ctx, utf8After: true, args: []string{"show-options", "-qv", "-t", "=" + session + ":", Prefix + name}})
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(readBack(s.tmux, out), "\n"), nil
}

func (s Server) SetSessionOption(ctx context.Context, session, name, value string) error {
	_, err := s.run(call{ctx: ctx, utf8After: true, args: []string{"set-option", "-t", "=" + session + ":", Prefix + name, value}})
	return err
}

// ReadPaneFacts reads the options usage needs from one pane in one call: its transcript option, its start
// command and its rollout list. Any of them may be empty.
func (s Server) ReadPaneFacts(ctx context.Context, pane string) (transcript, startCmd, rollouts string, err error) {
	if err := refuseEncoded(pane); err != nil {
		return "", "", "", err
	}
	out, err := s.run(call{ctx: ctx, utf8After: true, args: []string{"display-message", "-p", "-t", pane,
		unprintable("#{"+TranscriptOption+"}") + sep + "#{s/" + ctrl + "/ /:pane_start_command}" + sep + "#{" + RolloutsOption + "}"}})
	if err != nil {
		return "", "", "", err
	}
	f := strings.Split(strings.TrimSuffix(out, "\n"), sep)
	if len(f) != 3 {
		return "", "", "", nil
	}
	return f[0], f[1], f[2], nil
}
