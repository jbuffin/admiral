package main

import "github.com/jbuffin/admiral/internal/elevation"

// isElevated is replaced only by the gate's tests; nothing a user can set turns the check off.
var isElevated = elevation.Current
