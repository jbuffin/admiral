package ships

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/launcher"
)

// ItemGitHub reads whether pull requests and issues are open, merged or closed.
type ItemGitHub interface {
	ItemStates(ctx context.Context, urls []string) (map[string]string, error)
}

const (
	itemStateLasts = time.Minute
	maxItemLookups = 100
	maxItemsKept   = 1000
)

// sendWording is how a refusal and a lookup limit name what was stopped.
type sendWording struct{ noun, done, again string }

var (
	launchWording = sendWording{"launch", "launched", "launch"}
	textWording   = sendWording{"message", "sent", "send"}
)

type textItem struct {
	url, key, host string
	state, reason  string
	at             time.Time // when the state was read
}

type itemOf struct{ fleet, key string }

type seenItem struct {
	state string
	at    time.Time
}

var textItemURL = regexp.MustCompile(`^https://([^/]+)/([^/]+)/([^/]+)/(?:pull|issues)/([0-9]+)$`)

// itemKey is one pull request or issue however its URL is written; GitHub numbers both in one series.
func itemKey(url string) (key, host string) {
	m := textItemURL.FindStringSubmatch(url)
	if m == nil {
		return "", ""
	}
	return strings.ToLower(m[1]+"/"+m[2]+"/"+m[3]) + "/" + strings.TrimLeft(m[4], "0"), strings.ToLower(m[1])
}

// closedRefusal is the refusal of texts that link something merged or closed that known does not hold, and else what
// could not be looked up.
func (s *Service) closedRefusal(ctx context.Context, as sendWording, fleet string, texts, known []string) (*launcher.Error, []launcher.UncheckedURL) {
	var closed []string
	var unchecked []launcher.UncheckedURL
	for _, it := range s.itemStates(ctx, as, fleet, texts, known) {
		switch it.state {
		case "MERGED", "CLOSED":
			closed = append(closed, it.url+" ("+strings.ToLower(it.state)+")")
		case "":
			unchecked = append(unchecked, launcher.UncheckedURL{URL: it.url, Reason: it.reason})
		}
	}
	if len(closed) == 0 {
		return nil, unchecked
	}
	return &launcher.Error{Status: http.StatusConflict, Cause: launcher.CauseClosedURLs,
		Msg: "nothing was " + as.done + ", because the " + as.noun + " links what is already merged or closed: " + strings.Join(closed, ", ") +
			". Correct the text, or " + as.again + " again with them in known_closed if they are linked on purpose."}, nil
}

// ClosedLinks is the closed-link check of a launch's texts, for a launch here or one relayed to another station.
func (s *Service) ClosedLinks(ctx context.Context, fleet string, texts, known []string) (*launcher.Error, []launcher.UncheckedURL) {
	return s.closedRefusal(ctx, launchWording, fleet, texts, known)
}

// staleText refuses AdmiralBot's ship text that links something merged or closed, and returns what could not be looked
// up. The engineer's own text is never looked up.
func (s *Service) staleText(w http.ResponseWriter, r *http.Request, text string, known []string) (unchecked []launcher.UncheckedURL, refused bool) {
	fleet, ok := actor.FleetOf(r.Context())
	if !ok {
		return nil, false
	}
	lerr, unchecked := s.closedRefusal(r.Context(), textWording, fleet, []string{text}, known)
	if lerr != nil {
		writeRefusal(w, r, lerr)
		return nil, true
	}
	return unchecked, false
}

func withUnchecked(res map[string]any, unchecked []launcher.UncheckedURL) map[string]any {
	if len(unchecked) > 0 {
		res["unchecked_urls"] = unchecked
	}
	return res
}

func (s *Service) itemStates(ctx context.Context, as sendWording, fleet string, texts, known []string) []*textItem {
	skip := map[string]bool{}
	for _, u := range conversation.ItemURLsInText(strings.Join(known, "\n")) {
		key, _ := itemKey(u)
		skip[key] = true
	}
	var items []*textItem
	for _, u := range conversation.ItemURLsInText(strings.Join(texts, "\n")) {
		if key, host := itemKey(u); !skip[key] {
			skip[key] = true
			items = append(items, &textItem{url: u, key: key, host: host})
		}
	}
	if len(items) == 0 {
		return nil
	}
	s.recallItems(fleet, items)

	clients := map[string]ItemGitHub{}
	ask := map[string][]*textItem{}
	asked := 0
	for _, it := range items {
		if it.state != "" {
			continue
		}
		c, ok := clients[it.host]
		if !ok && s.ItemGitHubFor != nil {
			c = s.ItemGitHubFor(fleet, it.host)
			clients[it.host] = c
		}
		switch {
		case c == nil:
			it.reason = "the fleet has no GitHub source for " + it.host
		case asked == maxItemLookups:
			it.reason = fmt.Sprintf("only the first %d are looked up in one %s", maxItemLookups, as.noun)
		default:
			asked++
			ask[it.host] = append(ask[it.host], it)
		}
	}
	// One limit for all hosts, asked together, so a host that hangs costs the others nothing.
	ctx, cancel := context.WithTimeout(ctx, github.CallTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for host, of := range ask {
		c := clients[host]
		wg.Go(func() {
			urls := make([]string, len(of))
			for i, it := range of {
				urls[i] = it.url
			}
			states, err := c.ItemStates(ctx, urls)
			for _, it := range of {
				it.state = states[it.url]
				switch {
				case err != nil:
					it.reason = err.Error()
				case it.state == "":
					it.reason = "GitHub did not answer for it: no access, or no such pull request or issue"
				}
			}
		})
	}
	wg.Wait()
	s.rememberItems(fleet, ask)
	return items
}

// recallItems gives each item the newest state the fleet read in the last minute, here or in a poll; merged is final.
func (s *Service) recallItems(fleet string, items []*textItem) {
	live := s.sessions()
	now := s.itemTime()
	want := map[string]*textItem{}
	for _, it := range items {
		want[it.key] = it
	}
	take := func(it *textItem, state string, at time.Time) {
		recent := now.Sub(at) <= itemStateLasts
		switch {
		case it.state == "MERGED":
		case state == "MERGED", recent && (state == "OPEN" || state == "CLOSED") && at.After(it.at):
			it.state, it.at = state, at
		}
	}
	takePoll := func(p polled) {
		for u, st := range p.status {
			key, _ := itemKey(u)
			if it := want[key]; it != nil {
				take(it, st.State, p.at)
			}
		}
	}

	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	for _, it := range items {
		if seen, ok := s.itemsSeen[itemOf{fleet, it.key}]; ok {
			take(it, seen.state, seen.at)
		}
	}
	s.loadMoored()
	for _, r := range s.moored {
		if r.Fleet == fleet {
			takePoll(s.mooredPolls[r.Session])
		}
	}
	for _, sess := range live {
		if rs := s.running[sess.Name]; rs != nil && rs.launched == sess.Options["launched"] && sess.Options["fleet"] == fleet {
			takePoll(rs.poll)
		}
	}
}

func (s *Service) rememberItems(fleet string, asked map[string][]*textItem) {
	now := s.itemTime()
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	for k, seen := range s.itemsSeen {
		if seen.state != "MERGED" && now.Sub(seen.at) > itemStateLasts {
			delete(s.itemsSeen, k)
		}
	}
	if s.itemsSeen == nil || len(s.itemsSeen) >= maxItemsKept {
		s.itemsSeen = map[itemOf]seenItem{}
	}
	for _, of := range asked {
		for _, it := range of {
			if it.state != "" {
				s.itemsSeen[itemOf{fleet, it.key}] = seenItem{it.state, now}
			}
		}
	}
}

func (s *Service) itemTime() time.Time {
	if s.itemsNow != nil {
		return s.itemsNow()
	}
	return time.Now()
}
