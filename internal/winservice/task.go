// Package winservice is what runs Admiral at logon on Windows: the task, the restarts and the processes.
package winservice

import (
	"encoding/binary"
	"html"
	"strings"
	"unicode/utf16"
)

// Folder is the task folder; deleting the last task leaves it, as schtasks can't remove one.
const Folder = `\Admiral\`

// Task is what the logon task is made from; the paths are absolute Windows paths.
type Task struct {
	SID     string
	Program string
	Home    string // ADMIRAL_HOME as set at install; empty when unset
}

// Name is the user's task in Admiral's folder.
func Name(sid string) string { return Folder + sid }

// RootName is the user's task when they can't create the folder.
func RootName(sid string) string { return `\Admiral-` + sid }

// XML is the task definition schtasks reads: UTF-16 with a BOM.
// admiralw restarts a crashed server; RestartOnFailure did not bring a killed admiralw back, so that waits for a logon or `service start`.
// Priority 4 keeps the default, 7, off every ship.
func (t Task) XML() []byte {
	x := html.EscapeString
	arguments := ""
	if t.Home != "" {
		home := t.Home
		// A backslash would escape the closing quote.
		if strings.HasSuffix(home, `\`) {
			home += `\`
		}
		arguments = "\n      <Arguments>" + x(`--home "`+home+`"`) + "</Arguments>"
	}
	body := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>` + x(t.SID) + `</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + x(t.SID) + `</UserId>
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
      <Command>` + x(t.Program) + `</Command>` + arguments + `
    </Exec>
  </Actions>
</Task>
`
	out := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(body)) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}
