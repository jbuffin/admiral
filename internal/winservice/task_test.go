// Tests of the logon task's definition.
package winservice

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
)

const testSID = "S-1-5-21-1000-2000-3000-1001"

// decode reads the UTF-16LE file schtasks takes.
func decode(t *testing.T, b []byte) string {
	t.Helper()
	if !bytes.HasPrefix(b, []byte{0xff, 0xfe}) || len(b)%2 != 0 {
		t.Fatalf("not UTF-16LE with a BOM: % x", b[:min(len(b), 8)])
	}
	u := make([]uint16, len(b)/2-1)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2+2*i:])
	}
	return string(utf16.Decode(u))
}

const golden = `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>S-1-5-21-1000-2000-3000-1001</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-21-1000-2000-3000-1001</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>4</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>3</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>C:\Program Files\Admiral &amp; co\admiralw.exe</Command>
      <Arguments>--home &#34;D:\admiral home&#34;</Arguments>
    </Exec>
  </Actions>
</Task>
`

func TestTheTaskRunsAdmiralwAtThisUsersLogonWithTheHomeSetAtInstall(t *testing.T) {
	got := decode(t, Task{SID: testSID, Program: `C:\Program Files\Admiral & co\admiralw.exe`, Home: `D:\admiral home`}.XML())
	if got = strings.ReplaceAll(got, "\r\n", "\n"); got != golden {
		t.Errorf("task XML:\n%s", got)
	}
}

func TestATaskWithNoHomeSetPassesNoArguments(t *testing.T) {
	got := decode(t, Task{SID: testSID, Program: `C:\admiral\admiralw.exe`}.XML())
	if !strings.Contains(got, `<Command>C:\admiral\admiralw.exe</Command>`) || strings.Contains(got, "<Arguments>") {
		t.Errorf("task XML:\n%s", got)
	}
}

// A backslash before the closing quote would make it part of the path.
func TestAHomeAtADriveRootKeepsItsClosingQuote(t *testing.T) {
	got := decode(t, Task{SID: testSID, Program: `C:\admiral\admiralw.exe`, Home: `D:\`}.XML())
	if want := `<Arguments>--home &#34;D:\\&#34;</Arguments>`; !strings.Contains(got, want) {
		t.Errorf("task XML lacks %s:\n%s", want, got)
	}
}

func TestEachUserHasATaskOfTheirOwn(t *testing.T) {
	if got, want := Name(testSID), `\Admiral\`+testSID; got != want {
		t.Errorf("Name = %q, want %q", got, want)
	}
	if got, want := RootName(testSID), `\Admiral-`+testSID; got != want {
		t.Errorf("RootName = %q, want %q", got, want)
	}
}

// As Task Scheduler writes a task back: it says UTF-16 and isn't, ends lines its own way, drops defaults and
// names the trigger's user.
const readBack = "<?xml version=\"1.0\" encoding=\"UTF-16\"?>\r\r\n" +
	`<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Principals>
    <Principal id="Author">
      <UserId>` + testSID + `</UserId>
      <LogonType>InteractiveToken</LogonType>
    </Principal>
  </Principals>
  <Triggers>
    <LogonTrigger>
      <UserId>PC\Ren` + "\x82" + `e</UserId>
    </LogonTrigger>
  </Triggers>
  <Actions Context="Author">
    <Exec>
      <Command>C:\admiral\admiralw.exe</Command>
      <Arguments>--home "D:\\"</Arguments>
    </Exec>
  </Actions>
</Task>
`

func TestATaskReadBackIsUnderstoodAsSchtasksWritesIt(t *testing.T) {
	d, err := ReadDefinition(readBack)
	if err != nil {
		t.Fatal(err)
	}
	if !d.RunsOnlyAs(testSID) {
		t.Errorf("principals = %+v", d.Principals)
	}
	if d.Command != `C:\admiral\admiralw.exe` || d.Home() != `D:\` {
		t.Errorf("command %q, home %q", d.Command, d.Home())
	}
}

func TestATaskReadsBackFromTheFileItWasMadeFrom(t *testing.T) {
	d, err := ReadDefinition(string(Task{SID: testSID, Program: `C:\a & b\admiralw.exe`, Home: `D:\admiral home`}.XML()))
	if err != nil {
		t.Fatal(err)
	}
	if !d.RunsOnlyAs(testSID) || d.Command != `C:\a & b\admiralw.exe` || d.Home() != `D:\admiral home` {
		t.Errorf("read %+v", d)
	}
}

func TestOnlyALeastPrivilegeTaskOfTheUserRunsOnlyAsThem(t *testing.T) {
	user := func(id, level string) string {
		return `<Principal><UserId>` + id + `</UserId><RunLevel>` + level + `</RunLevel></Principal>`
	}
	for name, principals := range map[string]string{
		"another user":            user("S-1-5-18", "LeastPrivilege"),
		"elevated":                user(testSID, "HighestAvailable"),
		"a group":                 `<Principal><GroupId>S-1-5-32-545</GroupId></Principal>`,
		"a group beside the user": `<Principal><UserId>` + testSID + `</UserId><GroupId>S-1-5-32-544</GroupId></Principal>`,
		"two":                     user(testSID, "LeastPrivilege") + user("S-1-5-18", "LeastPrivilege"),
		"none":                    "",
	} {
		d, err := ReadDefinition(`<Task><Principals>` + principals + `</Principals></Task>`)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d.RunsOnlyAs(testSID) {
			t.Errorf("%s: taken for the user's own", name)
		}
	}
	if _, err := ReadDefinition("ERROR: nothing"); err == nil {
		t.Error("read a task from what isn't one")
	}
}
