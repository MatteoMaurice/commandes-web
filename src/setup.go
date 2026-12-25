package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func (a *App) ask(prompt, def string) string {
	if def != "" {
		fmt.Printf("  %s [%s] : ", prompt, def)
	} else {
		fmt.Printf("  %s : ", prompt)
	}
	s, err := a.readLine()
	if err != nil {
		a.fatal("Pas de clavier disponible pour l'installation.")
	}
	if s == "" {
		return def
	}
	return s
}

func (a *App) yes(prompt string, def bool) bool {
	hint := "O/n"
	if !def {
		hint = "o/N"
	}
	for {
		s := strings.ToLower(a.ask(prompt+" ("+hint+")", ""))
		switch s {
		case "":
			return def
		case "o", "oui", "y", "yes":
			return true
		case "n", "non", "no":
			return false
		}
		fmt.Println("  Répondez o (oui) ou n (non).")
	}
}

func step(n int, title string) {
	fmt.Println()
	fmt.Printf("  --- Étape %d/4 : %s ---\n", n, title)
}

// askShopify asks for the shop address and the app's credentials (steps 1 and 2).
func (a *App) askShopify() {
	cfg := a.cfg
	step(1, "la boutique Shopify")
	for {
		cfg.Shop = normalizeShop(a.ask("Adresse de la boutique, celle qui finit par .myshopify.com", cfg.Shop))
		if strings.HasSuffix(cfg.Shop, ".myshopify.com") {
			break
		}
		if cfg.Shop != "" {
			fmt.Println("  [!] Ça, c'est l'adresse du site pour les clients. Il faut celle qui finit par")
			fmt.Println("      .myshopify.com : dans Shopify, Paramètres > Domaines.")
			cfg.Shop = ""
		}
	}

	step(2, "l'accès à Shopify")
	fmt.Println("   Dans le Dev Dashboard Shopify, ouvrez l'application, puis Settings (Paramètres) :")
	fmt.Println("   copiez le « Client ID » et le « Client secret » (clic droit = coller).")
	def := cfg.ClientID
	if cfg.Token != "" {
		def = "jeton déjà enregistré"
	}
	id := a.ask("Client ID", def)
	switch {
	case strings.HasPrefix(id, "shpat_"):
		cfg.Token, cfg.ClientID, cfg.ClientSecret = id, "", ""
	case id == "jeton déjà enregistré":
	default:
		cfg.Token = ""
		cfg.ClientID = id
		secretDef := ""
		if cfg.ClientSecret != "" {
			secretDef = "déjà enregistré"
		}
		if s := a.ask("Client secret", secretDef); s != "déjà enregistré" {
			cfg.ClientSecret = s
		}
	}
}

// setup is the one-time installation dialog (in French, for the shop).
// The Shopify part can be done on another PC: it is saved as soon as it works, so the
// folder can be copied and only the printer remains. askAll asks everything again (-config).
func (a *App) setup(askAll bool) {
	cfg := a.cfg
	if cfg.fromOtherPC() {
		cfg.Printer, cfg.Mode, cfg.PC = "", defaultConfig().Mode, ""
	}
	prepared := cfg.hasAccess() && !askAll
	ctx := context.Background()
	fmt.Println()
	fmt.Println("  ==============================================================")
	fmt.Println("     COMMANDES WEB  ·  installation (à faire une seule fois)")
	fmt.Println("  ==============================================================")
	fmt.Println("   Ce programme imprime tout seul un ticket pour chaque nouvelle")
	fmt.Println("   commande Shopify. Gardez le guide (LISEZ-MOI) sous la main.")

	// 1 + 2: shop and Shopify access, until the connection works
	known := prepared
	if prepared {
		fmt.Println("\n  L'accès à Shopify est déjà préparé : il ne reste que l'imprimante.")
	}
	for {
		if !known {
			a.askShopify()
		}
		fmt.Println("\n  Connexion à Shopify…")
		a.shop = newShopify(cfg)
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		name, err := a.shop.ShopName(cctx)
		cancel()
		if err != nil {
			fmt.Println("  [!] " + err.Error())
			if strings.Contains(err.Error(), "incorrect") {
				cfg.ClientSecret, cfg.Token = "", "" // make sure it is typed again
			}
			fmt.Println("  On recommence l'étape 1 (appuyez sur Entrée pour garder ce qui est déjà tapé).")
			known = false
			continue
		}
		known = true // these are right: no need to type them again
		a.shopName = name
		fmt.Printf("  [OK] Connecté à la boutique « %s ».\n", name)
		cctx, cancel = context.WithTimeout(ctx, time.Minute)
		_, err = a.shop.LatestOrder(cctx)
		cancel()
		if err != nil {
			fmt.Println("  [!] La boutique répond, mais pas les commandes :")
			fmt.Println("      " + err.Error())
			if a.yes("C'est corrigé, réessayer ?", true) {
				continue
			}
		} else if a.shop.CustomerDataLimited() {
			fmt.Println("  [i] Les commandes sont lisibles, mais SANS le nom ni le téléphone des clients.")
			fmt.Println("      Pour les avoir : Dev Dashboard > Settings > Access requests >")
			fmt.Println("      Protected customer data access > Manage : cochez Name, Email et Phone.")
			if a.yes("C'est corrigé, réessayer ?", true) {
				continue
			}
		} else {
			fmt.Println("  [OK] Les commandes sont lisibles, avec le nom et le téléphone des clients.")
		}
		break
	}
	if err := cfg.save(a.dir); err != nil {
		a.fatal("Impossible d'enregistrer config.json dans %s : %v", a.dir, err)
	}
	if !prepared {
		fmt.Println("  [OK] Accès à Shopify enregistré.")
		fmt.Println("\n  Ce n'est pas le PC de la caisse ? Fermez cette fenêtre maintenant et copiez")
		fmt.Println("  tout le dossier sur le PC de la caisse : il ne restera que l'imprimante à choisir.")
	}

	// 3: printer
	step(3, "l'imprimante à tickets")
	printers, def := listPrinters()
	choice := ""
	for choice == "" {
		defIdx := ""
		for i, p := range printers {
			mark := ""
			if p == cfg.Printer || (cfg.Printer == "" && p == def) {
				defIdx = strconv.Itoa(i + 1)
			}
			if p == def {
				mark = "   (imprimante par défaut)"
			}
			fmt.Printf("    %d. %s%s\n", i+1, p, mark)
		}
		fmt.Println("   (ou tapez le nom d'un port, par exemple COM3)")
		s := a.ask("Numéro de l'imprimante à tickets", defIdx)
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(printers) {
			choice = printers[n-1]
		} else if isPort(s) {
			choice = strings.ToUpper(s)
		} else {
			fmt.Println("  Numéro invalide.")
		}
	}
	cfg.Printer = choice

	// 4: test print, trying the direct mode first, then the Windows driver
	step(4, "ticket d'essai")
	sample := sampleOrder()
	sample.Test = true
	modes := []string{"escpos", "windows"}
	if cfg.Mode == "windows" {
		modes = []string{"windows", "escpos"}
	}
	ok := false
	for _, m := range modes {
		cfg.Mode = m
		fmt.Printf("  Impression d'un ticket d'essai (méthode %s)…\n", map[string]string{"escpos": "directe", "windows": "pilote Windows"}[m])
		if err := a.printOrder(sample); err != nil {
			fmt.Println("  [!] " + err.Error())
			continue
		}
		fmt.Println("  Regardez l'imprimante (si rien ne sort après 20 secondes, répondez n).")
		fmt.Println("  Si des caractères bizarres sortent sans arrêt : éteignez puis rallumez l'imprimante, et répondez n.")
		if a.yes("Le ticket est-il bien imprimé (dessin des montagnes, texte lisible, papier coupé) ?", true) {
			ok = true
			break
		}
	}
	if !ok {
		cfg.Mode = "escpos"
		fmt.Println("  [!] Le test n'a pas marché. Voir le guide, partie « Dépannage ».")
		fmt.Println("      La configuration est quand même enregistrée ; relancez avec l'option -config pour réessayer.")
	}

	cfg.PC = computerName()
	if err := cfg.save(a.dir); err != nil {
		a.fatal("Impossible d'enregistrer config.json dans %s : %v", a.dir, err)
	}
	fmt.Printf("\n  [OK] Configuration enregistrée (%s).\n", a.dir)

	fmt.Println()
	if a.yes("Lancer ce programme automatiquement au démarrage de Windows (+ icône sur le bureau) ?", true) {
		if err := installShortcuts(a.exe); err != nil {
			fmt.Println("  [!] Raccourcis impossibles à créer : " + err.Error())
		} else {
			fmt.Println("  [OK] Il démarrera tout seul (fenêtre réduite) et une icône « Commandes Web » est sur le bureau.")
		}
	}

	// from now on, only orders placed after the installation are printed automatically
	a.st = loadState(a.dir)
	now := a.shop.Now()
	a.st.Start, a.st.Checked = now, now
	_ = a.st.save(a.dir)

	if ok && a.yes("Imprimer la dernière vraie commande reçue, pour voir ?", false) {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		o, err := a.shop.LatestOrder(cctx)
		cancel()
		switch {
		case err != nil:
			fmt.Println("  [!] " + err.Error())
		case o == nil:
			fmt.Println("  Aucune commande dans la boutique pour l'instant.")
		default:
			if err := a.printOrder(o); err != nil {
				fmt.Println("  [!] " + err.Error())
			} else {
				a.remember(o)
				fmt.Printf("  [OK] Commande %s imprimée.\n", o.Name)
			}
		}
	}
	fmt.Println("\n  Installation terminée. Le programme surveille maintenant les commandes.")
}
