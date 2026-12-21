package ships

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

// prsDone is the carried PRs a poll of this launch saw open and now sees merged or closed, not yet told to the ship.
func (s *Service) prsDone(sess sessionhost.Session) (urls []string, status map[string]moor.Status) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	rs := s.runState(sess)
	for _, u := range s.carried(sess) {
		st, ok := rs.poll.status[u]
		if ok && (st.State == "MERGED" || st.State == "CLOSED") && rs.sawOpen[u] && !rs.told[u] {
			urls = append(urls, u)
		}
	}
	return urls, rs.poll.status
}

func (s *Service) markTold(sess sessionhost.Session, urls []string) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	rs := s.runState(sess)
	for _, u := range urls {
		rs.told[u] = true
	}
}

// tellPRsDone sends a running ship one message for its PRs that merged or closed since the last poll, typed when its turn ends.
// A message the limits refuse is tried again next poll.
func (s *Service) tellPRsDone(sess sessionhost.Session) {
	urls, status := s.prsDone(sess)
	if len(urls) == 0 {
		return
	}
	msg, ok := s.addPRNotice(sess.Name, prDoneText(urls, status))
	if !ok {
		return
	}
	defer s.unposted.Delete(msg.ID)
	if err := s.postMessage(msg.Fleet, sess.Name, msg); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: not told its PRs merged or closed: %v\n", sess.Name, err)
		return
	}
	s.markTold(sess, urls)
}

// addPRNotice stores the notice under the ship's lock, as AdmiralBot's messages are.
func (s *Service) addPRNotice(name, text string) (state.AdmiralBotMessage, bool) {
	defer s.lockShip(name)()
	sess, ok := s.find(name)
	if !ok || sess.Options["scout"] != "" || sess.Options["fleet"] == "" {
		return state.AdmiralBotMessage{}, false
	}
	if st := s.ship(sess).Status; st != StatusUnderway && st != StatusNeedsYou {
		return state.AdmiralBotMessage{}, false
	}
	msg, code, why := s.storeMessage(name, state.AdmiralBotMessage{Fleet: sess.Options["fleet"], Text: text, Notice: true})
	if why != "" && code != http.StatusTooManyRequests {
		fmt.Fprintf(s.log(), "admiral: ship %s: not told its PRs merged or closed: %s\n", name, why)
	}
	return msg, why == ""
}

// prDoneText names each PR by repository and number, since a ship may carry PRs in more than one repository.
func prDoneText(urls []string, status map[string]moor.Status) string {
	lines := make([]string, 0, len(urls))
	for _, u := range urls {
		ref := u
		if _, repo, n, ok := moor.ParsePR(u); ok {
			ref = repo + "#" + n
		}
		st := status[u]
		line := "PR " + ref + " closed without merging."
		if st.State == "MERGED" {
			line = "PR " + ref + " merged"
			if c := st.MergeCommit; c != "" {
				line += " as " + c[:min(len(c), 8)]
			}
			line += "."
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, " ") + " Do any follow-ups this leaves you."
}
