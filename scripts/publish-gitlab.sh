#!/usr/bin/env bash
# Публикует подписанные документы (sources.json, releases.json и их .sig) в репозиторий GitLab misavladimirov120/brod-releases (второй адрес,
# независимый от GitHub; адреса вшиты в core/ota.go и core/update.go). Токен — в ~/.config/brod/gitlab.token (права 0600; лучше токен проекта с правом записи только в репозиторий релизов, а не весь api учётной записи).
#   scripts/publish-gitlab.sh sources.json sources.json.sig
# ТВ-манифест (releases-tv.json и .sig, ключ android-tv-*) по умолчанию НЕ публикуется: нужен флаг --with-tv (или BROD_PUBLISH_TV=1) первым аргументом.
# Без флага скрипт отказывается и от файла releases-tv.json*, и от любого файла, внутри которого встречается «android-tv-» (чтобы ТВ-ключ не попал в
# releases.json: прежние клиенты отвергли бы такой документ целиком и перестали бы обновляться).
# Если gitlab.com недоступен напрямую, задать HTTPS_PROXY. Перед публикацией подпись нужно проверить: otasign verify FILE.
set -euo pipefail
with_tv=${BROD_PUBLISH_TV:-0}
if [ "${1:-}" = "--with-tv" ]; then with_tv=1; shift; fi
if [ "$with_tv" != 1 ]; then
  for f in "$@"; do
    case "$(basename "$f")" in releases-tv.json|releases-tv.json.sig) echo "$f — ТВ-манифест: без --with-tv не публикуется" >&2; exit 1 ;; esac
    if [ -f "$f" ] && grep -aq 'android-tv-' "$f"; then echo "$f содержит android-tv-: без --with-tv не публикуется" >&2; exit 1; fi
  done
else
  # и с флагом ТВ-ключ не должен оказаться в общем releases.json
  for f in "$@"; do
    if [ "$(basename "$f")" = "releases.json" ] && grep -aq 'android-tv-' "$f"; then echo "$f (общий манифест) содержит android-tv-: ТВ-ключ идёт только в releases-tv.json" >&2; exit 1; fi
  done
fi
tok=$(tr -d '\n\r ' < "${GITLAB_TOKEN_FILE:-$HOME/.config/brod/gitlab.token}")
# токен не в командной строке curl (виден в списке процессов), а в файле заголовков (curl -H @файл), права 0600, удаляется при выходе
hdr=$(mktemp); chmod 600 "$hdr"; trap 'rm -f "$hdr"' EXIT
printf 'PRIVATE-TOKEN: %s\n' "$tok" > "$hdr"
proj=${GITLAB_PROJECT:-misavladimirov120%2Fbrod-releases}
api=https://gitlab.com/api/v4/projects/$proj
[ $# -gt 0 ] || { echo "укажите файлы" >&2; exit 1; }
actions=()
for f in "$@"; do
  name=$(basename "$f")
  [ -f "$f" ] || { echo "нет файла $f" >&2; exit 1; }
  code=$(curl -sS -o /dev/null -w '%{http_code}' -H @"$hdr" "$api/repository/files/$name?ref=main")
  act=create; [ "$code" = 200 ] && act=update
  actions+=("{\"action\":\"$act\",\"file_path\":\"$name\",\"encoding\":\"base64\",\"content\":\"$(base64 -w0 "$f")\"}")
done
body="{\"branch\":\"main\",\"commit_message\":\"Publish $(date -u +%F\ %H:%M) UTC\",\"actions\":[$(IFS=,; echo "${actions[*]}")]}"
printf '%s' "$body" | curl -sS -o /dev/null -w 'GitLab: %{http_code}\n' -X POST -H @"$hdr" -H "Content-Type: application/json" --data @- "$api/repository/commits"
