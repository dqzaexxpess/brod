#!/usr/bin/env bash
# Установщик setup.exe для Windows (кросс-сборка на Linux): берёт архив релиза, который делает scripts/make-release-windows.sh, кладёт его как
# cmd/brodsetup/payload.zip (go:embed), собирает загрузчик с -H windowsgui и возвращает пустой payload.zip на место (в git он пуст и не коммитится).
#   scripts/make-setup-windows.sh [--zip dist/brod-X.Y.Z-windows-amd64.zip] [--out dist/brod-X.Y.Z-windows-amd64-setup.exe]
# Без --zip берётся dist/brod-<buildinfo.Version>-windows-amd64.zip. Шага «Установщик» в .github/workflows нет: setup.exe собирается только так.
set -euo pipefail
cd "$(dirname "$0")/.."
ZIP=""; OUT=""
while [ $# -gt 0 ]; do
  case "$1" in
    --zip) ZIP=${2:?}; shift 2 ;;
    --out) OUT=${2:?}; shift 2 ;;
    -h|--help) sed -n 2,5p "$0"; exit 0 ;;
    *) echo "неизвестный параметр: $1" >&2; exit 2 ;;
  esac
done
VER=$(sed -n 's/^const Version = "\(.*\)"$/\1/p' buildinfo/buildinfo.go)
[ -n "$ZIP" ] || ZIP=dist/brod-$VER-windows-amd64.zip
[ -f "$ZIP" ] || { echo "нет архива релиза $ZIP: сначала scripts/make-release-windows.sh" >&2; exit 1; }
# состав архива: без этих файлов установка не запустится
LIST=$(unzip -Z1 "$ZIP")
for f in Brod.exe brodd.exe install.ps1 BROD-RELEASE; do
  grep -qx "$f" <<<"$LIST" || { echo "в $ZIP нет $f" >&2; exit 1; }
done
if [ -z "$OUT" ]; then
  base=$(basename "$ZIP" .zip)
  OUT=$(dirname "$ZIP")/$base-setup.exe
fi
PAYLOAD=cmd/brodsetup/payload.zip
# payload.zip в репозитории — пустой файл; что бы ни случилось, возвращаем его пустым
trap ': > "$PAYLOAD"' EXIT
cp "$ZIP" "$PAYLOAD"
TAGS=$(cat scripts/tags.txt)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags "$TAGS" -trimpath -ldflags="-checklinkname=0 -H windowsgui" -o "$OUT" ./cmd/brodsetup
echo "$OUT ($(stat -c %s "$OUT") байт, sha256 $(sha256sum "$OUT" | cut -d' ' -f1))"
