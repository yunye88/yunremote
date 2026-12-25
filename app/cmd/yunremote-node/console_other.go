//go:build !windows

package main

import "time"

func setConsole()         {}
func nowClock() string    { return time.Now().Format("15:04:05") }
