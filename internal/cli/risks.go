package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type riskEntry struct {
	Fleet    string `json:"fleet"`
	Harness  string `json:"harness"`
	Platform string `json:"platform"`
	Record   *struct {
		Version string    `json:"version"`
		Date    time.Time `json:"date"`
	} `json:"record"`
	Counts bool     `json:"counts"`
	New    []string `json:"new"`
}

// Risks reads the risk acceptances from the running Admiral; accepting is the engineer's, in the UI.
func Risks(args []string, std IO) error {
	fs := newFlags("risks")
	port := fs.String("port", defaultPort(), "the port Admiral listens on")
	fleet := fs.String("fleet", "", "the fleet's key")
	asJSON := fs.Bool("json", false, "print the server's body")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usagef("%s", Usage("risks"))
	}
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	base, _, err := serverFor(*port, dir)
	if err != nil {
		return err
	}
	path := "/api/risk-acceptance"
	if *fleet != "" {
		path += "?fleet=" + url.QueryEscape(*fleet)
	}
	raw, err := getJSON(base, path)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err = std.Out.Write(raw)
		return err
	}
	var got struct {
		Entries []riskEntry `json:"entries"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, e := range got.Entries {
		state := "not accepted"
		if e.Record != nil {
			state = "accepted " + e.Record.Date.UTC().Format(time.DateOnly)
			if e.Record.Version != "" {
				state += ", version " + e.Record.Version
			}
		}
		switch {
		case len(e.New) > 0 && e.Record != nil:
			state += "; does not count, new: " + strings.Join(e.New, ", ")
		case len(e.New) > 0:
			state += "; new: " + strings.Join(e.New, ", ")
		case e.Record == nil:
			state = "nothing to accept"
		}
		fmt.Fprintln(std.Out, printable(e.Fleet+" "+e.Harness+" "+e.Platform+": "+state))
	}
	return nil
}
