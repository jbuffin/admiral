package ships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/savefile"
)

// removalsFile holds when each station was last removed, so one paired again reads nothing from before.
const removalsFile = "station-removals.json"

func readRemovals(home string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	b, err := savefile.ReadFile(filepath.Join(home, removalsFile))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ClearLaunchingFleet leaves every ship station launched here to the fleet it is docked in.
func (s *Service) ClearLaunchingFleet(station string) error {
	if station == "" || station == s.StationID {
		return nil
	}
	s.removalMu.Lock()
	defer s.removalMu.Unlock()
	home := s.Launcher.Home
	removals, err := readRemovals(home)
	if err != nil {
		return err
	}
	// outcome records carry whole seconds
	removals[station] = time.Now().UTC().Truncate(time.Second)
	b, err := json.Marshal(removals)
	if err != nil {
		return err
	}
	if err := savefile.Write(filepath.Join(home, removalsFile), b, savefile.Options{Sync: true}); err != nil {
		return err
	}
	err = s.takeOver(station)
	s.broadcast()
	return err
}

// takeOver clears station from everywhere a ship's launching station is kept. removalMu is held.
func (s *Service) takeOver(station string) error {
	ctx := context.Background()
	var errs []error
	var wrote bool
	for _, sess := range s.sessions() {
		if sess.Options["launching-station"] != station {
			continue
		}
		wrote = true
		errs = append(errs, s.setRowOptions(ctx, sess.Socket, sess.Name, map[string]string{"launching-station": "", "launching-fleet": ""}))
	}
	if wrote {
		errs = append(errs, s.Host.Sync(ctx))
	}

	s.mu.Lock()
	for k, u := range s.listing {
		if u.launchingStation == station {
			u.launchingStation, u.launchingFleet = "", ""
			s.listing[k] = u
		}
	}
	s.mu.Unlock()

	// launch records before moored ones, which take a ship over before its launch record goes
	s.recordsMu.Lock()
	launched, err := moor.ListLaunches(s.Launcher.Home)
	errs = append(errs, err)
	for _, r := range launched {
		if r.LaunchingStation != station {
			continue
		}
		r.LaunchingStation, r.LaunchingFleet = "", ""
		errs = append(errs, s.saveLaunch(r))
	}
	s.recordsMu.Unlock()

	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.loadMoored()
	for i, r := range s.moored {
		if r.LaunchingStation != station {
			continue
		}
		r.LaunchingStation, r.LaunchingFleet = "", ""
		if err := moor.Write(s.Launcher.Home, r); err != nil {
			errs = append(errs, err)
			continue
		}
		s.moored[i] = r
	}
	return errors.Join(errs...)
}

// takeOverUnpaired applies a removal the cleanup never reached: Admiral was down, or the ship was still launching.
func (s *Service) takeOverUnpaired() {
	if s.IsPaired == nil {
		return
	}
	gone := map[string]bool{}
	for _, sh := range append(s.List(), s.Pending()...) {
		if st := sh.LaunchingStation; st != "" && st != s.StationID && !s.IsPaired(st) {
			gone[st] = true
		}
	}
	for st := range gone {
		if err := s.ClearLaunchingFleet(st); err != nil {
			fmt.Fprintf(s.log(), "admiral: ships of a removed station: %v\n", err)
		}
	}
}
