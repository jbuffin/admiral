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

// commodoreFresh is how long the ship list goes on what it read about a dock's Commodore.
const commodoreFresh = 5 * time.Second

// commodoreLook is whether a launch of a dock in a directory finds Commodore, and why this computer can't run it, or "".
type commodoreLook struct {
	installed bool
	refusal   string
}

// lookupCommodore reads every skill and plugin folder of the dock, which takes tens of milliseconds on Windows.
func lookupCommodore(dock config.Harness, dir string) commodoreLook {
	c, detected := skillindex.LookupCommodore(dock.Name, dock.Environ(), dir)
	return commodoreLook{
		installed: detected && skillindex.SafeInvocation(c.Name),
		refusal:   commodore.Refusal(c, detected, computer.GOOS()),
	}
}

// commodoreLooks keeps the ship list's lookups: the list is built several times a second and at every key typed in a terminal.
type commodoreLooks struct {
	mu   sync.Mutex
	kept map[string]*keptLook
}

type keptLook struct {
	at   time.Time
	read func() commodoreLook // reads the disk once, however many callers wait for it
}

func (l *commodoreLooks) look(now time.Time, dock config.Harness, dir string) commodoreLook {
	env := dock.Environ()
	slices.Sort(env) // it comes in no fixed order
	key := strings.Join(append(env, dock.Name, dir), "\x00")
	l.mu.Lock()
	k := l.kept[key]
	if k == nil || now.Sub(k.at) >= commodoreFresh {
		maps.DeleteFunc(l.kept, func(_ string, old *keptLook) bool { return now.Sub(old.at) >= commodoreFresh })
		if l.kept == nil {
			l.kept = map[string]*keptLook{}
		}
		k = &keptLook{at: now, read: sync.OnceValue(func() commodoreLook { return lookupCommodore(dock, dir) })}
		l.kept[key] = k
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
	return s.listedCommodore(dock, dir).refusal
}
