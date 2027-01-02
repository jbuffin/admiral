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

// ClearLaunchingFleet leaves every ship station launched here to the fleet it is docked in, and forgets that station sent it.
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

// takeOver clears station from everywhere a ship keeps the station that launched or sent it. removalMu is held.
func (s *Service) takeOver(station string) error {
	ctx := context.Background()
	var errs []error
	var wrote bool
	for _, sess := range s.sessions() {
		cleared := map[string]string{}
		if sess.Options["launching-station"] == station {
			cleared["launching-station"], cleared["launching-fleet"] = "", ""
		}
		if sess.Options["sent-by-station"] == station {
			cleared["sent-by-station"] = ""
		}
		if len(cleared) == 0 {
			continue
		}
		wrote = true
		errs = append(errs, s.setRowOptions(ctx, sess.Socket, sess.Name, cleared))
	}
	if wrote {
		errs = append(errs, s.Host.Sync(ctx))
	}

	s.mu.Lock()
	for k, u := range s.listing {
		if u.launchingStation == station {
			u.launchingStation, u.launchingFleet = "", ""
		}
		if u.sentByStation == station {
			u.sentByStation = ""
		}
		s.listing[k] = u
	}
	s.mu.Unlock()

	// launch records before moored ones, which take a ship over before its launch record goes
	s.recordsMu.Lock()
	launched, err := moor.ListLaunches(s.Launcher.Home)
	errs = append(errs, err)
	for _, r := range launched {
		if forgetStation(&r.Record, station) {
			errs = append(errs, s.saveLaunch(r))
		}
	}
	s.recordsMu.Unlock()

	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.loadMoored()
	for i, r := range s.moored {
		if !forgetStation(&r, station) {
			continue
		}
		if err := moor.Write(s.Launcher.Home, r); err != nil {
			errs = append(errs, err)
			continue
		}
		s.moored[i] = r
	}
	return errors.Join(errs...)
}

// forgetStation takes station's marks off r and says whether it had any.
func forgetStation(r *moor.Record, station string) bool {
	had := false
	if r.LaunchingStation == station {
		r.LaunchingStation, r.LaunchingFleet, had = "", "", true
	}
	if r.SentByStation == station {
		r.SentByStation, had = "", true
	}
	return had
}

// takeOverUnpaired applies a removal the cleanup never reached: Admiral was down, or the ship was still launching.
func (s *Service) takeOverUnpaired() {
	if s.IsPaired == nil {
		return
	}
	gone := map[string]bool{}
	for _, sh := range append(s.List(), s.Pending()...) {
		for _, st := range []string{sh.LaunchingStation, sh.SentByStation} {
			if st != "" && st != s.StationID && !s.IsPaired(st) {
				gone[st] = true
			}
		}
	}
	for st := range gone {
		if err := s.ClearLaunchingFleet(st); err != nil {
			fmt.Fprintf(s.log(), "admiral: ships of a removed station: %v\n", err)
		}
	}
}
