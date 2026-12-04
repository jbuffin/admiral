package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Longer than the server's own budget for an add, so its answer is heard.
const addStationTimeout = 30 * time.Second

type stationRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Login    string `json:"login"`
	Node     string `json:"node"`
	PairedAt string `json:"pairedAt"`
	LastSeen string `json:"lastSeen"`
}

type stationList struct {
	Self     stationRow   `json:"self"`
	Stations []stationRow `json:"stations"`
	Links    []struct {
		Fleets []struct {
			Station string `json:"station"`
			Fleet   string `json:"fleet"`
		} `json:"fleets"`
	} `json:"links"`
}

// stationNames is what to call each station: its name, or its id where two share one.
func (l stationList) stationNames() map[string]string {
	all := append([]stationRow{l.Self}, l.Stations...)
	count := map[string]int{}
	for _, s := range all {
		count[strings.ToLower(s.Name)]++
	}
	names := map[string]string{}
	for _, s := range all {
		if count[strings.ToLower(s.Name)] == 1 {
			names[s.ID] = s.Name
		}
	}
	return names
}

func listStations(base string) (stationList, []byte, error) {
	var l stationList
	raw, err := getJSON(base, "/api/stations")
	if err != nil {
		return l, nil, err
	}
	if err := json.Unmarshal(raw, &l); err != nil {
		return l, nil, fmt.Errorf("GET /api/stations: %w", err)
	}
	return l, raw, nil
}

func Stations(args []string, std IO) error {
	if len(args) > 0 {
		switch args[0] {
		case "add":
			return stationsAdd(args[1:], std)
		case "remove":
			return stationsRemove(args[1:], std)
		case "home":
			return stationsHome(args[1:], std)
		}
	}
	fs := newFlags("stations")
	port := fs.String("port", defaultPort(), "the port Admiral listens on")
	asJSON := fs.Bool("json", false, "print the server's body unchanged")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usagef("%s", Usage("stations"))
	}
	base, err := deviceServer(*port)
	if err != nil {
		return err
	}
	l, raw, err := listStations(base)
	if err != nil {
		return err
	}
	if *asJSON {
		std.Out.Write(bytes.TrimRight(raw, "\n"))
		fmt.Fprintln(std.Out)
		return nil
	}
	row(std.Out, l.Self.Name, "this Mac")
	for _, s := range l.Stations {
		row(std.Out, s.Name, s.Login, s.Node, clock(s.PairedAt), clock(s.LastSeen), s.ID)
	}
	names := l.stationNames()
	for _, link := range l.Links {
		fields := []string{"linked"}
		for _, f := range link.Fleets {
			fields = append(fields, cmp.Or(names[f.Station], f.Station)+"/"+f.Fleet)
		}
		row(std.Out, fields...)
	}
	return nil
}

// oneName parses a subcommand that takes a single name and returns this Mac's server.
func oneName(command string, args []string) (name, base string, err error) {
	fs := newFlags(command)
	port := fs.String("port", defaultPort(), "the port Admiral listens on")
	pos, err := positionals(fs, args)
	if err != nil {
		return "", "", err
	}
	if len(pos) != 1 {
		return "", "", usagef("%s", Usage("stations"))
	}
	base, err = deviceServer(*port)
	return pos[0], base, err
}

func stationsAdd(args []string, std IO) error {
	name, base, err := oneName("stations add", args)
	if err != nil {
		return err
	}
	fmt.Fprintf(std.Err, "Code shown by `admiral pair` on %s: ", printable(name))
	code, err := bufio.NewReader(std.In).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if code = strings.TrimSpace(code); code == "" {
		return errors.New("no code entered")
	}
	raw, err := sendJSONWithin(addStationTimeout, http.MethodPost, base, "/api/stations", map[string]string{"name": name, "code": code})
	if err != nil {
		// The reason can hold text the other station chose, and it goes to a terminal.
		return errors.New(printable(err.Error()))
	}
	var got struct {
		Station stationRow `json:"station"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || got.Station.Name == "" {
		return errors.New("POST /api/stations: unexpected answer")
	}
	fmt.Fprintf(std.Out, "Paired with %s.\n", printable(got.Station.Name))
	return nil
}

// resolveStation treats a key that is one station's id and another's name as
// ambiguous: names are chosen by the other stations themselves.
func resolveStation(list []stationRow, key, among string) (stationRow, error) {
	var hits []stationRow
	for _, s := range list {
		if s.ID == key || s.Name == key {
			hits = append(hits, s)
		}
	}
	switch len(hits) {
	case 0:
		return stationRow{}, fmt.Errorf("no %s %q (see `admiral stations`)", among, key)
	case 1:
		return hits[0], nil
	}
	ids := make([]string, len(hits))
	for i, s := range hits {
		ids[i] = s.ID
	}
	// This Mac can be one of the hits for home, so don't call them all paired there.
	noun := "paired stations"
	if among != pairedOnly {
		noun = "stations"
	}
	return stationRow{}, fmt.Errorf("%q matches %d %s; use an id: %s", key, len(hits), noun, strings.Join(ids, ", "))
}

const pairedOnly = "paired station"

func stationsHome(args []string, std IO) error {
	fs := newFlags("stations home")
	port := fs.String("port", defaultPort(), "the port Admiral listens on")
	unset := fs.Bool("clear", false, "clear the home station")
	pos, err := positionals(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 || (*unset && len(pos) > 0) {
		return usagef("%s", Usage("stations"))
	}
	base, err := deviceServer(*port)
	if err != nil {
		return err
	}
	switch {
	case *unset:
		if err := putHomeStation(base, ""); err != nil {
			return err
		}
		fmt.Fprintln(std.Out, "Home station cleared. Each hand launch now runs on the station it's opened on.")
		return nil
	case len(pos) == 0:
		return printHomeStation(base, std)
	}
	l, _, err := listStations(base)
	if err != nil {
		return err
	}
	s, err := resolveStation(append([]stationRow{l.Self}, l.Stations...), pos[0], "this Mac or a "+pairedOnly)
	if err != nil {
		return err
	}
	if err := putHomeStation(base, s.ID); err != nil {
		return err
	}
	fmt.Fprintf(std.Out, "Home station: %s.\n", printable(cmp.Or(l.stationNames()[s.ID], s.ID)))
	return nil
}

func printHomeStation(base string, std IO) error {
	raw, err := getJSON(base, "/api/config")
	if err != nil {
		return err
	}
	var config struct {
		HomeStation string `json:"home_station"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return fmt.Errorf("GET /api/config: %w", err)
	}
	id := config.HomeStation
	if id == "" {
		fmt.Fprintln(std.Err, "There is no home station. Each hand launch runs on the station it's opened on.")
		return nil
	}
	l, _, err := listStations(base)
	if err != nil {
		return err
	}
	row(std.Out, cmp.Or(l.stationNames()[id], id), id)
	return nil
}

func putHomeStation(base, id string) error {
	if _, err := sendJSON(http.MethodPut, base, "/api/home-station", map[string]string{"station": id}); err != nil {
		// The reason goes to a terminal and can hold another station's text.
		return errors.New(printable(err.Error()))
	}
	return nil
}

func stationsRemove(args []string, std IO) error {
	name, base, err := oneName("stations remove", args)
	if err != nil {
		return err
	}
	l, _, err := listStations(base)
	if err != nil {
		return err
	}
	s, err := resolveStation(l.Stations, name, pairedOnly)
	if err != nil {
		return err
	}
	if _, err := sendJSON(http.MethodDelete, base, "/api/stations/"+url.PathEscape(s.ID), nil); err != nil {
		return err
	}
	fmt.Fprintf(std.Out, "Removed %s from this Mac. %s still lists this Mac until you remove it there.\n", printable(s.Name), printable(s.Name))
	return nil
}
