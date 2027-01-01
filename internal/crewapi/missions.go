package crewapi

import "os"

// Behind a variable so a test can make removing one file fail after the other is written.
var removeMission = os.Remove
