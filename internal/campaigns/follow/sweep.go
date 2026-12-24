package follow

import (
	"context"
	"time"

	"github.com/jbuffin/admiral/internal/github"
)

// fullReadEvery backstops what a change check can't see.
const fullReadEvery = 30 * time.Minute

// Tick is the periodic pass: it starts a sweep of the campaigns that are due, unless one is under way.
func (s *Service) Tick() {
	if !s.passes.CompareAndSwap(0, 1) {
		return
	}
	var due []Followed
	for _, f := range s.Store.List() {
		if !f.Ended() && (s.now().Sub(latest(s.lastTried(f), f.CheckTried)) >= tickInterval || s.backstop(f)) {
			due = append(due, f)
		}
	}
	ctx := s.background()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.signalReadsEnded()
		defer s.passes.Store(0)
		s.sweep(ctx, due)
	}()
}

// backstop reports a campaign whose good full read is too old; a failed read or a rate limit waits for the usual interval.
func (s *Service) backstop(f Followed) bool {
	s.mu.Lock()
	limited := s.limitedAt
	s.mu.Unlock()
	now := s.now()
	return !f.ReadAt.IsZero() && now.Sub(f.ReadAt) >= fullReadEvery &&
		now.Sub(s.lastTried(f)) >= tickInterval && now.Sub(limited) >= tickInterval
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// checkGroup is the campaigns one change check can cover: those one token reads on one host.
type checkGroup struct {
	client *github.Client
	token  string
	due    []Followed
}

// sweep checks the due campaigns for changes, then rereads in full those that changed or can't be checked.
// A rate limit stops it.
func (s *Service) sweep(ctx context.Context, due []Followed) {
	var full []Followed
	seen := map[string]time.Time{} // when the check saw each change
	var groups []*checkGroup
	byFleet, byToken := map[[2]string]*checkGroup{}, map[[2]string]*checkGroup{}
	for _, f := range due {
		if f.Baseline == nil || f.ReadAt.IsZero() || s.now().Sub(f.ReadAt) >= fullReadEvery {
			full = append(full, f)
			continue
		}
		g, err := s.groupFor(ctx, f, byFleet, byToken)
		if err != nil {
			_ = s.Store.SetChecked(f, s.now(), false, err.Error())
			continue
		}
		if len(g.due) == 0 {
			groups = append(groups, g)
		}
		g.due = append(g.due, f)
	}
	for i, g := range groups {
		bases := make([]*github.Baseline, len(g.due))
		for j, f := range g.due {
			bases[j] = f.Baseline
		}
		// No limit on the whole check: it takes as many calls as the group needs, each with its own.
		changes, err := g.client.CheckChanges(ctx, g.token, bases)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			for _, rest := range groups[i:] {
				full = append(full, rest.due...)
			}
			s.unreached(full, err)
			return
		}
		for j, f := range g.due {
			switch c := changes[j]; {
			case c.Changed:
				seen[f.ID] = s.now()
				full = append(full, f)
			case c.Err != nil:
				_ = s.Store.SetChecked(f, s.now(), false, c.Err.Error())
			default:
				_ = s.Store.SetChecked(f, s.now(), true, "")
			}
		}
	}
	for i, f := range full {
		err := s.readSince(ctx, f, seen[f.ID])
		if ctx.Err() != nil {
			return
		}
		if github.GraphQLRateLimited(err) {
			s.unreached(full[i+1:], err)
			return
		}
	}
}

func (s *Service) groupFor(ctx context.Context, f Followed, byFleet, byToken map[[2]string]*checkGroup) (*checkGroup, error) {
	client, ref, err := s.clientFor(f.Fleet, f.URL)
	if err != nil {
		return nil, err
	}
	fleet := [2]string{f.Fleet, hostOf(ref)}
	if g := byFleet[fleet]; g != nil {
		return g, nil
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	token, err := client.Token(ctx)
	if err != nil {
		return nil, err
	}
	key := [2]string{hostOf(ref), token}
	if byToken[key] == nil {
		byToken[key] = &checkGroup{client: client, token: token}
	}
	byFleet[fleet] = byToken[key]
	return byToken[key], nil
}

// readSince reads f in full, unless a read that began since seen has done so since the sweep took f.
func (s *Service) readSince(ctx context.Context, f Followed, seen time.Time) error {
	r := s.reader(f.ID)
	r.mu.Lock()
	var err error
	s.mu.Lock()
	began := s.tried[f.ID]
	s.mu.Unlock()
	if now, ok := s.Store.Get(f.ID); ok && (now.ReadAt.Equal(f.ReadAt) || began.Before(seen)) {
		err = s.read(ctx, f.ID)
	}
	r.mu.Unlock()
	if s.isDirty(r) {
		s.startReread(f.ID, false)
	}
	return err
}

// unreached records why the sweep stopped on the campaigns it didn't get to, which waits them out to the next interval.
func (s *Service) unreached(rest []Followed, why error) {
	s.mu.Lock()
	s.limitedAt = s.now()
	s.mu.Unlock()
	for _, f := range rest {
		_ = s.Store.SetChecked(f, s.now(), false, why.Error())
	}
}
