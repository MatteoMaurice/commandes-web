#!/bin/sh
# Prepares the Shopify access from a Mac, so only the printer is left to choose on the shop PC.
# To run it: open Terminal, type "bash " (with the space), drag this file into the window, press Enter.

cd "$(dirname "$0")" || exit 1
API=2026-10
say() { printf '%s\n' "$*"; }
trap 'echo; exit 1' INT TERM

# query '<GraphQL>' : asks Shopify something (read only). The token goes through stdin so it never shows in the process list.
query() {
  printf 'X-Shopify-Access-Token: %s\n' "$token" |
    curl -sS --max-time 40 -H @- -H 'Content-Type: application/json' --data "{\"query\":\"$1\"}" \
      "$base/admin/api/$API/graphql.json" 2>&1
}

ask_values() {
  while :; do
    say; say "  1/3  Shop address: the one ending in .myshopify.com (Shopify > Paramètres > Domaines)"
    printf '  > '; read -r shop || exit 1
    shop=$(printf '%s' "$shop" | tr 'A-Z' 'a-z' | tr -d '[:space:]')
    case "$shop" in
      *admin.shopify.com/store/*) shop=${shop#*admin.shopify.com/store/}; shop=${shop%%[/?#]*}.myshopify.com ;;
      *) shop=${shop#https://}; shop=${shop#http://}; shop=${shop%%[/?#]*}
         case "$shop" in *.*) ;; ?*) shop=$shop.myshopify.com ;; esac ;;
    esac
    case "$shop" in
      ''|.*|*[!a-z0-9.-]*) say "  [!] That's not a shop address. Try again." ;;
      *.myshopify.com) break ;;
      *) say "  [!] That's the website address for customers. Use the one ending in .myshopify.com." ;;
    esac
  done
  while :; do
    say; say "  2/3  Client ID (Dev Dashboard > the app > Settings / Paramètres)"
    printf '  > '; read -r id || exit 1
    id=$(printf '%s' "$id" | tr -d '[:space:]')
    case "$id" in ''|*[!A-Za-z0-9_-]*) say "  [!] That's not a Client ID. Copy it again." ;; *) break ;; esac
  done
  while :; do
    say; say "  3/3  Client secret (same page). Paste it with Cmd+V, then press Enter."
    printf '  > '; read -r secret || exit 1
    secret=$(printf '%s' "$secret" | tr -d '[:space:]')
    # once Enter is pressed, replace the line so the secret doesn't stay on the screen
    printf '\033[1A\033[2K  > (received: %s characters)\n' "${#secret}"
    case "$secret" in
      ''|*[!A-Za-z0-9_-]*) say "  [!] That's not a Client secret. Copy it again." ;;
      *shpss_*shpss_*) say "  [!] It was pasted more than once. Paste it a single time." ;;
      *) break ;;
    esac
  done
  base=${COMMANDESWEB_API_URL:-https://$shop}   # the variable is only for automated tests
}

# Returns 0 = all good, 1 = wrong values, 2 = no internet, 3 = orders refused, 4 = names refused
check() {
  say; say "  Checking with Shopify..."
  reply=$(printf 'grant_type=client_credentials&client_id=%s&client_secret=%s' "$id" "$secret" |
    curl -sS --max-time 40 -H 'Accept: application/json' --data @- "$base/admin/oauth/access_token" 2>&1)
  token=$(printf '%s' "$reply" | sed -n 's/.*"access_token" *: *"\([^"]*\)".*/\1/p')
  if [ -z "$token" ]; then
    case "$reply" in
      *"curl: ("*) say "  [!] Can't reach $shop. Check the internet connection and the shop address."; return 2 ;;
      *shop_not_permitted*) say "  [!] This app doesn't belong to this shop. Create it from the store's own admin (Paramètres > Applications)." ;;
      *) say "  [!] Shopify says no: wrong Client ID, secret or shop address, or the app isn't installed on the store."
         say "      Detail: $(printf '%s' "$reply" | tr '\n' ' ' | cut -c1-200)" ;;
    esac
    return 1
  fi
  name=$(query '{ shop { name } }' | sed -n 's/.*"name" *: *"\([^"]*\)".*/\1/p')
  say "  [OK] Connected to: ${name:-$shop}"
  first='orders(first: 1, sortKey: CREATED_AT, reverse: true)'
  case "$(query "{ $first { nodes { id email phone billingAddress { name phone } customer { displayName } } } }")" in
    *"curl: ("*) say "  [!] The internet connection dropped."; return 2 ;;
    *'"errors"'*) ;;
    *'"nodes"'*) say "  [OK] Orders can be read, with the customers' names and phone numbers."; return 0 ;;
  esac
  case "$(query "{ $first { nodes { id } } }")" in
    *'"errors"'*) ;;
    *'"nodes"'*)
      say "  [!] Orders can be read, but WITHOUT names and phone numbers. In the Dev Dashboard: the app > Paramètres >"
      say "      Demandes d'accès > Données client protégées > Gérer: tick Nom, E-mail and Téléphone."
      return 4 ;;
  esac
  say "  [!] Shopify refuses to show the orders. In the Dev Dashboard, open the app and check:"
  say "      1. Paramètres > Demandes d'accès > Données client protégées: turned on, with Nom, E-mail and Téléphone"
  say "      2. the read_orders scope is in the released version"
  say "      3. the app is installed on the store"
  return 3
}

say; say "  COMMANDES WEB - Shopify access, prepared from a Mac"
ask_values
while :; do
  check; result=$?
  case $result in
    0) break ;;
    1) say; say "  Let's enter them again (Ctrl+C to stop)."; ask_values; continue ;;
    4) say; printf '  Press Enter once it is fixed, or type s to save anyway: ' ;;
    *) say; printf '  Press Enter once it is fixed (Ctrl+C to stop): ' ;;
  esac
  read -r answer || exit 1
  [ "$result" = 4 ] && [ "$answer" = s ] && break
done

umask 077
printf '{\n  "boutique": "%s",\n  "client_id": "%s",\n  "client_secret": "%s"\n}\n' "$shop" "$id" "$secret" > config.json || exit 1
rm -f config.json.bak
say; say "  [OK] Saved in this folder (config.json)."
say '  Now copy the whole CommandesWeb folder to C:\ on the shop PC with a USB stick,'
say "  and open CommandesWeb.exe there: only the printer is left to choose."
say "  This folder now contains the secret: don't email it, and delete it from the Mac afterwards."
say
