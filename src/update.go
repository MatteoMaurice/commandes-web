package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// versionMark holds the version of the program. It is also how the version of another
// CommandesWeb.exe is read without running it. Increase it for every new version.
var versionMark = "CommandesWeb-version:2026.12.25.2;"

var versionRe = regexp.MustCompile(`CommandesWeb-version:(\d+(?:\.\d+)+);`)

func version() string { return versionRe.FindStringSubmatch(versionMark)[1] }

// updateURL is the zip at the root of this repository, made by publier.sh.
const updateURL = "https://raw.githubusercontent.com/MatteoMaurice/commandes-web/main/CommandesWeb.zip"

const maxUpdateSize = 64 << 20

// newer reports whether version a is more recent than b ("2026.12.25.2" > "2026.12.25.1").
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(x), len(y)); i++ {
		var n, m int
		if i < len(x) {
			n, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			m, _ = strconv.Atoi(y[i])
		}
		if n != m {
			return n > m
		}
	}
	return false
}

type update struct {
	version string
	exe     []byte
	readme  []byte
	from    string
}

// readUpdate looks into a CommandesWeb zip.
func readUpdate(data []byte, from string) (*update, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	u := &update{from: from}
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		base := path.Base(name)
		if strings.Contains(name, "__MACOSX") || (base != "CommandesWeb.exe" && base != "LISEZ-MOI.txt") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r, maxUpdateSize)) // also checks the zip's checksum
		r.Close()
		if err != nil {
			return nil, err
		}
		if base == "CommandesWeb.exe" {
			u.exe = b
		} else {
			u.readme = b
		}
	}
	for _, m := range versionRe.FindAllSubmatch(u.exe, -1) { // normally only one; updateSelf then asks the program itself
		if v := string(m[1]); u.version == "" || newer(v, u.version) {
			u.version = v
		}
	}
	if u.version == "" {
		return nil, errors.New("pas de version reconnue")
	}
	return u, nil
}

// findUpdate returns the most recent version found online or in the Downloads and Desktop folders (nil if none).
func findUpdate(ctx context.Context) *update {
	var best *update
	keep := func(data []byte, from string) {
		if u, err := readUpdate(data, from); err == nil && (best == nil || newer(u.version, best.version)) {
			best = u
		}
	}
	url := updateURL
	if test := os.Getenv("COMMANDESWEB_MAJ_URL"); test != "" { // only for automated tests
		url = test
	}
	if req, err := http.NewRequestWithContext(ctx, "GET", url, nil); err == nil {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			if resp.StatusCode == 200 {
				if b, err := io.ReadAll(io.LimitReader(resp.Body, maxUpdateSize)); err == nil {
					keep(b, "internet")
				}
			}
			resp.Body.Close()
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, folder := range []string{"Downloads", "Desktop"} {
			files, _ := filepath.Glob(filepath.Join(home, folder, "CommandesWeb*.zip"))
			for _, p := range files {
				if fi, err := os.Stat(p); err == nil && fi.Size() < maxUpdateSize {
					if b, err := os.ReadFile(p); err == nil {
						keep(b, p)
					}
				}
			}
		}
	}
	return best
}

// updateSelf is the "maj" command: find a newer version, check that it runs, swap it in, restart.
func (a *App) updateSelf(ctx context.Context) {
	fmt.Println("  Recherche d'une nouvelle version…")
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	u := findUpdate(cctx)
	if u == nil || !newer(u.version, version()) {
		a.logLine("Pas de version plus récente que la vôtre (%s), ni sur internet ni dans Téléchargements.", version())
		return
	}
	next := filepath.Join(filepath.Dir(a.exe), "CommandesWeb-nouvelle.exe")
	previous := filepath.Join(filepath.Dir(a.exe), "CommandesWeb-ancienne.exe")
	if err := writeFileAtomic(next, u.exe); err != nil {
		a.logLine("[!] Mise à jour impossible : %v", err)
		return
	}
	defer os.Remove(next)
	_ = os.Chmod(next, 0o755)
	tctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	out, err := exec.CommandContext(tctx, next, "-version").Output()
	if err != nil || !strings.Contains(string(out), u.version) {
		a.logLine("[!] La version %s ne démarre pas sur ce PC (bloquée par l'antivirus ?). Rien n'a changé. (%v)", u.version, err)
		return
	}

	// a running program can't be overwritten on Windows, but it can be renamed
	_ = os.Remove(previous)
	if err := os.Rename(a.exe, previous); err != nil {
		a.logLine("[!] Mise à jour impossible : %v. Rien n'a changé.", err)
		return
	}
	back := func(why any) {
		_ = os.Remove(a.exe)
		if err := os.Rename(previous, a.exe); err != nil {
			a.logLine("[!] Renommez CommandesWeb-ancienne.exe en CommandesWeb.exe (%v).", err)
		}
		singleInstance()
		a.logLine("[!] La mise à jour a échoué (%v) : l'ancienne version continue.", why)
	}
	if err := os.Rename(next, a.exe); err != nil {
		back(err)
		return
	}
	a.logLine("Mise à jour de la version %s à la version %s, redémarrage…", version(), u.version)
	releaseInstance()
	cmd := exec.Command(a.exe)
	cmd.Dir = filepath.Dir(a.exe)
	cmd.Env = append(os.Environ(), "COMMANDESWEB_VIENT_DE="+version())
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		back(err)
		return
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		back(err)
	case <-time.After(3 * time.Second):
		if len(u.readme) > 0 {
			_ = os.WriteFile(filepath.Join(a.dir, "LISEZ-MOI.txt"), u.readme, 0o644)
		}
		os.Exit(0) // the new version goes on in this same window
	}
}
