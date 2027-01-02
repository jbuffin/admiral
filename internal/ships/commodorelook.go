package ships

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/skillindex"
)

const (
	// commodoreFresh is how long the ship list goes on what it read about a dock's Commodore before it reads again.
	commodoreFresh = 5 * time.Second
	// commodoreExpired is when the list no longer shows a reading while it waits for the next.
	commodoreExpired = 2 * commodoreFresh
)

// commodoreLook is the Commodore a launch of a dock in a directory would use, if it finds one.
type commodoreLook struct {
	found    skillindex.Commodore
	detected bool
}

func (l commodoreLook) installed() bool {
	return l.detected && skillindex.SafeInvocation(l.found.Name)
}

// refusal is why this computer can't run it, or "".
func (l commodoreLook) refusal() string {
	return commodore.Refusal(l.found, l.detected, computer.GOOS())
}

// lookupCommodore reads every skill and plugin folder of the dock, which takes tens of milliseconds on Windows.
func lookupCommodore(dock config.Harness, dir string) commodoreLook {
	c, detected := skillindex.LookupCommodore(dock.Name, dock.Environ(), dir)
	return commodoreLook{c, detected}
}

// commodoreLooks keeps the ship list's lookups: the list is built several times a second and at every key typed in a terminal.
type commodoreLooks struct {
	mu      sync.Mutex
	kept    map[string]*keptLook
	reading sync.WaitGroup
}

type keptLook struct {
	at        time.Time
	read      func() commodoreLook // reads the disk once, however many callers wait for it
	replacing bool
}

// look waits for the disk only when it has no reading to give: a key typed in a terminal waits for this answer.
func (l *commodoreLooks) look(now time.Time, dock config.Harness, dir string) commodoreLook {
	env := dock.Environ()
	slices.Sort(env) // it comes in no fixed order
	key := strings.Join(append(env, dock.Name, dir), "\x00")
	l.mu.Lock()
	k := l.kept[key]
	switch {
	case k == nil || now.Sub(k.at) >= commodoreExpired:
		maps.DeleteFunc(l.kept, func(_ string, old *keptLook) bool { return now.Sub(old.at) >= commodoreExpired })
		if l.kept == nil {
			l.kept = map[string]*keptLook{}
		}
		k = &keptLook{at: now, read: sync.OnceValue(func() commodoreLook { return lookupCommodore(dock, dir) })}
		l.kept[key] = k
	case now.Sub(k.at) >= commodoreFresh && !k.replacing:
		k.replacing = true
		l.reading.Go(func() {
			found := lookupCommodore(dock, dir)
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.kept[key] == k { // a reading made after this one began is newer
				l.kept[key] = &keptLook{at: now, read: func() commodoreLook { return found }}
			}
		})
	}
	l.mu.Unlock()
	return k.read()
}

// listedCommodore is lookupCommodore for the ship list. What launches or hands a ship calls lookupCommodore itself.
func (s *Service) listedCommodore(dock config.Harness, dir string) commodoreLook {
	now := time.Now
	if s.commodoreNow != nil {
		now = s.commodoreNow
	}
	return s.commodoreLooks.look(now(), dock, dir)
}

// listedRefusal is commodore.RefusalFor for the ship list.
func (s *Service) listedRefusal(dock config.Harness, dir string) string {
	// Only Windows refuses, so no other computer reads the disk for it.
	if computer.GOOS() != "windows" {
		return ""
	}
	return s.listedCommodore(dock, dir).refusal()
}
