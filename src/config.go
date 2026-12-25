package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config is stored in config.json next to the program.
type Config struct {
	Shop         string `json:"boutique"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	Token        string `json:"jeton,omitempty"` // token of an old "legacy" custom app (shpat_...), instead of client id/secret
	APIVersion   string `json:"version_api"`
	Printer      string `json:"imprimante"`
	Mode         string `json:"mode"` // "escpos" (direct, best), "windows" (through the printer driver) or "png" (save images)
	Width        int    `json:"largeur_points"`
	Cut          bool   `json:"couper_papier"`
	Interval     int    `json:"intervalle_secondes"`
	CatchUpHours int    `json:"rattrapage_heures"`
	PrintTests   bool   `json:"imprimer_commandes_test"`
	Copies       int    `json:"copies"`
	ShopName     string `json:"nom_sur_ticket"`
	DPI          int    `json:"dpi_mode_windows"`
	PC           string `json:"pc,omitempty"` // computer the printer was chosen on
}

// How long printed orders are remembered. Must stay longer than the catch-up window,
// otherwise old orders would print twice.
const stateRetention = 40 * 24 * time.Hour

const maxCatchUpHours = 30 * 24

func defaultConfig() *Config {
	return &Config{
		APIVersion:   "2026-10",
		Mode:         "escpos",
		Width:        576,
		Cut:          true,
		Interval:     30,
		CatchUpHours: 14 * 24,
		PrintTests:   true,
		Copies:       1,
		DPI:          203,
	}
}

// hasAccess reports whether the Shopify part of the setup is done.
func (c *Config) hasAccess() bool {
	return c.Shop != "" && (c.Token != "" || (c.ClientID != "" && c.ClientSecret != ""))
}

func (c *Config) complete() bool {
	return c.hasAccess() && c.Printer != ""
}

func computerName() string {
	n, _ := os.Hostname()
	return n
}

// fromOtherPC reports that this folder was set up on another computer and copied here:
// its printer means nothing on this one.
func (c *Config) fromOtherPC() bool {
	return c.PC != "" && !strings.EqualFold(c.PC, computerName())
}

func (c *Config) sanitize() {
	d := defaultConfig()
	if c.APIVersion == "" {
		c.APIVersion = d.APIVersion
	}
	switch c.Mode {
	case "escpos", "windows", "png":
	default:
		c.Mode = d.Mode
	}
	if c.Width < 200 || c.Width > 1000 {
		c.Width = d.Width
	}
	if c.Interval < 10 {
		c.Interval = 10
	}
	if c.CatchUpHours <= 0 {
		c.CatchUpHours = d.CatchUpHours
	}
	c.CatchUpHours = min(c.CatchUpHours, maxCatchUpHours)
	if c.Copies < 1 || c.Copies > 5 {
		c.Copies = 1
	}
	if c.DPI < 100 || c.DPI > 600 {
		c.DPI = d.DPI
	}
	c.Shop = normalizeShop(c.Shop)
}

// normalizeShop accepts "xxx", "xxx.myshopify.com", "https://xxx.myshopify.com/admin"
// or "https://admin.shopify.com/store/xxx/..." and returns "xxx.myshopify.com".
func normalizeShop(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 { // an address copied from the browser can end with ?ui_locales=fr
		s = s[:i]
	}
	if i := strings.Index(s, "admin.shopify.com/store/"); i >= 0 {
		s = s[i+len("admin.shopify.com/store/"):]
		s, _, _ = strings.Cut(s, "/")
		return s + ".myshopify.com"
	}
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s, _, _ = strings.Cut(s, "/")
	if !strings.Contains(s, ".") {
		s += ".myshopify.com"
	}
	return s
}

func loadConfig(dir string) (*Config, error) {
	path := filepath.Join(dir, "config.json")
	var firstErr error
	for _, p := range []string{path, path + ".bak"} { // .bak: in case a power cut damaged the file
		c := defaultConfig()
		b, err := os.ReadFile(p)
		if err == nil {
			err = json.Unmarshal(b, c)
		}
		if err == nil {
			c.sanitize()
			return c, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return defaultConfig(), firstErr
}

func (c *Config) save(dir string) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	path := filepath.Join(dir, "config.json")
	if err := writeFileAtomic(path, b); err != nil {
		return err
	}
	return writeFileAtomic(path+".bak", b)
}

// State remembers which orders were already printed (etat.json).
type State struct {
	Start   time.Time            `json:"debut"`                 // orders created before this are never printed automatically
	Checked time.Time            `json:"derniere_verification"` // last successful check
	Printed map[string]time.Time `json:"deja_imprimees"`
	Last    string               `json:"dernier_ticket,omitempty"` // number of the last ticket that came out, for "reprint"

	damaged bool // the file existed but neither it nor its backup could be read
}

func loadState(dir string) *State {
	path := filepath.Join(dir, "etat.json")
	damaged := false
	for _, p := range []string{path, path + ".bak"} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		st := &State{}
		if json.Unmarshal(b, st) == nil && !st.Start.IsZero() {
			if st.Printed == nil {
				st.Printed = map[string]time.Time{}
			}
			return st
		}
		damaged = true
	}
	return &State{Printed: map[string]time.Time{}, damaged: damaged}
}

func (st *State) save(dir string) error {
	cutoff := time.Now().Add(-stateRetention)
	for id, t := range st.Printed {
		if t.Before(cutoff) {
			delete(st.Printed, id)
		}
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	path := filepath.Join(dir, "etat.json")
	// keep the previous good version, so there is always one readable copy
	if old, err := os.ReadFile(path); err == nil && json.Valid(old) {
		_ = writeFileAtomic(path+".bak", old)
	}
	return writeFileAtomic(path, b)
}

// writeFileAtomic replaces a file in one go: a power cut leaves either the old
// version or the new one, never half of it.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync() // really on the disk before the old file is replaced
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// an antivirus may hold the file for an instant on Windows: try a few times
	for i := 0; ; i++ {
		if err = os.Rename(tmp, path); err == nil || i == 5 {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}
