//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var (
	winspool               = syscall.NewLazyDLL("winspool.drv")
	procOpenPrinterW       = winspool.NewProc("OpenPrinterW")
	procClosePrinter       = winspool.NewProc("ClosePrinter")
	procStartDocPrinterW   = winspool.NewProc("StartDocPrinterW")
	procEndDocPrinter      = winspool.NewProc("EndDocPrinter")
	procStartPagePrinter   = winspool.NewProc("StartPagePrinter")
	procEndPagePrinter     = winspool.NewProc("EndPagePrinter")
	procWritePrinter       = winspool.NewProc("WritePrinter")
	procEnumPrintersW      = winspool.NewProc("EnumPrintersW")
	procGetDefaultPrinterW = winspool.NewProc("GetDefaultPrinterW")

	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleTitleW = kernel32.NewProc("SetConsoleTitleW")
	procGetConsoleMode   = kernel32.NewProc("GetConsoleMode")
	procSetConsoleMode   = kernel32.NewProc("SetConsoleMode")
	procCreateMutexW     = kernel32.NewProc("CreateMutexW")
	procCloseHandle      = kernel32.NewProc("CloseHandle")
)

type docInfo1 struct {
	DocName    *uint16
	OutputFile *uint16
	Datatype   *uint16
}

func isPort(p string) bool {
	u := strings.ToUpper(strings.TrimSpace(p))
	if !(strings.HasPrefix(u, "COM") || strings.HasPrefix(u, "LPT")) || len(u) < 4 || len(u) > 6 {
		return false
	}
	for _, r := range u[3:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// printRaw sends bytes as-is to a Windows printer (RAW), or to a COM/LPT port.
func printRaw(printer, doc string, data []byte) error {
	if isPort(printer) {
		f, err := os.OpenFile(`\\.\`+strings.ToUpper(strings.TrimSpace(printer)), os.O_WRONLY, 0)
		if err != nil {
			return fmt.Errorf("port %s inaccessible (peut-être utilisé par la caisse en ce moment) : %v", printer, err)
		}
		defer f.Close()
		_, err = f.Write(data)
		return err
	}
	name, err := syscall.UTF16PtrFromString(printer)
	if err != nil {
		return err
	}
	var h syscall.Handle
	r, _, e := procOpenPrinterW.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&h)), 0)
	if r == 0 {
		return fmt.Errorf("imprimante « %s » introuvable (%v)", printer, e)
	}
	defer procClosePrinter.Call(uintptr(h))

	docName, _ := syscall.UTF16PtrFromString(doc)
	dataType, _ := syscall.UTF16PtrFromString("RAW")
	di := &docInfo1{DocName: docName, Datatype: dataType}
	r, _, e = procStartDocPrinterW.Call(uintptr(h), 1, uintptr(unsafe.Pointer(di)))
	runtime.KeepAlive(di)
	if r == 0 {
		return fmt.Errorf("Windows refuse l'impression sur « %s » (%v)", printer, e)
	}
	defer procEndDocPrinter.Call(uintptr(h))
	if r, _, e = procStartPagePrinter.Call(uintptr(h)); r == 0 {
		return fmt.Errorf("Windows refuse l'impression (%v)", e)
	}
	for len(data) > 0 {
		chunk := data[:min(len(data), 32*1024)]
		var written uint32
		r, _, e = procWritePrinter.Call(uintptr(h), uintptr(unsafe.Pointer(&chunk[0])), uintptr(len(chunk)), uintptr(unsafe.Pointer(&written)))
		if r == 0 || written == 0 {
			return fmt.Errorf("erreur d'envoi à l'imprimante (%v)", e)
		}
		data = data[written:]
	}
	procEndPagePrinter.Call(uintptr(h))
	return nil
}

type printerInfo4 struct {
	PrinterName *uint16
	ServerName  *uint16
	Attributes  uint32
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var s []uint16
	for ptr := unsafe.Pointer(p); ; ptr = unsafe.Add(ptr, 2) {
		c := *(*uint16)(ptr)
		if c == 0 {
			break
		}
		s = append(s, c)
	}
	return syscall.UTF16ToString(s)
}

// listPrinters returns the installed printers and the default one.
func listPrinters() ([]string, string) {
	const flags = 2 | 4 // PRINTER_ENUM_LOCAL | PRINTER_ENUM_CONNECTIONS
	var needed, returned uint32
	procEnumPrintersW.Call(flags, 0, 4, 0, 0, uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&returned)))
	var names []string
	if needed > 0 {
		buf := make([]uint64, (needed+7)/8) // 8-byte aligned buffer
		r, _, _ := procEnumPrintersW.Call(flags, 0, 4, uintptr(unsafe.Pointer(&buf[0])), uintptr(needed),
			uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&returned)))
		if r != 0 {
			infos := unsafe.Slice((*printerInfo4)(unsafe.Pointer(&buf[0])), returned)
			for _, pi := range infos {
				if n := utf16PtrToString(pi.PrinterName); n != "" {
					names = append(names, n)
				}
			}
		}
		runtime.KeepAlive(buf)
	}
	def := ""
	n := uint32(1024)
	db := make([]uint16, n)
	if r, _, _ := procGetDefaultPrinterW.Call(uintptr(unsafe.Pointer(&db[0])), uintptr(unsafe.Pointer(&n))); r != 0 {
		def = syscall.UTF16ToString(db)
	}
	return names, def
}

// printViaDriver prints the PNG through the normal Windows printer driver (System.Drawing).
const psPrint = `param([string]$Png, [string]$Printer, [string]$DocName, [double]$Dpi)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
$img = [System.Drawing.Image]::FromFile($Png)
try {
  $pd = New-Object System.Drawing.Printing.PrintDocument
  $pd.PrinterSettings.PrinterName = $Printer
  if (-not $pd.PrinterSettings.IsValid) { throw "Imprimante introuvable : $Printer" }
  $pd.DocumentName = $DocName
  $pd.PrintController = New-Object System.Drawing.Printing.StandardPrintController
  $wIn = $img.Width / $Dpi
  $hIn = $img.Height / $Dpi
  $pd.DefaultPageSettings.PaperSize = New-Object System.Drawing.Printing.PaperSize('Ticket', [int][Math]::Ceiling($wIn * 100), [int][Math]::Ceiling($hIn * 100) + 20)
  $pd.DefaultPageSettings.Margins = New-Object System.Drawing.Printing.Margins(0, 0, 0, 0)
  $pd.OriginAtMargins = $false
  $state = @{ Offset = 0.0 }
  $pd.add_PrintPage({
    param($sender, $e)
    $g = $e.Graphics
    $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::NearestNeighbor
    $g.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::Half
    $area = $e.PageSettings.PrintableArea
    $areaW = $area.Width
    if ($areaW -le 0) { $areaW = $wIn * 100 }
    $destW = [Math]::Min($wIn * 100, $areaW)
    $pxPerUnit = $img.Width / $destW
    $pageH = $area.Height
    if ($pageH -le 0) { $pageH = $hIn * 100 + 20 }
    $srcH = [Math]::Min($img.Height - $state.Offset, $pageH * $pxPerUnit)
    $destH = $srcH / $pxPerUnit
    $x = [Math]::Max(0, ($areaW - $destW) / 2)
    $src = New-Object System.Drawing.RectangleF(0, $state.Offset, $img.Width, $srcH)
    $dst = New-Object System.Drawing.RectangleF($x, 0, $destW, $destH)
    $g.DrawImage($img, $dst, $src, [System.Drawing.GraphicsUnit]::Pixel)
    $state.Offset = $state.Offset + $srcH
    $e.HasMorePages = ($state.Offset -lt ($img.Height - 1))
  })
  $pd.Print()
} finally {
  $img.Dispose()
}
`

func runPowerShell(script string, args ...string) (string, error) {
	dir, err := os.MkdirTemp("", "commandes-web-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	ps1 := filepath.Join(dir, "script.ps1")
	// UTF-8 with BOM so Windows PowerShell 5 reads accents correctly
	if err := os.WriteFile(ps1, append([]byte{0xEF, 0xBB, 0xBF}, []byte(script)...), 0o600); err != nil {
		return "", err
	}
	cmdArgs := append([]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", ps1}, args...)
	out, err := exec.Command("powershell.exe", cmdArgs...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func printViaDriver(printer, doc string, png []byte, dpi int) error {
	if isPort(printer) {
		return fmt.Errorf("le mode « windows » ne fonctionne pas avec un port %s : utilisez le mode « escpos »", printer)
	}
	f, err := os.CreateTemp("", "ticket-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(png); err != nil {
		f.Close()
		return err
	}
	f.Close()
	out, err := runPowerShell(psPrint, "-Png", f.Name(), "-Printer", printer, "-DocName", doc, "-Dpi", fmt.Sprint(dpi))
	if err != nil {
		return fmt.Errorf("impression via le pilote Windows impossible : %v %s", err, short(out))
	}
	return nil
}

const psShortcuts = `param([string]$Exe)
$ErrorActionPreference = 'Stop'
$shell = New-Object -ComObject WScript.Shell
foreach ($folder in @([Environment]::GetFolderPath('Startup'), [Environment]::GetFolderPath('Desktop'))) {
  $lnk = $shell.CreateShortcut((Join-Path $folder 'Commandes Web.lnk'))
  $lnk.TargetPath = $Exe
  $lnk.WorkingDirectory = Split-Path $Exe
  $lnk.WindowStyle = 7
  $lnk.Description = 'Imprime automatiquement les commandes Shopify'
  $lnk.Save()
}
`

// installShortcuts makes the program start with Windows (minimized) and puts an icon on the desktop.
func installShortcuts(exe string) error {
	out, err := runPowerShell(psShortcuts, "-Exe", exe)
	if err != nil {
		return fmt.Errorf("%v %s", err, short(out))
	}
	return nil
}

func setConsoleTitle(s string) {
	if p, err := syscall.UTF16PtrFromString(s); err == nil {
		procSetConsoleTitleW.Call(uintptr(unsafe.Pointer(p)))
	}
}

// disableQuickEdit stops a mouse click in the console from pausing the program.
func disableQuickEdit() {
	h, err := syscall.GetStdHandle(syscall.STD_INPUT_HANDLE)
	if err != nil {
		return
	}
	var mode uint32
	if r, _, _ := procGetConsoleMode.Call(uintptr(h), uintptr(unsafe.Pointer(&mode))); r == 0 {
		return
	}
	mode &^= 0x0040 // ENABLE_QUICK_EDIT_MODE
	mode |= 0x0080  // ENABLE_EXTENDED_FLAGS
	procSetConsoleMode.Call(uintptr(h), uintptr(mode))
}

var instanceMutex uintptr // held as long as the program runs

// singleInstance returns false if the program is already running.
func singleInstance() bool {
	name, _ := syscall.UTF16PtrFromString(`Local\CommandesWeb-Shopify-Tickets`)
	r, _, e := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if r == 0 {
		return true
	}
	if errno, ok := e.(syscall.Errno); ok && errno == 183 { // ERROR_ALREADY_EXISTS
		procCloseHandle.Call(r)
		return false
	}
	instanceMutex = r
	return true
}

// releaseInstance lets the new version start before this one has ended.
func releaseInstance() {
	if instanceMutex != 0 {
		procCloseHandle.Call(instanceMutex)
		instanceMutex = 0
	}
}

func runningFromTemp(exe string) bool {
	l := strings.ToLower(exe)
	return strings.Contains(l, `\appdata\local\temp\`) || strings.Contains(l, `\temporary internet files\`)
}
