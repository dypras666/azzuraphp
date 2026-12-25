#!/bin/sh
# Menguji, lalu membangun biner Linux arm64 dan amd64 ke folder dist/.
# Dengan TAG=v1.2.3, nomornya harus sama dengan const Versi di src/main.go.
set -eu
cd "$(dirname "$0")"

versi=$(sed -n 's/^const Versi = "\(.*\)"/\1/p' src/main.go)
if [ -n "${TAG:-}" ] && [ "$TAG" != "v$versi" ]; then
	echo "Tag $TAG tidak sama dengan versi $versi di src/main.go" >&2
	exit 1
fi
belum=$(gofmt -l src)
if [ -n "$belum" ]; then
	echo "Belum diformat dengan gofmt: $belum" >&2
	exit 1
fi
go vet ./src
go test -count=1 ./src

rm -rf dist
mkdir dist
for a in arm64 amd64; do
	GOOS=linux GOARCH=$a CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w" -o "dist/azzuraphp-linux-$a" ./src
done
cp "$(go env GOROOT)/LICENSE" dist/LISENSI-GO.txt
cd dist
sha256sum azzuraphp-linux-arm64 azzuraphp-linux-amd64 LISENSI-GO.txt | tee SHA256SUMS
