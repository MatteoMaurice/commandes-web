#!/bin/sh
# Tests the program, builds the Windows version and makes CommandesWeb.zip,
# the file the shop PC downloads when someone types "maj".
set -e
cd "$(dirname "$0")"
mark() { grep -a -o 'CommandesWeb-version:[0-9][0-9.]*;' | sort -u; }

new=$(mark < src/update.go)
if [ -f CommandesWeb.zip ] && [ "$new" = "$(unzip -p CommandesWeb.zip CommandesWeb/CommandesWeb.exe | mark)" ]; then
  echo "Increase versionMark in src/update.go first: this version is already published ($new)."
  exit 1
fi

(
  cd src
  [ -z "$(gofmt -l .)" ] || { echo "Run gofmt -w src"; exit 1; }
  go vet ./...
  GOOS=windows GOARCH=386 go vet ./...
  go test -count=1 ./...
)

rm -rf build && mkdir -p build/CommandesWeb
(cd src && GOOS=windows GOARCH=386 go build -trimpath -ldflags "-s -w" -o ../build/CommandesWeb/CommandesWeb.exe .)
cp dossier/* build/CommandesWeb/
[ "$(mark < build/CommandesWeb/CommandesWeb.exe)" = "$new" ] || { echo "Unexpected version in the .exe"; exit 1; }
if ls build/CommandesWeb | grep -q -i json; then echo "The zip must not contain settings"; exit 1; fi
rm -f CommandesWeb.zip
(cd build && zip -q -r -X ../CommandesWeb.zip CommandesWeb)
echo "CommandesWeb.zip is ready: $new"
echo "Commit and push it to main to publish it."
