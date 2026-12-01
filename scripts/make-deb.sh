#!/usr/bin/env bash
# Сборка .deb из готового архива выпуска (scripts/make-release-linux.sh → dist/brod-ВЕРСИЯ-linux-amd64.tar.gz). Ничего не публикует.
#   scripts/make-deb.sh [АРХИВ.tar.gz] [ВЫХОД.deb]      по умолчанию dist/brod-<версия из buildinfo>-linux-amd64.tar.gz → dist/brod_<версия>_amd64.deb
#   BROD_DEB_MAINTAINER="Имя <почта>"                   поле Maintainer (по умолчанию заглушка)
#
# Содержимое пакета повторяет то, что deploy/install-linux.sh кладёт пользователю, но в системные места:
#   /opt/brod                                 приложение, brodd, brodctl (то же, что ~/.local/opt/brod)
#   /usr/bin/{brod,brodd,brodctl}             ссылки на них (как ~/.local/bin)
#   /usr/share/applications/dev.godbtw.brod.desktop и значок hicolor/256x256 (как ярлык и значок install-linux.sh)
#   /etc/NetworkManager/conf.d/90-brod.conf   «интерфейс brod0 не под управлением NetworkManager» (conffile; тот же файл, что ставит tun-setup.sh)
#   /opt/brod/deploy/tun-setup.sh             правило polkit для DNS нужно для конкретного пользователя: `sudo /opt/brod/deploy/tun-setup.sh /opt/brod/brodd`
# Скрипты пакета (postinst/prerm) делают от root ровно то, что tun-setup.sh без привязки к пользователю: setcap на brodd, перечитать NetworkManager,
# обновить кэши меню и значков; prerm при удалении снимает правила киллсвитча (как uninstall-linux.sh). Правило polkit для DNS, помощник обновлений
# (brod-helper) и /usr/local/lib/brod в пакет не входят: обновления идут через пакетный менеджер, кнопка «Установить» в приложении
# откажется (помощника нет), это ожидаемо.
# Сам скрипт запускается без root (dpkg-deb --root-owner-group).
set -euo pipefail
cd "$(dirname "$0")/.."
command -v dpkg-deb >/dev/null || { echo "нужен dpkg-deb (пакет dpkg)" >&2; exit 1; }
[ "$(id -u)" != 0 ] || { echo "запускать без sudo: владельцем файлов в пакете станет root и так" >&2; exit 2; }

TAR=${1:-}
if [ -z "$TAR" ]; then
  VER0=$(sed -n 's/^const Version = "\(.*\)"$/\1/p' buildinfo/buildinfo.go)
  TAR=dist/brod-$VER0-linux-amd64.tar.gz
fi
[ -f "$TAR" ] || { echo "нет архива $TAR: scripts/make-release-linux.sh" >&2; exit 1; }

STAGE=$(mktemp -d)
trap 'rm -rf "$STAGE"' EXIT
SRC=$STAGE/src
mkdir "$SRC"
# архив чужой по происхождению: распаковываем без владельцев и без выхода за каталог (GNU tar по умолчанию не пишет «../» и абсолютные пути)
tar --no-same-owner --no-same-permissions -xzf "$TAR" -C "$SRC"
[ -f "$SRC/BROD-RELEASE" ] || { echo "в архиве нет BROD-RELEASE: это не выпуск Brod" >&2; exit 1; }
read -r VER PLATFORM < "$SRC/BROD-RELEASE"
[ "$PLATFORM" = linux-amd64 ] || { echo "платформа архива $PLATFORM, нужна linux-amd64" >&2; exit 1; }
case "$VER" in ''|*[!0-9A-Za-z.+~-]*) echo "странная версия в BROD-RELEASE: $VER" >&2; exit 1 ;; esac
for f in brod brodd brodctl data/flutter_assets/assets/app_icon.png deploy/tun-setup.sh deploy/NetworkManager-brod.conf; do
  [ -f "$SRC/$f" ] && [ ! -L "$SRC/$f" ] || { echo "в архиве нет файла $f" >&2; exit 1; }
done
OUT=${2:-dist/brod_${VER}_amd64.deb}
ID=dev.godbtw.brod

PKG=$STAGE/pkg
install -d -m 0755 "$PKG/DEBIAN" "$PKG/opt/brod" "$PKG/opt/brod/deploy" "$PKG/usr/bin" "$PKG/usr/share/applications" \
  "$PKG/usr/share/icons/hicolor/256x256/apps" "$PKG/etc/NetworkManager/conf.d"
# приложение: всё из архива, кроме install.sh и deploy/ (установка и помощник обновлений здесь не нужны)
(cd "$SRC" && tar --exclude=./install.sh --exclude=./deploy -cf - .) | tar -C "$PKG/opt/brod" -xf -
install -m 0755 "$SRC/deploy/tun-setup.sh" "$PKG/opt/brod/deploy/tun-setup.sh"
install -m 0644 "$SRC/deploy/NetworkManager-brod.conf" "$PKG/opt/brod/deploy/NetworkManager-brod.conf"
install -m 0644 "$SRC/deploy/NetworkManager-brod.conf" "$PKG/etc/NetworkManager/conf.d/90-brod.conf"
for t in brod brodd brodctl; do ln -s "/opt/brod/$t" "$PKG/usr/bin/$t"; done
install -m 0644 "$SRC/data/flutter_assets/assets/app_icon.png" "$PKG/usr/share/icons/hicolor/256x256/apps/$ID.png"
cat > "$PKG/usr/share/applications/$ID.desktop" <<EOT
[Desktop Entry]
Type=Application
Name=Brod
GenericName=VPN
Comment=Личный VPN-клиент
Exec=/opt/brod/brod
Icon=$ID
Terminal=false
Categories=Network;
StartupWMClass=$ID
StartupNotify=false
EOT
chmod 0644 "$PKG/usr/share/applications/$ID.desktop"
# права: владелец root (dpkg-deb), группе и остальным запись не нужна; исполняемые биты сохраняются как в архиве
find "$PKG/opt" -type d -exec chmod 0755 {} +
find "$PKG/opt" -type f -exec chmod go-w {} +

cat > "$PKG/DEBIAN/control" <<EOT
Package: brod
Version: $VER
Architecture: amd64
Maintainer: ${BROD_DEB_MAINTAINER:-Brod <brod@localhost.invalid>}
Section: net
Priority: optional
Installed-Size: $(du -sk "$PKG" | cut -f1)
Depends: libgtk-3-0t64 | libgtk-3-0, libcap2-bin
Recommends: libayatana-appindicator3-1 | libappindicator3-1, polkitd | policykit-1, systemd-resolved | systemd
Homepage: https://github.com/dqzaexxpess/brod-releases
Description: Brod - personal VPN client (app, daemon, CLI)
 Flutter desktop app brod, the daemon brodd (sing-box based TUN/proxy engine)
 and the command line tool brodctl. The TUN mode needs capabilities on brodd:
 the package sets them in postinst. DNS routing through systemd-resolved needs
 a per-user polkit rule: run "sudo /opt/brod/deploy/tun-setup.sh /opt/brod/brodd".
EOT
printf '%s\n' /etc/NetworkManager/conf.d/90-brod.conf > "$PKG/DEBIAN/conffiles"

cat > "$PKG/DEBIAN/postinst" <<'EOT'
#!/bin/sh
# Только настройка brodd как в deploy/tun-setup.sh (без привязки к пользователю); сбой любого шага установку не обрывает.
set -e
case "$1" in
configure)
  if command -v setcap >/dev/null 2>&1; then
    setcap cap_net_admin,cap_net_bind_service,cap_net_raw+ep /opt/brod/brodd ||
      echo "brod: setcap не удался: режим TUN работать не будет; повторить: sudo setcap cap_net_admin,cap_net_bind_service,cap_net_raw+ep /opt/brod/brodd" >&2
  else
    echo "brod: нет setcap (пакет libcap2-bin): режим TUN работать не будет" >&2
  fi
  systemctl reload NetworkManager >/dev/null 2>&1 || true
  command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/share/applications 2>/dev/null || true
  command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t /usr/share/icons/hicolor 2>/dev/null || true
  echo "brod: для DNS через systemd-resolved выдайте права своему пользователю: sudo /opt/brod/deploy/tun-setup.sh /opt/brod/brodd"
  ;;
esac
exit 0
EOT
cat > "$PKG/DEBIAN/prerm" <<'EOT'
#!/bin/sh
set -e
case "$1" in
remove)
  if pgrep -x brodd >/dev/null 2>&1; then
    echo "brod: демон ещё работает: закройте приложение (в трее «Выход»); правила киллсвитча снимаются ниже" >&2
  fi
  [ -x /opt/brod/brodd ] && /opt/brod/brodd --release-killswitch >/dev/null 2>&1 || true
  ;;
esac
exit 0
EOT
cat > "$PKG/DEBIAN/postrm" <<'EOT'
#!/bin/sh
set -e
case "$1" in
remove|purge)
  systemctl reload NetworkManager >/dev/null 2>&1 || true
  command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/share/applications 2>/dev/null || true
  ;;
esac
if [ "$1" = purge ]; then
  echo "brod: данные пользователей (~/.local/share/brod, ~/.config/brod) не тронуты; правило polkit для DNS, если выдавали: /etc/polkit-1/rules.d/50-brod-dns.rules" >&2
fi
exit 0
EOT
chmod 0755 "$PKG/DEBIAN/postinst" "$PKG/DEBIAN/prerm" "$PKG/DEBIAN/postrm"

mkdir -p "$(dirname "$OUT")"
dpkg-deb --root-owner-group -Zxz --build "$PKG" "$OUT" >/dev/null
echo "$OUT ($(stat -c %s "$OUT") байт, sha256 $(sha256sum "$OUT" | cut -d' ' -f1))"
