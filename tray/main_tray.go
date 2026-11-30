//go:build !setup

package main

// sttray.exe. The same folder also builds the setup program with -tags setup
// (setup_main.go).
func main() { trayMain() }
