package winservice

import (
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"unicode/utf16"
)

// Definition is a registered task, as far as Admiral reads one. Task Scheduler leaves out what is at its default.
type Definition struct {
	Principals []Principal    `xml:"Principals>Principal"`
	Logon      []LogonTrigger `xml:"Triggers>LogonTrigger"`
	Settings   Settings       `xml:"Settings"`
	Command    string         `xml:"Actions>Exec>Command"`
	Arguments  string         `xml:"Actions>Exec>Arguments"`
}

type Principal struct {
	UserID    string `xml:"UserId"`
	GroupID   string `xml:"GroupId"`
	LogonType string `xml:"LogonType"`
	RunLevel  string `xml:"RunLevel"`
}

type LogonTrigger struct {
	UserID string `xml:"UserId"`
}

type Settings struct {
	Instances         string `xml:"MultipleInstancesPolicy"`
	NotOnBatteries    string `xml:"DisallowStartIfOnBatteries"`
	StopOnBatteries   string `xml:"StopIfGoingOnBatteries"`
	TimeLimit         string `xml:"ExecutionTimeLimit"`
	Priority          string `xml:"Priority"`
	RestartInterval   string `xml:"RestartOnFailure>Interval"`
	RestartCountLimit string `xml:"RestartOnFailure>Count"`
}

// ReadDefinition reads a task's XML, as XML() wrote it or as `schtasks /Query /XML` prints it.
func ReadDefinition(s string) (Definition, error) {
	if b, ok := strings.CutPrefix(s, "\xff\xfe"); ok {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16([]byte(b[2*i:]))
		}
		s = string(utf16.Decode(u))
	}
	d := xml.NewDecoder(strings.NewReader(strings.ToValidUTF8(s, "\uFFFD")))
	// It declares UTF-16 whatever it is printed in.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var out struct {
		XMLName xml.Name `xml:"Task"`
		Definition
	}
	if err := d.Decode(&out); err != nil {
		return Definition{}, errors.Join(errors.New("not a task definition"), err)
	}
	return out.Definition, nil
}

// RunsOnlyAs reports whether the task runs as sid and nobody else, without administrator rights.
func (d Definition) RunsOnlyAs(sid string) bool {
	if len(d.Principals) != 1 {
		return false
	}
	p := d.Principals[0]
	return p.GroupID == "" && p.UserID == sid && (p.RunLevel == "" || p.RunLevel == "LeastPrivilege")
}

// Home is the data folder the task passes, or empty.
func (d Definition) Home() string {
	home, ok := strings.CutPrefix(strings.TrimSpace(d.Arguments), `--home "`)
	if !ok {
		return ""
	}
	home = strings.TrimSuffix(home, `"`)
	// Undoes the doubling XML() does.
	if strings.HasSuffix(home, `\\`) {
		home = strings.TrimSuffix(home, `\`)
	}
	return home
}
