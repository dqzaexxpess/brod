import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'api.dart';
import 'country.dart';
import 'model.dart';
import 'platform_paths.dart';
import 'tray.dart';

// ---------------- фон-«свечение» по состоянию ----------------

/// Мягкое свечение сверху окна цвета состояния VPN (серое — нет, зелёное — подключён, жёлтое — подключаюсь, красное — проблема).
class StateGlow extends StatelessWidget {
  const StateGlow({super.key, required this.model, required this.child});

  final AppModel model;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final cs = Theme.of(context).colorScheme;
    return ListenableBuilder(
      listenable: model,
      builder: (context, _) {
        final color = switch (trayStateOf(model)) {
          TrayState.on => const Color(0xFF2EA66B),
          TrayState.connecting => const Color(0xFFE6961F),
          TrayState.problem => cs.error,
          TrayState.off => cs.primary,
        };
        final strength = trayStateOf(model) == TrayState.off ? 0.05 : 0.16;
        return Stack(children: [
          Positioned.fill(
            child: IgnorePointer(
              // радиус RadialGradient считается от меньшей стороны, поэтому на узком высоком экране (телефон) свечение выходило втрое короче, чем в
              // окне рабочего стола: доводим его до той же доли высоты (на широком окне радиус остаётся прежним, 1.0)
              child: LayoutBuilder(
                builder: (context, c) {
                  final radius = c.biggest.shortestSide > 0 ? (0.63 * c.biggest.height / c.biggest.shortestSide).clamp(1.0, 1.9) : 1.0;
                  return AnimatedContainer(
                    duration: const Duration(milliseconds: 600),
                    decoration: BoxDecoration(gradient: RadialGradient(center: const Alignment(0, -1.15), radius: radius.toDouble(), colors: [color.withValues(alpha: strength), color.withValues(alpha: 0)])),
                  );
                },
              ),
            ),
          ),
          child,
        ]);
      },
    );
  }
}

// ---------------- диагностика ----------------

/// «Что видят сайты»: внешний адрес, страна, IPv6, DNS-резолвер и выводы.
class DiagnosticsPage extends StatefulWidget {
  const DiagnosticsPage({super.key, required this.model});

  final AppModel model;

  @override
  State<DiagnosticsPage> createState() => _DiagnosticsPageState();
}

class _DiagnosticsPageState extends State<DiagnosticsPage> {
  @override
  void initState() {
    super.initState();
    Future.microtask(widget.model.runDiagnostics);
  }

  @override
  Widget build(BuildContext context) {
    final m = widget.model;
    return ListenableBuilder(
      listenable: m,
      builder: (context, _) {
        final d = m.diag;
        final cs = Theme.of(context).colorScheme;
        return Scaffold(
          appBar: AppBar(
            title: const Text('Диагностика'),
            actions: [IconButton(tooltip: 'Проверить заново', icon: const Icon(Icons.refresh), onPressed: m.diagRunning ? null : m.runDiagnostics)],
          ),
          body: Column(children: [
            if (m.diagRunning) const LinearProgressIndicator(minHeight: 2),
            Expanded(
              child: d == null
                  ? const Center(child: Text('Проверяю…'))
                  : ListView(padding: const EdgeInsets.all(16), children: [
                      Card.filled(
                        child: Padding(
                          padding: const EdgeInsets.all(16),
                          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                            Text('Что видят сайты', style: Theme.of(context).textTheme.titleSmall),
                            const SizedBox(height: 10),
                            _kv(context, 'Внешний адрес', d.ip.isEmpty ? 'нет ответа' : d.ip),
                            _kv(context, 'Страна', d.country.isEmpty ? '—' : '${flagOf(d.country)} ${countryName(d.country)}${d.colo.isEmpty ? '' : ' · ${d.colo}'}'),
                            _kv(context, 'IPv6', d.ipv6.isEmpty ? 'недоступен' : d.ipv6),
                            _kv(context, 'DNS-резолвер', d.resolver.isEmpty ? '—' : d.resolver),
                            _kv(context, 'VPN', d.vpnOn ? 'включён · ${vpnModes[d.mode] ?? d.mode}' : 'выключен'),
                          ]),
                        ),
                      ),
                      if (d.geo.isNotEmpty) ...[
                        const SizedBox(height: 8),
                        Card.filled(
                          child: Padding(
                            padding: const EdgeInsets.all(16),
                            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                              Text('Что говорят базы геолокации', style: Theme.of(context).textTheme.titleSmall),
                              const SizedBox(height: 4),
                              Text('Сайты берут страну и тип адреса из своих баз, а базы между собой расходятся.', style: Theme.of(context).textTheme.bodySmall),
                              const SizedBox(height: 8),
                              for (final g in d.geo) _geoRow(context, g),
                            ]),
                          ),
                        ),
                      ],
                      const SizedBox(height: 8),
                      for (final f in d.findings)
                        Card.outlined(
                          child: ListTile(
                            leading: Icon(
                              switch (f.level) { 'ok' => Icons.check_circle_outline, 'warn' => Icons.warning_amber, 'bad' => Icons.error_outline, _ => Icons.info_outline },
                              color: switch (f.level) { 'ok' => Colors.green, 'warn' => Colors.orange, 'bad' => cs.error, _ => cs.primary },
                            ),
                            title: Text(f.title),
                            subtitle: Text(f.detail),
                          ),
                        ),
                    ]),
            ),
          ]),
        );
      },
    );
  }

  Widget _geoRow(BuildContext context, GeoDto g) {
    final cs = Theme.of(context).colorScheme;
    final small = Theme.of(context).textTheme.bodySmall;
    final tags = [
      if (g.hosting == true) 'дата-центр',
      if (g.proxy == true) 'прокси/VPN',
    ];
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        SizedBox(width: 84, child: Text(g.name, style: small)),
        Expanded(
          child: g.error.isNotEmpty
              ? Text('нет ответа (${g.error})', style: TextStyle(color: cs.outline))
              : Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text('${flagOf(g.country)} ${countryName(g.country)}${g.city.isEmpty ? '' : ' · ${g.city}'}'),
                  if (g.org.isNotEmpty || g.timezone.isNotEmpty) Text([g.org, g.timezone].where((e) => e.isNotEmpty).join(' · '), style: small),
                  if (tags.isNotEmpty) Text(tags.join(', '), style: TextStyle(color: cs.error, fontSize: 12)),
                ]),
        ),
      ]),
    );
  }

  Widget _kv(BuildContext context, String k, String v) => Padding(
        padding: const EdgeInsets.symmetric(vertical: 3),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          SizedBox(width: 120, child: Text(k, style: Theme.of(context).textTheme.bodySmall)),
          Expanded(child: SelectableText(v)),
        ]),
      );
}

// ---------------- резервная копия ----------------

String get _backupDir => userHomePath(Platform.environment, windows: Platform.isWindows);

/// Путь для копии: ~/brod-backup-ГГГГ-ММ-ДД.json (на Windows — в %USERPROFILE%).
String defaultBackupPath() {
  final n = DateTime.now();
  String two(int v) => v.toString().padLeft(2, '0');
  return '$_backupDir${Platform.pathSeparator}brod-backup-${n.year}-${two(n.month)}-${two(n.day)}.json';
}

/// Последняя копия в домашнем каталоге (для подсказки при восстановлении).
String? latestBackupPath() {
  try {
    final files = Directory(_backupDir).listSync().whereType<File>().where((f) => RegExp(r'brod-backup-.*\.json$').hasMatch(f.path)).toList()
      ..sort((a, b) => a.path.compareTo(b.path));
    return files.isEmpty ? null : files.last.path;
  } catch (_) {
    return null;
  }
}

Future<void> backupDialog(BuildContext context, AppModel m, {required bool restore}) async {
  if (Platform.isAndroid) {
    // на Android путь к файлу пользователь не вводит: системное окно выбора места сохранения или файла
    if (restore) {
      await m.restoreBackupAndroid(confirm: (summary) => confirmRestore(context, summary));
    } else {
      await m.saveBackupAndroid();
    }
    return;
  }
  final c = TextEditingController(text: restore ? (latestBackupPath() ?? defaultBackupPath()) : defaultBackupPath());
  final ok = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: Text(restore ? 'Восстановить из копии' : 'Сохранить копию'),
      content: SizedBox(
        width: 460,
        child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          TextField(controller: c, decoration: const InputDecoration(labelText: 'Файл')),
          const SizedBox(height: 10),
          Text(
            restore
                ? 'Настройки и правила заменятся, свои серверы добавятся.'
                : 'В копии есть пароли и ключи серверов и аккаунт WARP с приватным ключом: храните файл как секрет.',
            style: Theme.of(ctx).textTheme.bodySmall,
          ),
        ]),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Отмена')),
        FilledButton(onPressed: () => Navigator.pop(ctx, true), child: Text(restore ? 'Восстановить' : 'Сохранить')),
      ],
    ),
  );
  if (ok != true) return;
  if (restore) {
    if (!context.mounted) return;
    await m.restoreBackup(c.text.trim(), confirm: (summary) => confirmRestore(context, summary));
  } else {
    await m.saveBackup(c.text.trim());
  }
}

/// Настройки WebDAV для копии: адрес, логин, пароль. Пароль в поле всегда пуст (демон его не отдаёт): пустое поле оставляет прежний.
Future<void> webdavSettingsDialog(BuildContext context, AppModel m) async {
  await m.loadWebdav();
  if (!context.mounted) return;
  final cfg = m.webdavCfg;
  final url = TextEditingController(text: cfg.url);
  final user = TextEditingController(text: cfg.user);
  final pass = TextEditingController();
  final phrase = TextEditingController();
  var eraseSecretPhrase = false; // выключить шифрование (пустое поле само ничего не меняет)
  final ok = await showDialog<bool>(
    context: context,
    builder: (ctx) => StatefulBuilder(
      builder: (ctx, setS) {
        final encrypted = phrase.text.isNotEmpty || (cfg.hasPassphrase && !eraseSecretPhrase);
        final plain = url.text.trim().toLowerCase().startsWith('http://') && !encrypted;
        return AlertDialog(
          title: const Text('Копия в WebDAV'),
          content: SizedBox(
            width: 460,
            child: SingleChildScrollView(
              child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
                TextField(controller: url, onChanged: (_) => setS(() {}), decoration: const InputDecoration(labelText: 'Адрес папки', hintText: 'cloud.example.org/remote.php/dav/files/me/brod')),
                const SizedBox(height: 8),
                TextField(controller: user, decoration: const InputDecoration(labelText: 'Логин')),
                const SizedBox(height: 8),
                TextField(
                  controller: pass,
                  obscureText: true,
                  decoration: InputDecoration(labelText: 'Пароль', helperText: cfg.hasPassword ? 'Пароль задан; пустое поле оставит его как есть' : null),
                ),
                const SizedBox(height: 8),
                TextField(
                  key: const Key('webdav-phrase'),
                  controller: phrase,
                  obscureText: true,
                  onChanged: (_) => setS(() {}),
                  decoration: InputDecoration(
                    labelText: 'Парольная фраза для шифрования копии',
                    helperText: cfg.hasPassphrase ? 'Копия шифруется; пустое поле оставит фразу, новая заменит' : 'Не задана: копия уходит открытым JSON. Потеряете фразу, копию не открыть',
                    helperMaxLines: 3,
                  ),
                ),
                if (cfg.hasPassphrase)
                  CheckboxListTile(
                    contentPadding: EdgeInsets.zero,
                    dense: true,
                    value: eraseSecretPhrase,
                    onChanged: (v) => setS(() => eraseSecretPhrase = v ?? false),
                    title: const Text('Выключить шифрование'),
                  ),
                const SizedBox(height: 10),
                if (plain)
                  Text('Адрес http: копия с паролями и ключами серверов пойдёт по сети открытым текстом. Используйте https.', style: TextStyle(color: Theme.of(ctx).colorScheme.error))
                else
                  Text('Без схемы адрес берётся как https. Файл brod-backup.json в этой папке перезаписывается. В копии есть пароли и ключи серверов и аккаунт WARP с приватным ключом: храните файл как секрет.', style: Theme.of(ctx).textTheme.bodySmall),
              ]),
            ),
          ),
          actions: [
            if (cfg.configured)
              TextButton(
                onPressed: () async {
                  await m.saveWebdav(url: '', user: '');
                  if (ctx.mounted) Navigator.pop(ctx, false);
                },
                child: const Text('Стереть настройки'),
              ),
            TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Отмена')),
            FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Сохранить')),
          ],
        );
      },
    ),
  );
  if (ok == true) {
    final saved = await m.saveWebdav(
      url: url.text.trim(),
      user: user.text.trim(),
      password: pass.text.isEmpty ? null : pass.text,
      passphrase: eraseSecretPhrase ? '' : (phrase.text.isEmpty ? null : phrase.text),
    );
    if (saved && m.webdavCfg.configured) await m.webdavCheck();
  }
  url.dispose();
  user.dispose();
  pass.dispose();
  phrase.dispose();
}

/// Отправить копию в WebDAV. Для адреса http сначала спрашивает: копия содержит секреты.
Future<void> webdavSendDialog(BuildContext context, AppModel m) async {
  await m.loadWebdav();
  if (!context.mounted) return;
  if (!m.webdavCfg.configured) return webdavSettingsDialog(context, m);
  if (m.webdavCfg.insecure) {
    final go = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Адрес без шифрования'),
        content: const Text('Сервер задан как http: копия с паролями и ключами серверов уйдёт по сети открытым текстом. Отправить всё равно?'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Отмена')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Отправить')),
        ],
      ),
    );
    if (go != true) return;
  }
  await m.webdavSend();
}

/// Восстановить из WebDAV: после скачивания то же подтверждение «Копия изменит», что и у файловой копии.
Future<void> webdavRestoreDialog(BuildContext context, AppModel m) async {
  await m.loadWebdav();
  if (!context.mounted) return;
  if (!m.webdavCfg.configured) return webdavSettingsDialog(context, m);
  await m.webdavRestore(
    confirm: (summary) => context.mounted ? confirmRestore(context, summary) : Future.value(false),
    askPassphrase: (wrong) => context.mounted ? askBackupPassphrase(context, wrong: wrong) : Future.value(null),
  );
}

/// Парольная фраза для копии, зашифрованной на другом устройстве (не сохраняется). null — отмена.
@visibleForTesting
Future<String?> askBackupPassphrase(BuildContext context, {bool wrong = false}) async {
  final c = TextEditingController();
  final r = await showDialog<String>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Text('Копия зашифрована'),
      content: TextField(
        key: const Key('backup-phrase'),
        controller: c,
        obscureText: true,
        autofocus: true,
        decoration: InputDecoration(labelText: 'Парольная фраза', errorText: wrong ? 'Фраза не подошла или файл повреждён' : null),
        onSubmitted: (v) => Navigator.pop(ctx, v),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Отмена')),
        FilledButton(onPressed: () => Navigator.pop(ctx, c.text), child: const Text('Открыть')),
      ],
    ),
  );
  c.dispose();
  return r;
}

/// Подтверждение перед применением копии: показывает, что она изменит. Копию из чужих рук восстанавливать нельзя.
@visibleForTesting
Future<bool> confirmRestore(BuildContext context, String summary) async {
  if (!context.mounted) return false;
  final ok = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Text('Копия изменит'),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            SelectableText(summary, style: Theme.of(ctx).textTheme.bodySmall),
            const SizedBox(height: 12),
            Text(
              'Восстанавливайте только свою копию: чужая может выключить киллсвитч и подменить источники и серверы.',
              style: Theme.of(ctx).textTheme.bodySmall,
            ),
          ]),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Отмена')),
        FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Применить')),
      ],
    ),
  );
  return ok == true;
}

// ---------------- аккаунт WARP ----------------

/// Регистрация нового аккаунта WARP; если он уже есть, сначала спрашивает, заменять ли (прежний ключ пропадёт).
/// Итог «Подобрать и поделиться»: рабочие профили на этой сети и готовый .conf лучшего для Throne, AmneziaVPN и других клиентов AmneziaWG.
Future<void> warpPickDialog(BuildContext context, AppModel m, WarpPickDto r) async {
  final small = Theme.of(context).textTheme.bodySmall;
  await showDialog<void>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Text('Профиль WARP для другого клиента'),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(r.conf.isEmpty ? 'Проверено вариантов: ${r.tried}. Рабочих нет.' : 'Проверено вариантов: ${r.tried}. Лучшие на этой сети:', style: Theme.of(ctx).textTheme.titleSmall),
            for (final x in r.ranked)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Row(children: [
                  const Icon(Icons.check_circle_outline, color: Colors.green, size: 20),
                  const SizedBox(width: 10),
                  Expanded(child: Text('${x.profile}', style: Theme.of(ctx).textTheme.bodyMedium)),
                  const SizedBox(width: 8),
                  Text('${x.latencyMs} мс${x.stable > 0 ? ' · ${x.stable}×' : ''}', style: small),
                ]),
              ),
            if (r.note.isNotEmpty) ...[const SizedBox(height: 8), Text(r.note, style: small)],
            if (r.conf.isNotEmpty) ...[
              const SizedBox(height: 8),
              Text('В файле лучший профиль. Внутри приватный ключ вашего аккаунта WARP: отдавайте файл только тому, кому доверяете.', style: small),
            ],
          ]),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Закрыть')),
        if (r.conf.isNotEmpty) ...[
          TextButton(
            key: const Key('warp-pick-copy'),
            onPressed: () async {
              await Clipboard.setData(ClipboardData(text: r.conf));
              if (ctx.mounted) Navigator.pop(ctx);
              m.showHint('Профиль скопирован');
            },
            child: const Text('Копировать'),
          ),
          FilledButton(
            key: const Key('warp-pick-save'),
            onPressed: () async {
              Navigator.pop(ctx);
              if (Platform.isAndroid) {
                await m.saveWarpConf(r.conf);
              } else {
                final home = userHomePath(Platform.environment, windows: Platform.isWindows);
                await m.saveWarpConf(r.conf, path: '$home${Platform.pathSeparator}brod-warp.conf');
              }
            },
            child: const Text('Сохранить'),
          ),
        ],
      ],
    ),
  );
}

/// Регистрация нового аккаунта WARP. Поле прокси необязательное: если прямой путь закрыт, демон попробует его (socks5://… или http://…),
/// потом активный узел. Прокси нигде не сохраняется.
Future<void> warpRegisterDialog(BuildContext context, AppModel m, {bool masque = false}) async {
  final have = masque ? m.warpState?.hasMasque == true : m.status?.warpEnabled == true;
  final proxy = TextEditingController();
  final ok = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: Text(masque ? (have ? 'Заменить MASQUE-устройство?' : 'Зарегистрировать MASQUE-устройство') : (have ? 'Заменить аккаунт WARP?' : 'Зарегистрировать WARP')),
      content: SizedBox(
        width: 460,
        child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(masque
              ? (have ? 'Будет создано новое MASQUE-устройство, прежнее пропадёт. Данные WireGuard не меняются.' : 'Будет создано отдельное устройство WARP для MASQUE. Данные WireGuard не меняются.')
              : (have ? 'Будет создан новый аккаунт, прежний ключ пропадёт.' : 'Будет создан бесплатный аккаунт WARP.')),
          const SizedBox(height: 6),
          Text('Порядок: напрямую, затем через прокси ниже (если задан), затем через выбранный узел.', style: Theme.of(ctx).textTheme.bodySmall),
          const SizedBox(height: 12),
          TextField(
            key: const Key('warp-reg-proxy'),
            controller: proxy,
            keyboardType: TextInputType.url,
            autocorrect: false,
            decoration: const InputDecoration(labelText: 'Прокси для регистрации (необязательно)', hintText: 'socks5://127.0.0.1:1080 или http://127.0.0.1:8080'),
          ),
        ]),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Отмена')),
        FilledButton(key: const Key('warp-reg-go'), onPressed: () => Navigator.pop(ctx, true), child: Text(have ? 'Заменить' : 'Создать')),
      ],
    ),
  );
  final p = proxy.text.trim(); // контроллер не освобождаем: диалог ещё доигрывает анимацию закрытия и перестраивает поле
  if (ok != true) return;
  if (masque) {
    await m.warpMasqueRegister(replace: have, proxy: p);
  } else {
    await m.warpRegister(replace: have, proxy: p);
  }
}

/// Загрузка готового аккаунта WARP: вставкой (JSON warp-account.json или конфиг wg-quick .conf, в том числе из буфера обмена) или из файла
/// (на Android системный выбор файла, на ПК путь). QR-сканера в приложении нет: конфиг из QR вставляется текстом.
Future<void> warpImportDialog(BuildContext context, AppModel m) async {
  final have = m.status?.warpEnabled == true;
  final text = TextEditingController();
  final path = TextEditingController(text: '${Platform.environment['HOME'] ?? Platform.environment['USERPROFILE'] ?? '.'}${Platform.pathSeparator}warp-account.json');
  // 'text' — загрузить вставленное, 'file' — файл по пути (ПК), 'pick' — системный выбор файла (Android)
  final mode = await showDialog<String>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Text('Загрузить аккаунт WARP'),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            TextField(
              key: const Key('warp-import-text'),
              controller: text,
              minLines: 4,
              maxLines: 8,
              autocorrect: false,
              enableSuggestions: false,
              decoration: const InputDecoration(labelText: 'JSON аккаунта или конфиг .conf', hintText: '[Interface]\nPrivateKey = …\nAddress = …\n[Peer]\nPublicKey = …\nEndpoint = …'),
            ),
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton.icon(
                key: const Key('warp-import-paste'),
                icon: const Icon(Icons.content_paste),
                label: const Text('Вставить из буфера обмена'),
                onPressed: () async {
                  final d = await Clipboard.getData(Clipboard.kTextPlain);
                  if (d?.text != null) text.text = d!.text!;
                },
              ),
            ),
            const SizedBox(height: 6),
            if (Platform.isAndroid)
              Align(
                alignment: Alignment.centerLeft,
                child: TextButton.icon(key: const Key('warp-import-pick'), icon: const Icon(Icons.file_open_outlined), label: const Text('Выбрать файл…'), onPressed: () => Navigator.pop(ctx, 'pick')),
              )
            else
              TextField(key: const Key('warp-import-path'), controller: path, decoration: const InputDecoration(labelText: 'Или файл (warp-account.json или .conf)')),
            const SizedBox(height: 10),
            Text(have ? 'Прежний аккаунт заменится. ' : 'В аккаунте приватный ключ: храните его осторожно.', style: Theme.of(ctx).textTheme.bodySmall),
          ]),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, null), child: const Text('Отмена')),
        FilledButton(key: const Key('warp-import-go'), onPressed: () => Navigator.pop(ctx, text.text.trim().isNotEmpty ? 'text' : (Platform.isAndroid ? 'pick' : 'file')), child: const Text('Загрузить')),
      ],
    ),
  );
  final pasted = text.text;
  final file = path.text.trim();
  switch (mode) {
    case 'text':
      await m.warpImportText(pasted, replace: have);
    case 'file':
      await m.warpImportFile(file, replace: have);
    case 'pick':
      await m.warpImportAndroid(replace: have);
  }
}

// ---------------- шаблоны правил ----------------

/// Готовый набор правил маршрутизации, добавляемый одной кнопкой.
class RulePreset {
  const RulePreset(this.title, this.subtitle, this.icon, this.action, this.suffixes, {this.tlsSpoof = '', this.desktopOnly = false, this.first = false, this.build, this.choose});

  final String title;
  final String subtitle;
  final IconData icon;
  final String action; // proxy | direct
  final List<String> suffixes;
  final String tlsSpoof; // имя сайта для подмены SNI ('' — без подмены)
  final bool desktopOnly; // не показывать на Android
  final bool first; // добавлять в начало списка: правила выше приоритетнее, а шаблон перебивает общие правила тех же доменов (YouTube «через VPN»)
  final List<RouteRuleDto> Function()? build; // набор из нескольких правил со своими условиями (вместо одного по доменам)
  final Future<List<RouteRuleDto>?> Function(BuildContext context)? choose; // спросить у пользователя вариант перед добавлением; null в ответе — отмена

  /// Правила, которые добавляет шаблон.
  List<RouteRuleDto> rules() =>
      build?.call() ?? [RouteRuleDto(title: title, action: action, match: RouteMatch(domainSuffix: [...suffixes]), tlsSpoof: tlsSpoof)];
}

/// Голос и звонки Discord. Голосовой сервер приходит в соединении без домена (адрес и порт 19xxx по UDP), поэтому правила по доменам
/// его не ловят: в режиме «Только заблокированное» он уходил напрямую, а провайдер часть таких направлений режет (пинг в звонке 3–5 с).
List<RouteRuleDto> discordCallRules() => [
      if (Platform.isAndroid)
        RouteRuleDto(title: 'Звонки Discord: приложение', match: RouteMatch(packageName: ['com.discord']))
      else
        RouteRuleDto(title: 'Звонки Discord: процесс', match: RouteMatch(processName: ['Discord.exe', 'Discord', 'discord'])),
      RouteRuleDto(title: 'Звонки Discord: голос по UDP', match: RouteMatch(network: 'udp', portRange: ['19294:19344'])),
      RouteRuleDto(title: 'Звонки Discord: домены', match: RouteMatch(domainSuffix: ['discord.com', 'discord.gg', 'discordapp.com', 'discordapp.net', 'discord.media'])),
    ];

/// Домены YouTube для шаблона «Обход DPI без VPN».
const dpiBypassDomains = ['youtube.com', 'youtu.be', 'youtube-nocookie.com', 'ytimg.com', 'googlevideo.com', 'ggpht.com', 'youtubei.googleapis.com'];

/// «Обход DPI без VPN»: видео идёт напрямую (не тратит трафик VPN), а DPI обходится на стороне клиента. Два правила:
/// 1) QUIC (UDP 443) к этим доменам отклоняется: браузер и приложение откатываются на TCP/TLS, где работает обход;
/// 2) прямое соединение с обходом, по платформе:
///   Linux — движок desync (профиль auto: нарезка первого пакета, без прав root; подобрать набор под сеть можно в карточке правила);
///   Windows — подмена SNI (проверена на домашнем провайдере владельца для Discord, X, Instagram; для YouTube не замерялась);
///   Android — дробление записи TLS (на LTE открывало ~23% соединений); подмена SNI там недоступна.
/// Способы Windows и Android с desync в целом не проверены, поэтому остаются прежними (на Android — дробление записи TLS); desync (на Android: разрез и
/// «первый кусок позже второго», подбор набора под сеть) выбирается в этом диалоге или в карточке правила («Обход DPI (desync)»).
/// [method] — способ, выбранный пользователем при добавлении (`desync` | `spoof` | `fragment`); без него по платформе.
/// [android] и [linux] — параметры для тестов; по умолчанию берётся платформа.
List<RouteRuleDto> dpiBypassRules({bool? android, bool? linux, String? method}) {
  final droid = android ?? Platform.isAndroid;
  final lin = !droid && (linux ?? Platform.isLinux);
  final m = method ?? (droid ? 'fragment' : (lin ? 'desync' : 'spoof'));
  return [
    RouteRuleDto(title: 'Обход DPI без VPN: QUIC → TCP', action: 'block', match: RouteMatch(network: 'udp', port: [443], domainSuffix: [...dpiBypassDomains])),
    RouteRuleDto(
        title: 'Обход DPI без VPN: напрямую',
        action: 'direct',
        match: RouteMatch(domainSuffix: [...dpiBypassDomains]),
        tlsSpoof: m == 'spoof' ? 'www.cloudflare.com' : '',
        tlsRecordFragment: m == 'fragment',
        desync: m == 'desync' ? {'profile': 'auto'} : null),
  ];
}

/// Способы обхода шаблона «Обход DPI без VPN»: ключ для [dpiBypassRules], название, пояснение.
const dpiBypassMethods = <(String, String, String)>[
  ('desync', 'Движок desync (авто)', 'Нарезка первого пакета без прав root. Проверен на Linux; на Android проверены разрез и «первый кусок позже второго» (тесты движка на телефоне), в приложении целиком не проверен; на Windows не проверен. Набор можно подобрать под сеть кнопкой «Подобрать под мою сеть» в карточке правила'),
  ('spoof', 'Подмена SNI', 'Ложный пакет с чужим именем сайта. Linux (нужен cap_net_raw) и Windows'),
  ('fragment', 'Дробление записей TLS', 'Делит запись TLS на части. Работает везде, но у части провайдеров не помогает'),
];

/// Способ по умолчанию для платформы: тот, что выставляет [dpiBypassRules] без выбора.
String dpiBypassDefaultMethod() => Platform.isAndroid ? 'fragment' : (Platform.isLinux ? 'desync' : 'spoof');

/// Спрашивает способ обхода и возвращает правила шаблона с ним; null — отмена. Платформенный способ выбран заранее.
Future<List<RouteRuleDto>?> chooseDpiBypass(BuildContext context) async {
  var method = dpiBypassDefaultMethod();
  final picked = await showDialog<String>(
    context: context,
    builder: (ctx) => StatefulBuilder(
      builder: (ctx, setState) => AlertDialog(
        title: const Text('Обход DPI без VPN'),
        content: SizedBox(
          width: 420,
          child: SingleChildScrollView(
            child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
              const Text('Как обходить блокировку для YouTube. Способ можно сменить позже в карточке правила.'),
              const SizedBox(height: 8),
              for (final (key, title, sub) in dpiBypassMethods)
                if (!(key == 'spoof' && Platform.isAndroid))
                  ListTile(
                    key: Key('dpi-method-$key'),
                    contentPadding: EdgeInsets.zero,
                    leading: Icon(method == key ? Icons.radio_button_checked : Icons.radio_button_off),
                    title: Text(key == dpiBypassDefaultMethod() ? '$title · по умолчанию' : title),
                    subtitle: Text(sub),
                    onTap: () => setState(() => method = key),
                  ),
            ]),
          ),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Отмена')),
          FilledButton(onPressed: () => Navigator.pop(ctx, method), child: const Text('Добавить')),
        ],
      ),
    ),
  );
  return picked == null ? null : dpiBypassRules(method: picked);
}

const rulePresets = <RulePreset>[
  RulePreset('Обход DPI без VPN', 'YouTube напрямую с обходом DPI (Linux: desync, Windows: подмена SNI, Android: дробление TLS, можно выбрать desync), QUIC для него отключается. Способ можно сменить и подобрать под сеть в карточке правила. Работает не у всех провайдеров', Icons.speed_outlined, 'direct', [],
      first: true, build: dpiBypassRules, choose: chooseDpiBypass),
  RulePreset('Звонки Discord', 'Процесс, домены и UDP-порты голоса (19294–19344) — через VPN, в том числе в режиме «Только заблокированное»', Icons.headset_mic_outlined, 'proxy', [],
      build: discordCallRules),
  RulePreset('Мессенджеры', 'Telegram, WhatsApp, Discord, Signal — через VPN', Icons.chat_bubble_outline, 'proxy', [
    'telegram.org', 't.me', 'telegram.me', 'telesco.pe', 'whatsapp.com', 'whatsapp.net', 'discord.com', 'discord.gg', 'discordapp.com', 'discord.media', 'signal.org', 'signal.art',
  ]),
  RulePreset('Соцсети', 'Instagram, Facebook, X, LinkedIn — через VPN', Icons.groups_outlined, 'proxy', [
    'instagram.com', 'cdninstagram.com', 'facebook.com', 'fbcdn.net', 'twitter.com', 'x.com', 'twimg.com', 't.co', 'linkedin.com', 'licdn.com',
  ]),
  RulePreset('Видео и музыка', 'YouTube, Netflix, Spotify, Twitch — через VPN', Icons.play_circle_outline, 'proxy', [
    'youtube.com', 'youtu.be', 'ytimg.com', 'googlevideo.com', 'netflix.com', 'nflxvideo.net', 'nflximg.net', 'spotify.com', 'scdn.co', 'twitch.tv', 'ttvnw.net', 'disneyplus.com',
  ]),
  RulePreset('Игры', 'Steam, Epic, Battle.net, Riot — через VPN', Icons.sports_esports_outlined, 'proxy', [
    'steampowered.com', 'steamcommunity.com', 'steamstatic.com', 'epicgames.com', 'unrealengine.com', 'battle.net', 'blizzard.com', 'riotgames.com', 'leagueoflegends.com',
  ]),
  RulePreset('ИИ-сервисы', 'ChatGPT, Claude, Gemini, Perplexity — через VPN', Icons.auto_awesome_outlined, 'proxy', [
    'openai.com', 'chatgpt.com', 'oaistatic.com', 'oaiusercontent.com', 'anthropic.com', 'claude.ai', 'gemini.google.com', 'aistudio.google.com', 'perplexity.ai', 'huggingface.co',
  ]),
  RulePreset('Российское напрямую', 'Яндекс, VK, Ozon, Wildberries, Авито — всегда напрямую', Icons.home_outlined, 'direct', [
    'yandex.ru', 'yandex.net', 'ya.ru', 'vk.com', 'vk.ru', 'userapi.com', 'mail.ru', 'ok.ru', 'ozon.ru', 'wildberries.ru', 'wb.ru', 'avito.ru', 'sber.ru', 'sberbank.ru', 'tinkoff.ru', 'gosuslugi.ru', 'rutube.ru',
  ]),
  // проверено на одном домашнем провайдере; у других провайдеров может не помочь
  RulePreset('Обход блокировки по SNI', 'Discord, X, Instagram напрямую с подменой SNI (Linux и Windows)', Icons.shield_outlined, 'direct', [
    'discord.com', 'discord.gg', 'discordapp.com', 'discord.media', 'x.com', 'twitter.com', 'twimg.com', 'instagram.com', 'cdninstagram.com',
  ], tlsSpoof: 'www.cloudflare.com', desktopOnly: true),
];
