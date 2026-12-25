// Commandes Web: prints a ticket on the shop's receipt printer for every new Shopify order.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
)

func main() {
	preview := flag.String("apercu", "", "écrire des aperçus PNG du ticket dans ce dossier, puis quitter")
	reconfig := flag.Bool("config", false, "refaire l'installation")
	test := flag.Bool("test", false, "imprimer un ticket d'essai, puis quitter")
	listOnly := flag.Bool("imprimantes", false, "afficher la liste des imprimantes installées, puis quitter")
	showVersion := flag.Bool("version", false, "afficher la version, puis quitter")
	flag.Parse()

	if *showVersion {
		fmt.Println(versionMark)
		return
	}

	if *listOnly {
		printers, def := listPrinters()
		fmt.Println("Imprimantes installées :")
		for _, p := range printers {
			mark := ""
			if p == def {
				mark = "   (par défaut)"
			}
			fmt.Printf("  - %s%s\n", p, mark)
		}
		return
	}

	if *preview != "" {
		opt := ticketOptions{Width: 576, ShopName: "Ma Boutique", StoreHandle: "ma-boutique"}
		if err := writePreviews(*preview, opt); err != nil {
			fmt.Println("Erreur :", err)
			os.Exit(1)
		}
		fmt.Println("Aperçus écrits dans", *preview)
		return
	}

	setConsoleTitle("Commandes Web")
	a := &App{in: bufio.NewReader(os.Stdin)}
	exe, err := os.Executable()
	if err == nil {
		if r, err2 := filepath.EvalSymlinks(exe); err2 == nil {
			exe = r
		}
	}
	a.exe = exe
	a.dir = dataDir(exe)
	defer func() {
		if r := recover(); r != nil {
			a.journal(fmt.Sprintf("ARRÊT sur erreur : %v\n%s", r, debug.Stack()))
			a.fatal("Erreur inattendue (détails dans journal.txt). Relancez « Commandes Web » depuis le bureau.")
		}
	}()

	if runningFromTemp(exe) {
		a.fatal("Le programme est lancé depuis l'intérieur du fichier ZIP.\n      Faites d'abord : clic droit sur le ZIP > « Extraire tout… », puis lancez CommandesWeb.exe depuis le dossier extrait.")
	}
	if !singleInstance() {
		a.fatal("Commandes Web est déjà ouvert : regardez dans la barre des tâches, en bas de l'écran.")
	}

	cfg, err := loadConfig(a.dir)
	a.cfg = cfg
	if *reconfig || !cfg.complete() || cfg.fromOtherPC() {
		a.setup(*reconfig)
	} else {
		a.st = loadState(a.dir)
		a.shop = newShopify(a.cfg)
	}
	if a.st == nil {
		a.st = loadState(a.dir)
	}

	if *test {
		o := sampleOrder()
		o.Test = true
		if err := a.printOrder(o); err != nil {
			a.fatal("Impression impossible : %v", err)
		}
		fmt.Println("Ticket d'essai envoyé à", a.cfg.Printer)
		return
	}
	a.run()
}

// dataDir is where config.json / etat.json / journal.txt live: next to the program,
// or in %APPDATA%\CommandesWeb if that folder is read-only.
func dataDir(exe string) string {
	dir := filepath.Dir(exe)
	probe := filepath.Join(dir, ".test-ecriture")
	if f, err := os.Create(probe); err == nil {
		f.Close()
		os.Remove(probe)
		return dir
	}
	if base, err := os.UserConfigDir(); err == nil {
		d := filepath.Join(base, "CommandesWeb")
		if os.MkdirAll(d, 0o755) == nil {
			return d
		}
	}
	return dir
}

func writePreviews(dir string, opt ticketOptions) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for i, o := range sampleOrders() {
		img := renderTicket(o, opt)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("ticket-%d.png", i+1)), encodePNG(img), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("apercu-%d.png", i+1)), encodePNG(mockup(img)), 0o644); err != nil {
			return err
		}
	}
	return nil
}
