package station

import (
	"errors"
	"testing"
)

func fakeRun(outputs map[string]string) func(string, ...string) ([]byte, error) {
	return func(name string, args ...string) ([]byte, error) {
		key := name
		for _, a := range args {
			key += " " + a
		}
		if out, ok := outputs[key]; ok {
			return []byte(out), nil
		}
		return nil, errors.New("not found: " + key)
	}
}

func fakeFiles(files map[string]string) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		if body, ok := files[path]; ok {
			return []byte(body), nil
		}
		return nil, errors.New("no such file: " + path)
	}
}

func TestALinuxStationReadsItsPrettyHostnameFromHostnamectl(t *testing.T) {
	l := lookupFor("linux", fakeRun(map[string]string{"hostnamectl --pretty": "Jason's Workstation\n"}), fakeFiles(nil))
	if got, err := l.ComputerName(); err != nil || got != "Jason's Workstation" {
		t.Errorf("pretty name = %q, %v", got, err)
	}
}

func TestALinuxStationWithoutHostnamectlReadsMachineInfo(t *testing.T) {
	info := "# comment\nICON_NAME=computer-laptop\nPRETTY_HOSTNAME=\"Studio \\\"Two\\\"\"\n"
	l := lookupFor("linux", fakeRun(nil), fakeFiles(map[string]string{"/etc/machine-info": info}))
	if got, err := l.ComputerName(); err != nil || got != `Studio "Two"` {
		t.Errorf("pretty name = %q, %v, want the quoted value unescaped", got, err)
	}
}

func TestALinuxStationWithNoPrettyHostnameReportsNone(t *testing.T) {
	l := lookupFor("linux", fakeRun(map[string]string{"hostnamectl --pretty": "\n"}), fakeFiles(map[string]string{"/etc/machine-info": "ICON_NAME=computer\n"}))
	if got, err := l.ComputerName(); err == nil {
		t.Errorf("pretty name = %q, want an error so the hostname is used", got)
	}
}

func TestAMacStationAsksScutil(t *testing.T) {
	l := lookupFor("darwin", fakeRun(map[string]string{"scutil --get ComputerName": "Jason's Mac\n"}), fakeFiles(nil))
	if got, err := l.ComputerName(); err != nil || got != "Jason's Mac\n" {
		t.Errorf("computer name = %q, %v", got, err)
	}
}

func TestTheSystemLookupOfAWindowsPCAsksNoScutilAndCallsAGeneratedNamePC(t *testing.T) {
	l := lookupFor("windows", fakeRun(map[string]string{"scutil --get ComputerName": "From scutil"}), fakeFiles(nil))
	if got, _ := l.ComputerName(); got == "From scutil" {
		t.Error("a Windows PC asked scutil for its name")
	}
	l.ComputerName = func() (string, error) { return "DESKTOP-4F2K9", nil }
	got, err := Load(t.TempDir(), l)
	if err != nil || got.Name != "PC" {
		t.Errorf("Name = %q, %v, want PC", got.Name, err)
	}
}
