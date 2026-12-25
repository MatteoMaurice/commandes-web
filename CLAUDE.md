# Commandes Web

Windows program (Go, in `src/`) that prints a ticket for each new Shopify order on a shop's receipt printer.
It runs on a working cash register PC, which updates itself from `CommandesWeb.zip` on `main` when someone types `maj`.
**Pushing that zip to `main` is a release.** The people at the shop aren't technical.

## Release

1. Increase `versionMark` in `src/update.go` (year.month.day.number). Without that, `maj` ignores the new zip.
2. Look at the ticket if it changed: `cd src && go run . -apercu /tmp/apercu`. `apercu/ticket.png` is the README's picture.
3. `./publier.sh`, then commit everything, including `CommandesWeb.zip`, and push to `main`.
4. Files in `dossier/` go into the zip next to the program. `LISEZ-MOI.txt` is the shop's guide: French, UTF-8 with BOM, CRLF.

## Rules

- This repository is public. Never commit `config.json`, `etat.json`, `journal.txt`, a secret, the shop's name or a real customer's data. Tests use invented data.
- Read-only on Shopify. Never open the cash drawer (`ESC p`). Never write into the register software (Kwisatz): it's a certified cash register.
- Nothing may stop the program or lose an order in silence: catch errors, say so in French in the window (`[!]`), try again.
- Shopify refuses queries above 1000 points, counted from what could be returned. `TestQueriesFitShopifyLimit` checks this. List first, then read orders one by one.
- An existing `config.json` and `etat.json` must keep working after an update.
- Every order is picked up in store: no delivery on the ticket. The owner likes the ticket as it is: ask before changing its design.
- Text on the ticket and in the window is French.

## Testing the Windows build on Linux

Wine works with a clean environment: `env -i HOME=/tmp/wine PATH=/usr/bin:/bin WINEDEBUG=-all WINEDLLOVERRIDES="mscoree,mshtml=" /usr/lib/wine/wine CommandesWeb.exe`
(packages `wine64 wine32:i386 libcups2t64:i386 cups`; a raw CUPS queue shows up as a printer, and the exact bytes stay in `/var/spool/cups/d*`).
`COMMANDESWEB_API_URL` points the program to a fake Shopify and `COMMANDESWEB_MAJ_URL` to a fake update. PowerShell (shortcuts, `windows` printing mode) can't be tested there.
