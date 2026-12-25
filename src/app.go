package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
	"unicode"
)

type App struct {
	dir      string
	exe      string
	cfg      *Config
	st       *State
	shop     *Shopify
	shopName string
	in       *bufio.Reader
	last     *Order // last ticket that came out, for "reprint"
	lastErr  string
	warnPII  bool
	warnGap  bool
}

// ---------- console helpers ----------

func (a *App) logLine(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Printf("  %s  %s\n", time.Now().Format("15:04"), msg)
	a.journal(msg)
}

func (a *App) journal(msg string) {
	path := filepath.Join(a.dir, "journal.txt")
	if fi, err := os.Stat(path); err == nil && fi.Size() > 2<<20 {
		_ = os.Rename(path, filepath.Join(a.dir, "journal-ancien.txt"))
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s\r\n", time.Now().Format("2006-01-02 15:04:05"), msg)
}

func (a *App) problem(msg string) {
	if msg == a.lastErr {
		return
	}
	a.lastErr = msg
	a.logLine("[!] %s", msg)
	fmt.Printf("         Nouvel essai automatique toutes les %d secondes.\n", a.cfg.Interval)
}

func (a *App) readLine() (string, error) {
	s, err := a.in.ReadString('\n')
	if err != nil && s == "" {
		return "", err
	}
	return strings.TrimSpace(s), nil
}

func (a *App) pause() {
	fmt.Print("\n  Appuyez sur Entrée pour fermer cette fenêtre.")
	_, _ = a.readLine()
}

func (a *App) fatal(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Println()
	fmt.Println("  [!] " + msg)
	a.journal("ARRÊT : " + msg)
	a.pause()
	os.Exit(1)
}

// ---------- printing ----------

func (a *App) ticketOptions() ticketOptions {
	name := a.cfg.ShopName
	if name == "" {
		name = a.shopName
	}
	return ticketOptions{Width: a.cfg.Width, ShopName: name, StoreHandle: a.shop.StoreHandle()}
}

func (a *App) output(img *image.Gray, doc string) error {
	switch a.cfg.Mode {
	case "windows":
		return printViaDriver(a.cfg.Printer, doc, encodePNG(img), a.cfg.DPI)
	case "png":
		d := filepath.Join(a.dir, "tickets")
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		name := strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
				return r
			}
			return '-'
		}, doc)
		return os.WriteFile(filepath.Join(d, name+".png"), encodePNG(img), 0o644)
	default:
		return printRaw(a.cfg.Printer, doc, escposRaster(img, a.cfg.Cut))
	}
}

// drawTicket is a variable only so tests can simulate a drawing bug.
var drawTicket = renderTicket

var errRender = errors.New("ticket impossible à dessiner")

// safeRender draws the ticket; if that ever fails on an unusual order,
// it falls back to a plain text ticket instead of crashing the program.
func (a *App) safeRender(o *Order) (img *image.Gray, plain bool, err error) {
	try := func(draw func() *image.Gray) (out *image.Gray) {
		defer func() {
			if r := recover(); r != nil {
				a.journal(fmt.Sprintf("Erreur de dessin : %v\n%s", r, debug.Stack()))
				out = nil
			}
		}()
		return draw()
	}
	if img = try(func() *image.Gray { return drawTicket(o, a.ticketOptions()) }); img != nil {
		return img, false, nil
	}
	if img = try(func() *image.Gray { return renderPlainTicket(o, a.ticketOptions()) }); img != nil {
		return img, true, nil
	}
	return nil, false, errRender
}

func (a *App) printOrder(o *Order) error {
	img, plain, err := a.safeRender(o)
	if err != nil {
		return err
	}
	if plain {
		a.logLine("[i] Commande %s : imprimée en version simple (détail dans journal.txt).", o.Name)
	}
	for i := 0; i < a.cfg.Copies; i++ {
		if err := a.output(img, "Commande "+o.Name); err != nil {
			return err
		}
	}
	return nil
}

func who(o *Order) string {
	if n := strings.TrimSpace(o.CustomerName); n != "" {
		return n
	}
	return "client"
}

func articles(n int) string {
	if n > 1 {
		return fmt.Sprintf("%d articles", n)
	}
	return fmt.Sprintf("%d article", n)
}

// ---------- main loop ----------

func (a *App) banner() {
	name := a.cfg.ShopName
	if name == "" {
		name = a.shopName
	}
	if name == "" {
		name = a.cfg.Shop
	}
	mode := map[string]string{"escpos": "direct", "windows": "pilote Windows", "png": "images PNG"}[a.cfg.Mode]
	fmt.Println()
	fmt.Println("  ==============================================================")
	fmt.Printf("     COMMANDES WEB  ·  %s\n", name)
	fmt.Println("  ==============================================================")
	fmt.Printf("   Imprimante : %s  (%s)\n", a.cfg.Printer, mode)
	fmt.Printf("   Les nouvelles commandes s'impriment toutes seules.  (version %s)\n", version())
	fmt.Println()
	fmt.Println("   - Laissez cette fenêtre ouverte (vous pouvez la réduire).")
	fmt.Println("   - Réimprimer le dernier ticket : tapez  reprint  puis Entrée.")
	fmt.Println("   - Réimprimer une autre commande : tapez son numéro (ex : 1052) puis Entrée.")
	fmt.Println("   - Ticket d'essai : tapez  test  puis Entrée.")
	fmt.Println("   - Mettre à jour le programme : tapez  maj  puis Entrée.")
	fmt.Println("  --------------------------------------------------------------")
}

func (a *App) saveState() {
	if err := a.st.save(a.dir); err != nil {
		a.problem("Impossible d'enregistrer etat.json : " + err.Error())
	}
}

// startState decides from when orders are printed if there is no memory of a previous run.
func (a *App) startState() {
	if !a.st.Start.IsZero() {
		return
	}
	now := a.shop.Now()
	if a.st.damaged {
		// better one ticket too many than a missed order
		now = now.Add(-48 * time.Hour)
		a.logLine("[!] La mémoire du programme était abîmée : les commandes des dernières 48 h vont se réimprimer. Ignorez celles déjà faites.")
	}
	a.st.Start, a.st.Checked = now, now
	a.saveState()
}

func (a *App) run() {
	disableQuickEdit()
	ctx := context.Background()
	if name, err := a.shop.ShopName(ctx); err == nil {
		a.shopName = name
	}
	a.banner()
	a.startState()
	if old := os.Getenv("COMMANDESWEB_VIENT_DE"); old != "" {
		os.Unsetenv("COMMANDESWEB_VIENT_DE")
		a.logLine("[OK] Mise à jour faite : version %s (avant : %s).", version(), old)
	}
	a.logLine("En marche. En attente des commandes…")

	lines := make(chan string)
	handled := make(chan bool) // the next line is only read once the command is done: "maj" hands the keyboard over
	go func() {
		for {
			l, err := a.readLine()
			if err != nil {
				close(lines)
				return
			}
			lines <- l
			<-handled
		}
	}()

	timer := time.NewTimer(0)
	for {
		select {
		case <-timer.C:
			timer.Reset(a.guard(func() time.Duration { return a.poll(ctx) }))
		case l, ok := <-lines:
			if !ok {
				lines = nil
				continue
			}
			a.guard(func() time.Duration { a.command(ctx, l); return 0 })
			handled <- true
		}
	}
}

// guard runs one step of the loop; an unexpected bug is logged and the program keeps going.
func (a *App) guard(step func() time.Duration) (wait time.Duration) {
	interval := time.Duration(a.cfg.Interval) * time.Second
	defer func() {
		if r := recover(); r != nil {
			a.journal(fmt.Sprintf("Erreur inattendue : %v\n%s", r, debug.Stack()))
			a.problem("Petit problème interne (détails dans journal.txt). Le programme continue.")
			wait = interval
		}
	}()
	return step()
}

// poll fetches new orders and prints those not printed yet. Returns the wait before the next check.
func (a *App) poll(ctx context.Context) time.Duration {
	interval := time.Duration(a.cfg.Interval) * time.Second
	now := a.shop.Now()
	since := a.st.Checked.Add(-2 * time.Hour) // Shopify's search can lag a little: look back, skip duplicates
	if since.Before(a.st.Start) {
		since = a.st.Start
	}
	if floor := now.Add(-time.Duration(a.cfg.CatchUpHours) * time.Hour); since.Before(floor) {
		since = floor
		if !a.warnGap {
			a.warnGap = true
			a.logLine("[i] Programme arrêté longtemps : les commandes d'avant le %s ne s'impriment pas. Vérifiez-les dans Shopify.", dateLongFR(floor.Local()))
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	refs, err := a.shop.OrdersSince(cctx, since)
	if err != nil {
		if errors.Is(err, errThrottled) {
			return 2 * interval
		}
		a.problem(err.Error())
		setConsoleTitle("Commandes Web - PROBLÈME (voir la fenêtre)")
		return interval
	}
	// before printing: at start-up there may have been no internet to fetch the name for the header
	if a.shopName == "" && a.cfg.ShopName == "" {
		if name, err := a.shop.ShopName(cctx); err == nil {
			a.shopName = name
		}
	}
	for _, ref := range refs {
		if _, done := a.st.Printed[ref.ID]; done || ref.CreatedAt.Before(a.st.Start) {
			continue
		}
		o, err := a.shop.Order(cctx, ref.ID)
		if errors.Is(err, errThrottled) {
			return 2 * interval // the rest at the next check
		}
		if err != nil {
			a.problem(fmt.Sprintf("Commande %s impossible à lire : %v", ref.Name, err))
			setConsoleTitle("Commandes Web - PROBLÈME (voir la fenêtre)")
			return interval
		}
		if a.shop.CustomerDataLimited() && !a.warnPII {
			a.warnPII = true
			a.logLine("[i] Shopify ne donne pas le nom / téléphone des clients au programme : les tickets s'impriment sans (voir le guide, « Protected customer data »).")
		}
		if o == nil { // deleted in the meantime
			a.st.Printed[ref.ID] = now
			continue
		}
		skip := ""
		switch {
		case o.Cancelled:
			skip = "annulée"
		case o.Test && !a.cfg.PrintTests:
			skip = "commande de test"
		case strings.EqualFold(o.Source, "pos"):
			skip = "vente faite en caisse"
		}
		if skip != "" {
			a.st.Printed[o.ID] = now
			a.saveState()
			a.logLine("Commande %s non imprimée (%s).", o.Name, skip)
			continue
		}
		if err := a.printOrder(o); errors.Is(err, errRender) {
			// retrying would fail the same way: don't let it block the next orders
			a.st.Printed[o.ID] = now
			a.saveState()
			a.logLine("[!] Commande %s : ticket impossible à imprimer. REGARDEZ-LA DANS SHOPIFY.", o.Name)
			continue
		} else if err != nil {
			a.problem("Impression impossible : " + err.Error())
			setConsoleTitle("Commandes Web - PROBLÈME D'IMPRESSION")
			return interval // not marked as printed: it will be retried
		}
		a.remember(o)
		a.logLine("[OK] Commande %s imprimée · %s · %s · %s", o.Name, who(o), o.countLabel(), o.Total)
	}
	if a.lastErr != "" {
		a.lastErr = ""
		a.logLine("[OK] Tout refonctionne.")
	}
	a.st.Checked = now
	a.saveState()
	setConsoleTitle("Commandes Web - OK (vérifié à " + time.Now().Format("15:04") + ")")
	return interval
}

// remember notes a ticket that just came out: it won't print by itself again,
// and "reprint" knows which one was last.
func (a *App) remember(o *Order) {
	a.last = o
	a.st.Last = o.Name
	a.st.Printed[o.ID] = a.shop.Now()
	a.saveState()
}

// Words that reprint a ticket (compared without accents or capitals).
var reprintWords = []string{"reprint", "reimprimer", "reimprime"}

// command handles what is typed in the window: "reprint", an order number, "test" or "aide".
func (a *App) command(ctx context.Context, l string) {
	l = strings.TrimSpace(l)
	word := fold(l)
	for _, w := range reprintWords {
		if word == w {
			a.reprintLast(ctx)
			return
		}
		if number, ok := strings.CutPrefix(word, w+" "); ok { // "reprint 1052" = "1052"
			a.reprintNumber(ctx, number)
			return
		}
	}
	switch word {
	case "":
	case "test", "essai":
		o := sampleOrder()
		o.Test = true
		if err := a.printOrder(o); err != nil {
			a.logLine("[!] Ticket d'essai : %v", err)
			return
		}
		a.logLine("[OK] Ticket d'essai imprimé.")
	case "aide", "help", "?":
		a.banner()
	case "maj", "mise a jour", "update":
		a.updateSelf(ctx)
	case "verifier":
		a.checkProducts(ctx)
	default:
		a.reprintNumber(ctx, l)
	}
}

func (a *App) reprintLast(ctx context.Context) {
	switch {
	case a.last != nil:
		a.printAgain(a.last) // same ticket, works even without internet
	case a.st.Last != "":
		a.reprintNumber(ctx, a.st.Last) // the program restarted since: fetch it again
	default:
		a.logLine("Je ne connais pas encore le dernier ticket. Tapez le numéro de la commande (ex : 1052).")
	}
}

func (a *App) reprintNumber(ctx context.Context, number string) {
	name := strings.TrimPrefix(strings.TrimSpace(number), "#")
	if name == "" || strings.ContainsAny(name, " \t") {
		a.logLine("Je n'ai pas compris. Tapez  reprint  (dernier ticket), un numéro de commande (ex : 1052), ou  test.")
		return
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	o, err := a.shop.OrderByName(cctx, name)
	if err != nil {
		a.logLine("[!] Recherche de la commande %s impossible : %v", name, err)
		return
	}
	if o == nil {
		a.logLine("Commande %s introuvable dans Shopify (les commandes de plus de 60 jours ne sont pas accessibles).", name)
		return
	}
	a.printAgain(o)
}

func (a *App) printAgain(o *Order) {
	if err := a.printOrder(o); err != nil {
		a.logLine("[!] Impression impossible : %v", err)
		return
	}
	a.remember(o)
	a.logLine("[OK] Commande %s réimprimée.", o.Name)
}
