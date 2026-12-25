//go:build !windows

package main

// Stand-ins so the program can be built and tested on Linux/macOS:
// "printing" writes files into ./sortie-test/.

import (
	"os"
	"path/filepath"
	"strings"
)

func testOutDir() string {
	d := filepath.Join(".", "sortie-test")
	_ = os.MkdirAll(d, 0o755)
	return d
}

func safeName(s string) string {
	return strings.NewReplacer("#", "", " ", "-", "/", "-", "\\", "-", ":", "-").Replace(s)
}

func printRaw(printer, doc string, data []byte) error {
	return os.WriteFile(filepath.Join(testOutDir(), safeName(doc)+".escpos.bin"), data, 0o644)
}

func printViaDriver(printer, doc string, png []byte, dpi int) error {
	return os.WriteFile(filepath.Join(testOutDir(), safeName(doc)+".pilote.png"), png, 0o644)
}

func listPrinters() ([]string, string) {
	return []string{"Imprimante ticket (test)", "Microsoft Print to PDF"}, "Imprimante ticket (test)"
}

func installShortcuts(exe string) error { return nil }
func setConsoleTitle(s string)          {}
func disableQuickEdit()                 {}
func singleInstance() bool              { return true }
func releaseInstance()                  {}
func runningFromTemp(exe string) bool   { return false }
func isPort(p string) bool              { return false }
