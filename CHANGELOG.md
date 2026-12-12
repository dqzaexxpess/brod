# История изменений / Changelog

Полный список изменений 0.5.2 (русский, затем English). Короткое описание выпуска: страница релиза. Прежние версии: [Releases](https://github.com/dqzaexxpess/brod/releases).

Full list of changes in 0.5.2 (Russian first, English below). Short summary: release page. Earlier versions: [Releases](https://github.com/dqzaexxpess/brod/releases).

---

## 0.5.2 (русский)

Короткий выпуск по отзыву в Telegram: ручная настройка размера круга проверки узлов.

### Новое
- **Узлов за один круг проверки** (Настройки → Узлы и источники): настройка `check.batch` поднимает или опускает число узлов, проверяемых за один плановый круг (было жёстко 200). У кого в базе десятки и сотни тысяч узлов из многих источников, а устройство мощнее — круг можно расширить (до 2000), чтобы быстрее добирался до непроверенного хвоста базы; и наоборот, сузить на слабом устройстве или медленном интернете.

---

## 0.5.2 (English)

A short release from Telegram feedback: a manual setting for the node-check round size.

### New
- **Nodes per check round** (Settings → Nodes & sources): the `check.batch` setting raises or lowers how many nodes are probed in one scheduled round (previously hardcoded at 200). If your database holds tens or hundreds of thousands of nodes from many sources and your device is capable, you can now raise it (up to 2000) so the round reaches the unchecked tail of the database faster; lower it on a weaker device or slow connection.

---

## 0.5.1 (русский)

Выпуск по жалобам и замерам после 0.5.0: «только зарубеж» в списке узлов, WARP быстрее приходит в себя при смене сети и режима, полный диагностический отчёт и новые приёмы обхода DPI и QUIC.

### Новое
- **«Только зарубежные узлы»** (Настройки → Подключение): узлы с выходом в России, Украине и Белоруссии не показываются в списке и не выбираются автоматикой. Страна известна у проверенных узлов; свои серверы, избранные и закреплённые остаются.
- **Диагностический отчёт стал полным:** процесс и память, активный выход (протокол, страна), WARP подробно (транспорт, профиль, давность последнего успеха и падения, число сетей с запомненным профилем), правила и цели без адресов, страны выхода, последние события и хвост журнала. На Android добавлены версия, разрешения, «Постоянный VPN», экономию трафика, экран. Адреса, имена и секреты по-прежнему не попадают в отчёт.
- **Обход DPI:** случайные поля и имя в ложном ClientHello (`fake_mods`: `rnd`, `rndsni`), срочный байт после первого куска (`oob`, Linux и Android), пресеты `fake-ttl-rnd` и `oob-sni`, в подборе больше значений TTL (2, 3, 5, 6, 8, 10, 12). Профиль, подобранный под сеть, запоминается и возвращается в правило при возврате в эту сеть.
- **QUIC Opener:** режимы «Авто Initial» и «Вкл Initial»: приманка настоящий защищённый Initial QUIC v1 с безобидным именем сайта (проверено по векторам RFC 9001). Они входят в замер `brodctl quic test`.

### WARP
- В сети без запомненного профиля больше не остаётся профиль, подобранный под прежнюю сеть: возврат к умолчанию, при отсутствии ответа подбор.
- Автоподбор, выключенный выбором режима «WireGuard», включается обратно при переходе на другой режим.
- Запись о падении WARP хранится в базе: после перезапуска ядро или brodd стартует с отключённой цепочкой, если WARP только что не отвечал, и не строит узлы через мёртвый WARP.
- После ручной смены транспорта запомненный профиль, на котором WARP лёг, забывается через 3 минуты, а не 10.
- В сетях с белыми списками оператора и без выхода подбор и сброс профиля не запускаются (раньше гоняли ядро по кругу).
- Повторное падение WARP больше не пишет ошибку «duplicate outbound tag».

### Скорость и надёжность
- Круг проверок узлов обрывается через 300 мс после остановки ядра, отбор кандидатов прерывается по отмене: переключения режима WARP не ждут тяжёлый круг на большой базе.
- Сбои записи флагов своих серверов и запасных узлов цели попадают в журнал.

---

## 0.5.1 (English)

A release driven by feedback and measurements after 0.5.0: "foreign only" in the node list, WARP recovers faster after a network or mode change, a complete diagnostic report and new DPI and QUIC techniques.

### New
- **Foreign nodes only** (Settings → Connection): nodes that exit in Russia, Ukraine and Belarus are hidden from the list and never picked automatically. The country is known for checked nodes; your own servers, favourites and pinned nodes stay.
- **A complete diagnostic report:** process and memory, the active exit (protocol, country), WARP in detail (transport, profile, age of the last success and failure, networks with a remembered profile), rules and targets without addresses, exit countries, recent events and the log tail. On Android: version, permissions, Always-on VPN, data saver, screen. Addresses, names and secrets still stay out of the report.
- **DPI bypass:** random fields and name in the fake ClientHello (`fake_mods`: `rnd`, `rndsni`), an urgent byte after the first piece (`oob`, Linux and Android), presets `fake-ttl-rnd` and `oob-sni`, more TTL values in the tuner (2, 3, 5, 6, 8, 10, 12). The profile tuned for a network is remembered and written back to the rule when you return to that network.
- **QUIC Opener:** "Auto Initial" and "On Initial" modes: the decoy is a genuine protected QUIC v1 Initial with a harmless site name (checked against the RFC 9001 vectors). They are part of the `brodctl quic test` measurement.

### WARP
- A network without a remembered profile no longer keeps the profile tuned for the previous one: back to defaults, then a tuning run if there is no answer.
- Auto-tuning switched off by choosing the "WireGuard" mode is switched back on when you move to another mode.
- The record of a WARP failure is kept in the database: after a core or brodd restart the chain starts disabled if WARP has just been silent, instead of building nodes through a dead WARP.
- After a manual transport change, a remembered profile on which WARP went down is dropped after 3 minutes instead of 10.
- On carrier whitelist networks and networks with no way out, tuning and profile reset do not run (they used to restart the core in a loop).
- A repeated WARP failure no longer logs a "duplicate outbound tag" error.

### Speed and reliability
- The node check round gives up 300 ms after the core stops, and candidate selection stops on cancel: a WARP mode switch no longer waits for a heavy round on a big database.
- Failed writes of own-server flags and of a target's fallbacks are logged.

---

## 0.5.0 (русский)

Самый большой выпуск после 0.4.0: WARP в трёх режимах, обход DPI, QUIC Opener, сборка для Android TV (BETA), закрытые права каталога состояния на Windows и исправление пробы узлов hysteria2 и tuic.

### Исправлено важное
- **Узлы hysteria2 и tuic считались мёртвыми.** Клиент этих протоколов оборачивал конец потока (`io.EOF`) в свою ошибку, а `crypto/tls` и `net/http` сравнивают его через `==`: HTTPS-проба по HTTP/1.1 падала с `Get: EOF`, хотя рукопожатие проходило. Все пробы таких узлов показывали «не работает». Исправлено обёрткой соединения; рабочий трафик это не затрагивало.
- **Пункты «Все страны» и «Все узлы» не сбрасывали фильтр** (пункт меню с пустым значением Flutter считает отменой). Исправлено, у чипа страны появился крестик сброса.
- **Диалог «в буфере найдена ссылка» возвращался после каждого перезапуска** приложения. Теперь о ссылке спрашивается один раз (запоминается отпечаток последних 50 ссылок, сама ссылка не хранится).
- **Окно «Демон не запущен»** показывало нечитаемые символы вместо журнала демона (читался как Latin-1, а не UTF-8).
- **Своя маскировка AmneziaWG без пакетов I1–I5** в ряде сетей пропускает только первый запрос через туннель. Подбор раньше считал такой профиль рабочим по одной пробе; теперь перепроверяет его вторым запросом на том же туннеле, а в окне есть предупреждение.
- **Автозамена узла** брала первый живой из списка запасных, а не лучший. Теперь запасные упорядочиваются тем же рангом, что «Подключиться к лучшему» (скорость, пинг, чистота IP, стабильность).
- **Свои серверы** не появлялись сразу после добавления при фильтре «только живые»: теперь видны всегда и ставятся на проверку немедленно.
- **«Не определён» тип адреса выхода** (Service Check): `api.ipapi.is` без ключа отдаёт урезанный ответ. Добавлены запасные справочники (ipquery.io, ip-api, ipwho.is, ip.guide); «домашний» называется только при согласии двух справочников, дата-центр определяется по одному.

### WARP
- **Три режима** на одной странице: WireGuard, AmneziaWG (маскировка quic, dns, stun, sip или свой профиль) и MASQUE (HTTP/3 с откатом на HTTP/2). Окно переделано целиком: состояние и режим наверху, «Проверить», «Подобрать под мою сеть» с итогом, «Ручные параметры» (вкладки WireGuard, AmneziaWG, MASQUE), «Аккаунт», «Для другого устройства».
- **«Подобрать под мою сеть»** перебирает адреса, порты и маскировки (для MASQUE адреса, SNI и версии HTTP), лучший вариант применяет сам, итог показывает в отдельной карточке. Перепроверка лучших вариантов, выбор по устойчивости. «Подбирать сам при смене сети»; при устойчивой смене сети ядро пересоздаётся, чтобы WARP не оставался привязанным к исчезнувшему интерфейсу.
- **Свой профиль AmneziaWG:** параметры Jc, Jmin, Jmax, S1–S4, H1–H4, I1–I5 вводятся руками или берутся из загруженного `.conf` (`brodctl warp awg set|clear`, `PUT /v1/warp/awg`); «Сбросить» возвращает встроенную маскировку.
- **MASQUE:** регистрация устройства Cloudflare (по схеме usque), проверка, подбор эндпоинт × SNI × версия HTTP, настройки `warp.masque_*`, показ реальной версии HTTP (h3 или h2).
- **Выдача профиля для другого устройства:** файл `.conf` (маски none, dns, stun, а также quic и sip через движок); «подобрать и поделиться»; ссылка `wireguard://` для WireGuard и AmneziaWG.
- **Аккаунт:** загрузка из файла и вставкой (JSON или `.conf`), регистрация через ваш прокси и активный узел с итогом по шагам, перебор хостов API. В резервную копию и WebDAV входят ключи WARP (WireGuard и MASQUE), подпись кнопки об этом предупреждает.
- Ручные параметры помечают значения автопрофиля («подобрано автоматически: …»), «Применить» без ввода их не затирает.
- Маска dns по умолчанию с доменом yandex.ru; подбор пробует маску dns и порт 1701.
- Мастер первого запуска знает режимы WARP и подбирает под сеть (для MASQUE свой подбор).

### Обход блокировок
- **Обход DPI (desync):** в правиле «напрямую» раздел «Обход DPI (desync)»: разрез первого пакета TLS в выбранных точках, обратный порядок кусков, ложный пакет с коротким TTL, несколько разрезов с паузами. **Автоподбор** («Подобрать под мою сеть») перебирает наборы против YouTube, i.ytimg.com и discord.com. На Linux доступны все приёмы, на Windows разрез и обратный порядок (без драйвера и прав), на Android разрез, обратный порядок и ложный пакет с коротким TTL. Не у всех провайдеров помогает; у нас на тестовых сетях эффекта пока не было.
- **Шаблон «Обход DPI без VPN»:** YouTube напрямую с обходом и блокировкой QUIC для этих доменов; способ выбирается при добавлении (desync, подмена SNI, дробление TLS).
- **QUIC Opener** (Настройки → Маршрутизация): приманки перед первым пакетом QUIC для узлов hysteria2 и tuic; режимы выкл, авто, вкл, авто v2, вкл v2; **замер на вашей сети** (`brodctl quic test`) и применение лучшего варианта.
- **«Не переключаться автоматически на узлы в России»** (Настройки → Подключение, по умолчанию включено).
- Чекер: при массовых таймаутах (настройка `check.adaptive`, по умолчанию выключена) переходит к CDN-узлам и узлам на российских адресах.
- Движок sing-box-lx 1.14.4-lx.36 с нашими патчами (маски, QUIC Opener, desync, MASQUE).

### Узлы и выбор
- Вкладка «Узлы»: **фильтр «Мои подписки»**: «Мои серверы и цепочки» и каждая ваша подписка отдельно; ряд фильтров прокручивается мышью и колесом на компьютере.
- Свои серверы всегда наверху, не пропадают от «Живые»; метка «мой» всегда первая.
- Источники: свой User-Agent и отправка HWID (с предупреждением о приватности), профиль маршрутизации на источник подписки, проверка узлов после обновления, перезапуск ядра (не чаще раза в 5 минут), когда подписка заменила параметры выбранного узла.
- **Service Check:** какие сервисы открываются через выход (ChatGPT, Gemini, Netflix, YouTube Premium) и тип адреса выхода (карточка в мониторе, `brodctl service-check`).
- **Трафик по программам** (выключен по умолчанию): учёт по дням, карточка в мониторе.
- **DNS:** несколько серверов через туннель опрашиваются параллельно (настройка `dns.servers`, отдельная страница в Настройках).
- Добавление серверов с телефона по локальной сети (одноразовый токен), импорт `.conf` через системный выбор файла (до 1 МБ, BOM и UTF-16).

### Маршрутизация
- **Проверка правила:** поле «Проверить» (домен, IP или процесс покажет, какое правило сработает и куда пойдёт трафик), `brodctl rules test|enable|disable`; в журнале соединений виден сработавший пункт.
- При выходе со страницы правил с неприменёнными правками спрашивается «Применить / Отбросить / Остаться»; у существующего правила заголовок «Правило N».
- Подписи сегментов в карточке правила не рвутся и первое поле не обрезается.

### Интерфейс
- Русский перевод всех стандартных подписей (меню выделения текста, «Назад», «Закрыть»).
- Спокойная палитра окна WARP: тёмная карточка с тонкой рамкой цвета состояния вместо ярких заливок (красной при сбое).
- Цвета системы Material You как вариант акцента (Android); палитра для своего цвета: круг, ползунок яркости, сетка готовых цветов, HEX и проверка контраста.
- Окно «Что нового» после обновления; виджет Android 4×1 со статусом и кнопкой включения.
- Поля поиска и фильтра снимают фокус по нажатию вне поля (в правилах маршрутизации тоже).
- Резервная копия шифруется парольной фразой для WebDAV (AES-256-GCM, Argon2id); при восстановлении приложение спрашивает фразу.

### Android TV (BETA)
- Отдельная сборка `brod-<версия>-beta-android-tv-arm64.apk` с управлением пультом (общий слой фокуса, рамка фокуса, тема под пульт, «Назад» на главную, без вкладки «Прокси»), баннер и пометка BETA в приложении. Обновляется из отдельного списка `releases-tv.json`; телефонные сборки её не подхватывают. На реальных телевизорах проверена мало.

### Windows
- **Каталог состояния закрыт для остальных пользователей** при старте демона (ACL: SYSTEM, Администраторы и учётная запись процесса), в том числе при первом запуске из zip; чужие явные записи на файлах сбрасываются, наследуемые записи чужих учёток на каталоге снимаются (разбор SDDL из `icacls /save`, в том числе UTF-16 без BOM). Ошибки этих шагов пишутся в журнал.
- Если демон запущен не службой (распакованный zip), приложение предупреждает при включении VPN; ошибка запуска без консоли показывается окном и записывается в `%LOCALAPPDATA%\Brod\brodd-start-error.txt`.
- Остановленную вручную службу приложение больше не поднимает само: предлагает «Запустить службу» (упавшую по-прежнему перезапускает).
- Диагностика: системный DNS определяется по настройкам адаптеров с выбором лучшего маршрута, виртуальные адаптеры (wintun, TAP, Radmin, ZeroTier и др.) не мешают выбору; чужой VPN определяется по фактическому лучшему маршруту до публичных адресов; отчёт различает «сети нет совсем» и «выборочная блокировка».
- Сборка установщика воспроизводима: `scripts/make-setup-windows.sh`; релизный zip собирается и без утилиты `zip`.

### Диагностика и безопасность
- Отчёт при найденном чужом VPN или TUN предупреждает о недостоверности; выводы про DNS и UDP подаются как возможный артефакт чужого VPN; сравнение геобаз в режиме blocked не делается; адреса (в том числе DNS) в отчёт не попадают.
- Узлы WireGuard с IPv6-адресом не проверяются при отсутствии IPv6.
- Запись о ключах WARP в резервной копии оговорена в интерфейсе.

### Для разработчиков
- `warp test -awg … -hold …` проверяет туннель во времени; `brodctl warp masque pick|register|probe`, `brodctl desync pick`, `brodctl quic test|apply`, `POST /v1/warp/*`, `/v1/desync/pick`, `/v1/quic/*` (подробности: `brodctl help`).
- Пакетные каналы (шаблоны, без публикации): `scripts/make-deb.sh`, `deploy/aur/PKGBUILD`.

### Известные ограничения
- Эффект desync и QUIC Opener на сетях, которые режут по DPI или QUIC, мы не измерили (на наших тестовых сетях QUIC не режется, а desync не помог).
- Сборка для Android TV проверена мало; MASQUE в цепочках и киллсвитч с ним проверены не на всех устройствах.
- На Windows запись чужой учётки на самом каталоге состояния без переустановки снимается только при старте демона.

---

## 0.5.0 (English)

The biggest release since 0.4.0: WARP in three modes, DPI bypass, QUIC Opener, an Android TV build (BETA), a locked-down state directory on Windows and a fix for hysteria2 and tuic node probes.

### Important fixes
- **hysteria2 and tuic nodes were reported dead.** The client of these protocols wrapped the end of the stream (`io.EOF`) in its own error, while `crypto/tls` and `net/http` compare it with `==`: an HTTPS probe over HTTP/1.1 failed with `Get: EOF` even though the handshake succeeded. Every probe of such nodes said "not working". Fixed by wrapping the connection; real traffic was not affected.
- **"All countries" and "All nodes" did not reset the filter** (Flutter treats a menu item with a null value as a cancel). Fixed; the country chip has a reset cross.
- **The "link found in clipboard" dialog came back after every app restart.** The app now asks once per link (a fingerprint of the last 50 links is stored, never the link itself).
- **The "Daemon not running" window** showed garbled text instead of the daemon log (read as Latin-1 instead of UTF-8).
- **A custom AmneziaWG profile without I1–I5 packets** passes only the first request through the tunnel on some networks. The pick used to call such a profile working after a single probe; it now re-checks it with a second request on the same tunnel, and the window warns about it.
- **Automatic node replacement** took the first live fallback, not the best. Fallbacks are now ordered by the same rank as "Connect to the best" (speed, ping, IP cleanliness, stability).
- **Own servers** did not appear right after adding with the "alive only" filter: they are now always visible and checked immediately.
- **"Unknown" address type** in Service Check: `api.ipapi.is` without a key returns a trimmed answer. Fallback databases were added (ipquery.io, ip-api, ipwho.is, ip.guide); "residential" is named only when two databases agree, a data-center verdict needs one.

### WARP
- **Three modes** on one page: WireGuard, AmneziaWG (quic, dns, stun, sip masking or your own profile) and MASQUE (HTTP/3 with fallback to HTTP/2). The window was redesigned: state and mode on top, "Check", "Pick for my network" with a result card, "Manual parameters" (WireGuard, AmneziaWG, MASQUE tabs), "Account", "For another device".
- **"Pick for my network"** tries addresses, ports and masks (for MASQUE: addresses, SNI and HTTP versions), applies the best itself and shows the result in a separate card. Best candidates are re-checked and ranked by stability. "Pick automatically when the network changes"; on a stable network change the core is re-created so WARP does not stay bound to a vanished interface.
- **Custom AmneziaWG profile:** Jc, Jmin, Jmax, S1–S4, H1–H4, I1–I5 by hand or from a loaded `.conf` (`brodctl warp awg set|clear`, `PUT /v1/warp/awg`); "Reset" returns the built-in masking.
- **MASQUE:** Cloudflare device registration (following usque), check, pick of endpoint × SNI × HTTP version, `warp.masque_*` settings, the real HTTP version (h3 or h2) is shown.
- **Profile export for another device:** a `.conf` file (masks none, dns, stun, plus quic and sip through the engine); "pick and share"; a `wireguard://` link for WireGuard and AmneziaWG.
- **Account:** load from a file or by pasting (JSON or `.conf`), registration through your proxy and the active node with a per-step result, API host fallback. Backup and WebDAV include the WARP keys (WireGuard and MASQUE); the button label says so.
- Manual parameters mark auto-picked values ("picked automatically: …"); "Apply" with no input does not overwrite them.
- Default dns mask uses the yandex.ru domain; the pick tries the dns mask and port 1701.
- The first-run wizard knows the WARP modes and picks for your network (MASQUE has its own pick).

### Blocking circumvention
- **DPI bypass (desync):** in a "direct" rule, a "DPI bypass (desync)" section: splitting the first TLS packet at chosen points, reversed piece order, a fake packet with a low TTL, several splits with pauses. **Auto pick** ("Pick for my network") tries combinations against YouTube, i.ytimg.com and discord.com. Linux supports every technique, Windows split and reverse order (no driver or admin rights), Android split, reverse order and the low-TTL fake packet. It does not help on every ISP; on our test networks it has not helped yet.
- **"DPI bypass without a VPN" template:** YouTube direct with the bypass and QUIC blocked for those domains; the method is chosen when adding (desync, SNI spoofing, TLS fragmentation).
- **QUIC Opener** (Settings → Routing): decoy packets before the first QUIC packet for hysteria2 and tuic nodes; modes off, auto, on, auto v2, on v2; a **measurement on your network** (`brodctl quic test`) and applying the best variant.
- **"Do not switch automatically to nodes in Russia"** (Settings → Connection, on by default).
- Checker: on mass timeouts (setting `check.adaptive`, off by default) it moves to CDN nodes and nodes on Russian addresses.
- sing-box-lx engine 1.14.4-lx.36 with our patches (masks, QUIC Opener, desync, MASQUE).

### Nodes and selection
- Nodes tab: **"My subscriptions" filter:** "My servers and chains" and each of your subscriptions separately; the filter row scrolls with the mouse and wheel on desktop.
- Own servers always on top and never hidden by "Alive"; the "my" tag is always first.
- Sources: custom User-Agent and HWID sending (with a privacy warning), a routing profile per subscription source, node checks after refresh, core restart (at most once per 5 minutes) when a subscription replaces the selected node's parameters.
- **Service Check:** which services open through the exit (ChatGPT, Gemini, Netflix, YouTube Premium) and the exit address type (a card in Monitor, `brodctl service-check`).
- **Traffic per application** (off by default): daily accounting, a card in Monitor.
- **DNS:** several servers through the tunnel are queried in parallel (`dns.servers`, a separate settings page).
- Adding servers from a phone over the local network (a one-time token), `.conf` import through the system file picker (up to 1 MB, BOM and UTF-16).

### Routing
- **Rule tester:** a "Check" field (a domain, IP or process shows which rule fires and where the traffic goes), `brodctl rules test|enable|disable`; the connection log shows the rule that fired.
- Leaving the rules page with unapplied edits asks "Apply / Discard / Stay"; an existing rule's dialog is titled "Rule N".
- Segment labels in the rule card no longer break mid-word and the first field is no longer clipped.

### Interface
- Russian translation of all standard labels (text selection menu, "Back", "Close").
- A calm palette in the WARP window: a dark card with a thin state-coloured border instead of bright fills (red on failure).
- Material You system colours as an accent option (Android); a custom colour picker: wheel, brightness slider, preset grid, HEX and a WCAG contrast check.
- A "What's new" window after an update; a 4×1 Android widget with status and a toggle button.
- Search and filter fields lose focus on a tap outside (also in routing rules).
- WebDAV backups can be encrypted with a passphrase (AES-256-GCM, Argon2id); restore asks for it.

### Android TV (BETA)
- A separate build, `brod-<version>-beta-android-tv-arm64.apk`, with remote-control navigation (a shared focus layer, focus frame, TV theme, "Back" to home, no "Proxy" tab), a banner and a BETA label in the app. It updates from its own list, `releases-tv.json`; phone builds never pick it up. It has had little testing on real TVs.

### Windows
- **The state directory is locked down for other users** when the daemon starts (ACL: SYSTEM, Administrators and the process account), including a first start from a zip; foreign explicit entries on files are reset, and inheritable entries of foreign accounts on the directory are removed (SDDL parsed from `icacls /save`, including UTF-16 without BOM). Errors of these steps are logged.
- If the daemon is started not as a service (an unpacked zip), the app warns when you turn the VPN on; a startup failure without a console is shown in a window and written to `%LOCALAPPDATA%\Brod\brodd-start-error.txt`.
- A service stopped by hand is no longer restarted by the app: it offers "Start the service" (a crashed service is still restarted).
- Diagnostics: the system DNS is read from adapter settings with the best-route choice, virtual adapters (wintun, TAP, Radmin, ZeroTier, etc.) do not interfere; a foreign VPN is detected by the actual best route to public addresses; the report tells "no network at all" from "selective blocking".
- The installer build is reproducible: `scripts/make-setup-windows.sh`; the release zip can be built without the `zip` tool.

### Diagnostics and security
- With a foreign VPN or TUN found, the report warns that results may be unreliable; DNS and UDP conclusions are shown as a possible artefact of that VPN; geo databases are not compared in blocked mode; addresses (including DNS) are not included in the report.
- WireGuard nodes with an IPv6 address are not probed when there is no IPv6.
- The interface states that backups include WARP keys.

### For developers
- `warp test -awg … -hold …` tests a tunnel over time; `brodctl warp masque pick|register|probe`, `brodctl desync pick`, `brodctl quic test|apply`, `POST /v1/warp/*`, `/v1/desync/pick`, `/v1/quic/*` (details: `brodctl help`).
- Package channels (templates, not published): `scripts/make-deb.sh`, `deploy/aur/PKGBUILD`.

### Known limitations
- The effect of desync and QUIC Opener on networks that block by DPI or QUIC is not measured (our test networks do not block QUIC, and desync did not help there).
- The Android TV build has had little testing; MASQUE in chains and the kill switch with it are not verified on every device.
- On Windows, a foreign account's entry on the state directory itself is removed without reinstalling only when the daemon starts.
