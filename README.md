# Commandes Web

A small Windows program that prints a ticket on a shop's receipt printer for every new Shopify order. No subscription, no server.

<img src="apercu/ticket.png" width="330" alt="Example ticket">

- Checks Shopify every 30 seconds and prints new orders by itself.
- Remembers what it printed. After a restart, a power cut or an internet outage, it prints the orders it missed (up to 14 days). A power cut at the exact moment of printing can make one ticket print twice.
- Only **reads** orders. It never changes anything in Shopify, never opens the cash drawer and never touches the register software.
- The window and the tickets are in French, made for a shop where every order is picked up in store.

## Install

You need `CommandesWeb.zip` (at the top of this page) and about 15 minutes.

### 1. Shopify, from any computer

Use the store **owner's** account, or a staff account with the **App developer** role. Start from the store's own admin: the app must belong to the same Shopify organization as the store. Button names may differ slightly.

1. **Settings (Paramètres) → Apps → Develop apps → Build apps in Dev Dashboard**.
2. **Create app → Start from Dev Dashboard**, name: `Imprimante commandes`.
3. Create a **version**: keep the App URL (if it's empty: `https://shopify.dev/apps/default-app-home`), scopes `read_orders` and `read_customers`, then **Release**.
4. In the app: **Settings → Access requests → Protected customer data access → Manage**. Turn it on, tick Name, Email and Phone, then **Request access**. Without this, Shopify refuses to show the orders and nothing prints.
5. **Install app** on the store.
6. The **Client ID** and **Client secret** are in the app's Settings. Don't send the secret by email or chat: whoever has it can read the orders.

*Optional, from a Mac:* open Terminal, type `bash` and a space, drag `preparer-sur-mac.sh` from the extracted folder into the window, and press Enter. It checks the Shopify access and saves it in the folder. Then copy the whole folder to the shop PC: only the printer is left to choose. Use a USB stick or your own private cloud drive, and delete the copies afterwards, because the folder now contains the secret.

### 2. The shop PC

1. Extract the zip to `C:\`, which gives `C:\CommandesWeb`.
2. **Antivirus:** Windows Defender may take the program for a virus, because it's unsigned and starts with Windows. Add an exclusion first: *Sécurité Windows → Protection contre les virus et menaces → Paramètres → Exclusions → Ajouter une exclusion → Dossier →* `C:\CommandesWeb`. Don't put anything else in that folder, since it won't be scanned anymore.
3. Open `CommandesWeb.exe`. If Windows warns about it: *Informations complémentaires → Exécuter quand même*.
4. Answer the questions: shop address (the one ending in `.myshopify.com`), Client ID, Client secret, receipt printer, test ticket, start with Windows.

Only orders placed after the installation print by themselves. Keep Shopify's order emails on: they're the safety net if the program stops and nobody notices.

## Use

The black window can stay minimized, but it has to stay open. Type a word in it and press Enter:

| Type | What it does |
|---|---|
| `reprint` | prints the last ticket again (`réimprimer` works too) |
| `1052` | prints order #1052 again (any order of the last 60 days) |
| `maj` | updates the program |
| `test` | prints a sample ticket |
| `verifier` | lists the 0 € products of the last 60 days and how each one prints (nothing on paper) |
| `aide` | shows the help |

## Updates

`maj` downloads `CommandesWeb.zip` from this repository, checks that the new version starts, swaps it in and restarts in the same window. Settings are kept. If the new version doesn't start, the old one continues. Without internet, put the zip in the PC's Downloads folder, unopened, and type `maj`. Nothing is downloaded unless someone types it.

**Whoever can push to this repository can change the program that runs on the shop's PC**, so protect the GitHub account with two-factor authentication.

## "Réservation" products (daily stock)

A website can count each day's stock with extra 0 € products whose variant is the pickup day. The ticket recognizes them by name:

| Product name | On the ticket |
|---|---|
| `Réservation · … (parts)` | left out: the real product is already listed |
| `Réservation · … (prêts)` | shown as something to lend: **À PRÊTER**, with the quantity |

A line is only left out if the real product is in the order with the same quantity and the same pickup day. In any doubt it prints as it is in Shopify.

## If something goes wrong

| Problem | Fix |
|---|---|
| The window closed by itself, or `CommandesWeb.exe` has disappeared | The antivirus removed it. Add the exclusion above, then restore the file from the antivirus history |
| A line starts with `[!]` | Read it: it says what to do. The program retries every 30 seconds. The history is in `journal.txt` |
| `Shopify refuse la lecture des commandes` | Protected customer data (step 4) isn't on, the `read_orders` scope is missing, or the app isn't installed |
| No name or phone on the tickets | Tick Name, Email and Phone in step 4. It's picked up within the hour |
| Strange characters print endlessly | Turn the printer off and on, run `CommandesWeb.exe -config`, and answer `n` at the test: it switches to the Windows driver |
| The right side of the ticket is cut off | In `config.json`, set `"largeur_points"` to `512`, or `384` for 58 mm paper |

## Settings: `config.json`

Written by the setup, next to the program. **It contains the Shopify secret: never publish it.**

| Key | Default | Meaning |
|---|---|---|
| `boutique` | | `xxx.myshopify.com` |
| `client_id`, `client_secret` | | from the app (or `jeton`: the `shpat_` token of an app from before 2026) |
| `imprimante` | | Windows printer name, or a port such as `COM3` |
| `mode` | `escpos` | `escpos` (direct), `windows` (printer driver) or `png` (saves images) |
| `largeur_points` | `576` | printable width: 576 (80 mm), 512, 384 (58 mm) |
| `couper_papier` | `true` | cut after each ticket |
| `copies` | `1` | copies of each ticket |
| `intervalle_secondes` | `30` | time between two checks |
| `rattrapage_heures` | `336` | how far back it catches up (14 days, at most 720 hours) |
| `imprimer_commandes_test` | `true` | also print Shopify test orders, with a TEST banner |
| `nom_sur_ticket` | shop name | name at the top of the ticket |

## Development

Go, no installation needed on the PC. Fonts: Barlow (SIL Open Font License).

- `cd src && go test ./...` runs the tests against a fake Shopify.
- `cd src && go run . -apercu ../apercu` draws sample tickets.
- `./publier.sh` tests everything and makes `CommandesWeb.zip`. **Pushing that zip to `main` publishes the update.**
