import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/foundation.dart' show mapEquals;

import 'api.dart';
import 'extras.dart';
import 'model.dart';
import 'widgets.dart';

const _masks = ['quic', 'dns', 'stun', 'sip', 'none'];
const _browsers = ['', 'chrome', 'firefox', 'curl'];
const _vhttps = ['auto', 'h3', 'h2'];

/// Поля AmneziaWG в порядке записи в .conf (как warp.AWGKeys в ядре).
const _awgNums = ['jc', 'jmin', 'jmax', 's1', 's2', 's3', 's4'];
const _awgHs = ['h1', 'h2', 'h3', 'h4'];
const _awgIs = ['i1', 'i2', 'i3', 'i4', 'i5'];
const _awgKeys = [..._awgNums, ..._awgHs, ..._awgIs];

/// Свой профиль AmneziaWG задан (есть хоть один параметр), а пакетов-приманок I1–I5 нет: в ряде сетей такой профиль пропускает только первый запрос.
bool awgMissingDecoys(Map<String, String> params) => params.isNotEmpty && !_awgIs.any((k) => (params[k] ?? '').isNotEmpty);

/// Проверка значения поля AmneziaWG по тем же границам, что в ядре: jc до 256, остальные числа до 4096, H — uint32 или диапазон a-b,
/// I1–I5 — строка до 4096 байт. Пусто — поле не задано (ошибки нет). null — значение годится.
String? warpAwgError(String key, String raw) {
  final v = raw.trim();
  if (v.isEmpty) return null;
  if (_awgNums.contains(key)) {
    final max = key == 'jc' ? 256 : 4096;
    final n = RegExp(r'^\d{1,6}$').hasMatch(v) ? int.parse(v) : -1;
    return n < 0 || n > max ? 'Целое от 0 до $max' : null;
  }
  if (_awgHs.contains(key)) {
    final parts = v.split('-').map((e) => e.trim()).toList();
    if (parts.length > 2 || parts.any((e) => !RegExp(r'^\d{1,10}$').hasMatch(e) || int.parse(e) > 4294967295)) {
      return 'Число до 4294967295 или диапазон a-b';
    }
    if (parts.length == 2 && int.parse(parts[1]) < int.parse(parts[0])) return 'Диапазон наоборот: нужно a-b, где a не больше b';
    return null;
  }
  return utf8.encode(v).length > 4096 ? 'Не длиннее 4096 байт' : null;
}

/// Имена SNI, которые перебирает подбор MASQUE (пустое — умолчание движка).
const _masqueSnis = ['consumer-masque.cloudflareclient.com', 'consumer-masque-proxy.cloudflareclient.com', 'zt-masque.cloudflareclient.com'];

String _vhttpLabel(String v) => switch (v) {
      'h3' => 'h3 (QUIC, UDP/443)',
      'h2' => 'h2 (TCP/443)',
      _ => 'auto: h3, при неудаче h2',
    };

/// Режим HTTP, по которому реально идёт MASQUE. Живой туннель сам называет версию (патч движка 0016, поле active); если туннеля сейчас нет
/// или движок старый, при auto вывод делается по итогу подбора (он пробует h3 и h2 по отдельности), при фиксированном h3 или h2 режим задан настройкой.
String masqueModeLabel(WarpMasqueInfoDto info, WarpMasquePickDto? pick) {
  if (info.active == 'h3' || info.active == 'h2') return info.vhttp == 'auto' ? 'auto → ${info.active} (туннель сейчас на ${info.active})' : '${info.active} (задан вручную)';
  if (info.vhttp == 'h3' || info.vhttp == 'h2') return '${info.vhttp} (задан вручную)';
  if (pick == null) return 'auto: h3, при неудаче h2 (какой сработал, узнать «Подобрать MASQUE»)';
  if (pick.h3Ok) return 'auto → h3 (по подбору h3 проходит)';
  if (pick.h2Ok) return 'auto → h2 (по подбору h3 на этой сети не проходит)';
  return 'auto (по подбору не работают ни h3, ни h2)';
}

String _hhmm(DateTime t) => '${t.hour.toString().padLeft(2, '0')}:${t.minute.toString().padLeft(2, '0')}';

/// Строка итога пробы MASQUE.
String masqueProbeLine(WarpMasqueProbeDto p) {
  final where = '${p.host}${p.port > 0 ? ':${p.port}' : ''}';
  final sni = p.sni.isEmpty ? 'SNI по умолчанию' : 'SNI ${p.sni}';
  final at = p.at == null ? '' : ' · ${_hhmm(p.at!)}';
  if (p.ok) return 'Проверка: работает, ${p.latencyMs} мс · режим ${p.vhttp} · $where · $sni$at';
  return 'Проверка: не отвечает${p.cls.isEmpty ? '' : ' (${p.cls})'} · режим ${p.vhttp} · $where · $sni$at${p.detail.isEmpty ? '' : '\n${p.detail}'}';
}

/// Запас под списком. Обычно небольшой отступ; пока на странице есть ошибка (её показывает и карточка, и всплывающее сообщение
/// оболочки в несколько строк над нижним краем), запас большой, чтобы сообщение не закрывало последние пункты при прокрутке до конца.
const _bottomPad = 24.0;
const _toastRoom = 240.0;

bool _busy(AppModel m) => m.masqueProbing || m.masquePicking || m.masqueSwitching || m.warpBusy || m.warpApplying;

/// Подпись сегмента в одну строку, при нехватке места мельче (на 360 dp «AmneziaWG» рвалось посреди слова).
Widget _segText(String text) => FittedBox(fit: BoxFit.scaleDown, child: Text(text, maxLines: 1, softWrap: false));

Widget _spinner() => const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2));

void _push(BuildContext context, Widget page) => Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => page));

Widget _navTile(IconData icon, String title, String sub, VoidCallback onTap, {Key? key}) =>
    ListTile(key: key, contentPadding: EdgeInsets.zero, leading: Icon(icon), title: Text(title), subtitle: Text(sub), trailing: const Icon(Icons.chevron_right), onTap: onTap);

Widget _errorCard(BuildContext context, Key key, String text) {
  final cs = Theme.of(context).colorScheme;
  return Padding(
    padding: const EdgeInsets.only(top: 12),
    child: softCard(context, key: key, accent: cs.error, tint: 0.10, child: Padding(padding: const EdgeInsets.all(12), child: SelectableText(text, style: TextStyle(color: cs.onSurface)))),
  );
}

/// Экран «Cloudflare WARP»: короткий главный экран (состояние, проверка, подбор), остальное на подстраницах.
class WarpPage extends StatefulWidget {
  const WarpPage({super.key, required this.model});

  final AppModel model;

  @override
  State<WarpPage> createState() => _WarpPageState();
}

class _WarpPageState extends State<WarpPage> {
  AppModel get m => widget.model;

  @override
  void initState() {
    super.initState();
    m.loadWarp();
  }

  /// Режим встроенного выхода: wireguard (маска none), awg (AmneziaWG, маска по умолчанию quic или свой профиль), masque.
  String _mode(WarpStateDto s) => s.mode;

  String _mask(WarpStateDto s) {
    final v = s.current?.mask ?? s.manual['warp.mask'] ?? '';
    return v.isEmpty || v == 'none' ? 'quic' : v;
  }

  /// Выбор режима: те же настройки, что в ручных параметрах (warp.transport и warp.mask).
  Future<void> _setMode(WarpStateDto s, String mode) async {
    if (mode == _mode(s)) return;
    if (mode == 'masque') {
      await m.setWarpTransport('masque');
      return;
    }
    if (s.isMasque) await m.setWarpTransport('wireguard');
    final cur = m.warpState?.current?.mask ?? m.warpState?.manual['warp.mask'] ?? '';
    if (mode == 'wireguard' && cur != 'none') {
      // автоподбор при сбое сам вернул бы маскировку: явный выбор «без маскировки» он не должен молча менять
      if (s.auto) {
        await m.setWarpAuto(false);
        await m.setSetting('warp.auto_off_by_mode', '1');
        if (mounted) showToast(context, 'Автоподбор выключен, чтобы он не менял выбранный режим');
      }
      await m.applyWarpParams({'warp.mask': 'none'});
    } else if (mode == 'awg' && cur == 'none') {
      await m.applyWarpParams({'warp.mask': 'quic'});
    }
    // автоподбор выключили мы при выборе «WireGuard»: уходя из него, возвращаем, иначе профиль под сеть больше не подбирается
    if (mode != 'wireguard' && m.settings['warp.auto_off_by_mode'] == '1') {
      await m.setWarpAuto(true);
      await m.setSetting('warp.auto_off_by_mode', '0');
    }
  }

  Future<void> _check(WarpStateDto s) => s.isMasque ? m.probeWarpMasque() : m.probeWarp();

  WarpMasqueProbeDto? _probe(WarpStateDto s) => s.isMasque ? (m.masqueProbe ?? s.masque.lastProbe) : m.warpProbe;

  /// Задержка до выхода: из последней проверки, для WireGuard ещё из итога подбора (если лучший вариант совпал с действующим).
  int? _latency(WarpStateDto s) {
    final p = _probe(s);
    if (p != null && p.ok) return p.latencyMs;
    if (s.isMasque) return null;
    final cur = s.current;
    if (cur == null) return null;
    for (final r in m.warpScanResults ?? const <WarpScanResultDto>[]) {
      if (r.ok && r.profile.endpoint == cur.endpoint && r.profile.port == cur.port) return r.latencyMs;
    }
    return null;
  }

  List<String> _chips(WarpStateDto s) {
    switch (_mode(s)) {
      case 'masque':
        return ['MASQUE', s.masque.active.isNotEmpty ? s.masque.active : (s.masque.vhttp == 'auto' ? 'авто h3/h2' : s.masque.vhttp)];
      case 'awg':
        return ['AmneziaWG'];
      default:
        return ['WireGuard'];
    }
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: m,
      builder: (context, _) {
        final s = m.warpState;
        return Scaffold(
          appBar: AppBar(title: const Text('Cloudflare WARP')),
          body: s == null
              ? const Center(child: CircularProgressIndicator())
              : ListView(padding: EdgeInsets.fromLTRB(16, 16, 16, m.warpError == null ? _bottomPad : _toastRoom), children: [
                  _hero(context, s),
                  if (m.warpError != null) _errorCard(context, const Key('warp-error'), m.warpError!),
                  const SizedBox(height: 16),
                  _actions(context, s),
                  const SizedBox(height: 8),
                  _navTile(Icons.tune, 'Ручные параметры', 'Адрес, порт, маскировка, MASQUE', () => _push(context, WarpManualPage(model: m)), key: const Key('warp-nav-manual')),
                  _navTile(Icons.key_outlined, 'Аккаунт', 'Ключи, регистрация, загрузка', () => _push(context, WarpAccountPage(model: m)), key: const Key('warp-nav-account')),
                  _navTile(Icons.ios_share, 'Для другого устройства', 'Файл .conf для роутера или другого приложения', () => _push(context, WarpOtherDevicePage(model: m)),
                      key: const Key('warp-nav-other')),
                ]),
        );
      },
    );
  }

  /// «Герой»: состояние крупно, чипы режима и задержки, итог проверки, выбор режима (WireGuard | AmneziaWG | MASQUE) и маскировки.
  Widget _hero(BuildContext context, WarpStateDto s) {
    final cs = Theme.of(context).colorScheme;
    final t = Theme.of(context).textTheme;
    final probe = s.enabled ? _probe(s) : null;
    final failed = s.down || (probe != null && !probe.ok); // «Не отвечает» и по итогу последней проверки, не только по фоновому мониторингу
    final fg = cs.onSurface; // текст на спокойном фоне всегда обычного цвета; состояние показывают значок и тон фона
    final (title, icon, accent, iconColor) = !s.enabled
        ? ('Не настроен', Icons.cloud_outlined, null, cs.onSurfaceVariant)
        : failed
            ? ('Не отвечает', Icons.cloud_off, cs.error, cs.error)
            : ('Работает', Icons.cloud_done_outlined, cs.primary, cs.primary);
    final ms = s.enabled && !failed ? _latency(s) : null;
    final busy = _busy(m) || m.warpProbing;
    final mode = _mode(s);
    final chipBg = cs.surfaceContainerHighest;
    return softCard(
      context,
      key: const Key('warp-status'),
      accent: accent,
      child: Theme(
        data: softCardTheme(Theme.of(context)),
        child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Row(children: [
            Icon(icon, size: 32, color: iconColor),
            const SizedBox(width: 12),
            Expanded(child: Text(title, key: const Key('warp-status-line'), style: t.headlineSmall?.copyWith(color: fg))),
          ]),
          if (s.enabled) ...[
            const SizedBox(height: 12),
            Wrap(spacing: 8, runSpacing: 4, children: [
              for (final c in _chips(s)) Chip(label: Text(c), visualDensity: VisualDensity.compact, side: BorderSide.none, backgroundColor: chipBg),
              if (ms != null) Chip(label: Text('$ms мс'), visualDensity: VisualDensity.compact, side: BorderSide.none, backgroundColor: chipBg),
            ]),
          ] else ...[
            const SizedBox(height: 4),
            Text('Нужен аккаунт: откройте «Аккаунт»', style: t.bodyMedium?.copyWith(color: fg)),
          ],
          if (probe != null && !probe.ok && probe.cls.isNotEmpty) ...[
            const SizedBox(height: 6),
            Text('Причина: ${probe.cls}', key: const Key('warp-check-result'), style: t.bodySmall?.copyWith(color: fg)),
          ],
          const SizedBox(height: 12),
          SizedBox(
            width: double.infinity,
            child: SegmentedButton<String>(
              key: const Key('warp-transport'),
              segments: [
                ButtonSegment(value: 'wireguard', label: _segText('WireGuard'), enabled: s.hasWireGuard),
                ButtonSegment(value: 'awg', label: _segText('AmneziaWG'), enabled: s.hasWireGuard),
                ButtonSegment(value: 'masque', label: _segText('MASQUE'), enabled: s.hasMasque),
              ],
              selected: {mode},
              showSelectedIcon: false,
              style: const ButtonStyle(visualDensity: VisualDensity.compact),
              onSelectionChanged: busy || !s.enabled ? null : (v) => _setMode(s, v.first),
            ),
          ),
          if (s.enabled && mode == 'awg') ...[
            const SizedBox(height: 10),
            if (s.ownAwg.isNotEmpty)
              Row(children: [
                Flexible(child: Text('свой профиль (${s.ownAwgLine})', key: const Key('warp-own-awg-chip'), style: t.bodyMedium?.copyWith(color: fg))),
                TextButton(
                  key: const Key('warp-own-awg-edit'),
                  style: TextButton.styleFrom(foregroundColor: fg, visualDensity: VisualDensity.compact),
                  onPressed: () => _push(context, WarpManualPage(model: m, initialTab: 'awg')),
                  child: const Text('Изменить'),
                ),
              ])
            else ...[
              Wrap(spacing: 8, runSpacing: 4, children: [
                for (final x in const ['quic', 'dns', 'stun', 'sip'])
                  ChoiceChip(
                    key: Key('warp-mask-$x'),
                    label: Text(x),
                    selected: _mask(s) == x,
                    visualDensity: VisualDensity.compact,
                    onSelected: busy ? null : (_) => m.applyWarpParams({'warp.mask': x}),
                  ),
              ]),
              const SizedBox(height: 4),
              Text('Маскировка маскирует рукопожатие под выбранный протокол', style: t.bodySmall?.copyWith(color: fg)),
            ],
          ],
          if (s.enabled && !s.hasMasque && mode != 'masque') ...[
            const SizedBox(height: 6),
            Text('MASQUE: сначала зарегистрируйте устройство в «Аккаунте»', key: const Key('warp-mode-hint'), style: t.bodySmall?.copyWith(color: fg)),
          ],
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton.icon(
              key: const Key('warp-load-profile'),
              style: TextButton.styleFrom(foregroundColor: fg, padding: EdgeInsets.zero, visualDensity: VisualDensity.compact),
              icon: const Icon(Icons.file_open_outlined, size: 18),
              label: const Text('Загрузить свой профиль .conf'),
              onPressed: () => _push(context, WarpAccountPage(model: m)),
            ),
          ),
        ]),
        ),
      ),
    );
  }

  /// Проверить, подобрать, подбирать сам, результат подбора.
  Widget _actions(BuildContext context, WarpStateDto s) {
    final busy = _busy(m) || m.warpProbing;
    final scanning = m.warpScanning || s.scanning;
    final ready = s.isMasque ? s.hasMasque : s.enabled;
    final picking = s.isMasque ? m.masquePicking : scanning;
    final checkingNow = s.isMasque ? m.masqueProbing : m.warpProbing;
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      FilledButton.icon(
        key: const Key('warp-check'),
        icon: checkingNow ? _spinner() : const Icon(Icons.network_check),
        label: Text(checkingNow ? 'Проверяю…' : 'Проверить'),
        onPressed: busy || scanning || !ready ? null : () => _check(s),
      ),
      const SizedBox(height: 8),
      FilledButton.tonalIcon(
        key: const Key('warp-autopick'),
        icon: picking ? _spinner() : const Icon(Icons.travel_explore),
        label: Text(picking ? 'Подбираю… (до нескольких минут)' : 'Подобрать под мою сеть'),
        onPressed: busy || scanning || !ready ? null : (s.isMasque ? m.pickWarpMasque : m.scanWarp),
      ),
      Padding(
        padding: const EdgeInsets.only(top: 6),
        child: Text(
          s.isMasque ? 'Перебирает адреса и версии HTTP, лучший применяет сам' : 'Перебирает адреса и маскировки, лучший применяет сам',
          key: const Key('warp-autopick-hint'),
          style: Theme.of(context).textTheme.bodySmall,
        ),
      ),
      _pickResult(context, s),
      SwitchListTile(
        key: const Key('warp-auto'),
        contentPadding: EdgeInsets.zero,
        title: const Text('Подбирать сам при смене сети'),
        subtitle: Text(s.isMasque ? 'Только для WireGuard и AmneziaWG' : 'Если WARP замолчал в новой сети'),
        value: s.auto,
        onChanged: s.enabled && !s.isMasque
            ? (v) async {
                await m.setWarpAuto(v);
                if (m.settings['warp.auto_off_by_mode'] == '1') await m.setSetting('warp.auto_off_by_mode', '0'); // выбор пользователя важнее
              }
            : null,
      ),
    ]);
  }

  /// Итог подбора в выделенной карточке (чтобы блок от «Применено» до последнего варианта читался как одно целое).
  Widget _pickResult(BuildContext context, WarpStateDto s) {
    final inner = _pickResultBody(context, s);
    if (inner is SizedBox) return inner;
    final cs = Theme.of(context).colorScheme;
    return Padding(
      padding: const EdgeInsets.only(top: 12),
      child: softCard(
        context,
        key: const Key('warp-pick-card'),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(14, 10, 14, 10),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text('Результат подбора', style: Theme.of(context).textTheme.labelLarge?.copyWith(color: cs.onSurfaceVariant)),
            inner,
          ]),
        ),
      ),
    );
  }

  /// Содержимое итога подбора: «Применено: …», сводка и до трёх лучших вариантов.
  Widget _pickResultBody(BuildContext context, WarpStateDto s) {
    final small = Theme.of(context).textTheme.bodySmall;
    final bold = Theme.of(context).textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600);
    Widget best(String t, String ms) => ListTile(dense: true, contentPadding: EdgeInsets.zero, leading: const Icon(Icons.check_circle_outline, color: Colors.green), title: Text(t), trailing: Text(ms));
    if (s.isMasque) {
      final pick = m.masquePick ?? s.masque.lastPick;
      if (pick == null) return const SizedBox.shrink();
      final b = pick.best;
      return Padding(
        padding: const EdgeInsets.only(top: 4),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (b != null && pick.applied)
            Text('Применено: ${b.vhttp} · ${b.host}${b.sni.isEmpty ? '' : ' · ${b.sni}'} · ${b.latencyMs} мс', key: const Key('warp-pick-applied'), style: bold),
          Text(
            b == null
                ? 'Подбор: рабочих вариантов нет (из ${pick.candidates.length})'
                : 'Подбор: h3 ${pick.h3Ok ? 'работает' : 'нет'}, h2 ${pick.h2Ok ? 'работает' : 'нет'}; рабочих ${pick.workingCount} из ${pick.candidates.length}',
            key: const Key('warp-masque-pick-result'),
            style: small,
          ),
          for (final c in pick.candidates.where((c) => c.ok).take(3)) best('${c.vhttp} · ${c.host}${c.sni.isEmpty ? '' : ' · ${c.sni}'}', '${c.latencyMs} мс'),
        ]),
      );
    }
    final res = m.warpScanResults;
    if (res == null) return const SizedBox.shrink();
    final ok = res.where((r) => r.ok).toList()..sort((a, b) => a.latencyMs.compareTo(b.latencyMs));
    final tried = res.where((r) => r.cls != 'skipped').length;
    final cur = s.current;
    int? curMs;
    if (cur != null) {
      for (final r in ok) {
        if (r.profile.endpoint == cur.endpoint && r.profile.port == cur.port) curMs = r.latencyMs;
      }
    }
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (ok.isNotEmpty && cur != null) Text('Применено: $cur${curMs == null ? '' : ' · $curMs мс'}', key: const Key('warp-pick-applied'), style: bold),
        Text(ok.isEmpty ? 'Проверено вариантов: $tried, рабочих нет' : 'Проверено вариантов: $tried, рабочих: ${ok.length}. Лучшие:', key: const Key('warp-pick-result'), style: small),
        for (final r in ok.take(3)) best('${r.profile}', '${r.latencyMs} мс'),
      ]),
    );
  }
}

/// «Ручные параметры»: поля WireGuard и MASQUE во вкладках.
class WarpManualPage extends StatefulWidget {
  const WarpManualPage({super.key, required this.model, this.initialTab});

  final AppModel model;
  final String? initialTab; // wireguard | awg | masque; по умолчанию по состоянию

  @override
  State<WarpManualPage> createState() => _WarpManualPageState();
}

class _WarpManualPageState extends State<WarpManualPage> {
  final endpoint = TextEditingController();
  final port = TextEditingController();
  final mtu = TextEditingController();
  final maskHost = TextEditingController();
  final mqSni = TextEditingController();
  final mqHost = TextEditingController();
  final mqPort = TextEditingController();
  String mqVhttp = 'auto';
  String mask = '';
  String browser = '';
  String tab = 'wireguard';
  final awg = {for (final k in _awgKeys) k: TextEditingController()};
  Map<String, String> _lastAwg = const {};
  Object? _lastScan, _lastPick, _lastState;
  bool _pendingFill = false;

  AppModel get m => widget.model;

  @override
  void initState() {
    super.initState();
    tab = widget.initialTab ?? (m.warpState?.isMasque == true ? 'masque' : 'wireguard');
    _lastScan = m.warpScanResults;
    _lastPick = m.masquePick;
    _lastState = m.warpState;
    _fill();
    _fillAwg();
    m.addListener(_onModel);
  }

  /// Подбор сам записывает лучший вариант в параметры: пока страница открыта, поля подтягивают новые значения (сразу и когда придёт свежее состояние).
  void _onModel() {
    final scanChanged = !identical(_lastScan, m.warpScanResults) || !identical(_lastPick, m.masquePick);
    final stateChanged = !identical(_lastState, m.warpState);
    final ownAwg = m.warpState?.ownAwg;
    if (ownAwg != null && !mapEquals(ownAwg, _lastAwg)) {
      // значения в ядре изменились (применили, очистили, загрузили .conf): поля подтягивают их; правки без применения не затираются, пока состояние то же
      WidgetsBinding.instance.addPostFrameCallback((_) => _fillAwg());
    }
    _lastScan = m.warpScanResults;
    _lastPick = m.masquePick;
    _lastState = m.warpState;
    if (scanChanged && (m.warpScanResults != null || m.masquePick != null)) {
      _pendingFill = true;
    }
    if (_pendingFill && stateChanged && !m.warpScanning && !m.masquePicking) {
      _pendingFill = false;
      WidgetsBinding.instance.addPostFrameCallback((_) => _fill());
    }
  }

  @override
  void dispose() {
    m.removeListener(_onModel);
    for (final c in [endpoint, port, mtu, maskHost, mqSni, mqHost, mqPort, ...awg.values]) {
      c.dispose();
    }
    super.dispose();
  }

  void _fill() {
    final s = m.warpState;
    if (s == null || !mounted) return;
    setState(() {
      // профиль подобран автоматикой (auto_profile): в полях он не ввод пользователя, пусть остаётся подсказкой с пометкой
      final own = !s.autoProfile;
      endpoint.text = own ? s.manual['warp.endpoint'] ?? '' : '';
      port.text = own ? s.manual['warp.port'] ?? '' : '';
      mtu.text = own ? s.manual['warp.mtu'] ?? '' : '';
      maskHost.text = s.manual['warp.mask_host'] ?? '';
      mask = own ? s.manual['warp.mask'] ?? '' : '';
      browser = s.manual['warp.browser'] ?? '';
      mqSni.text = s.manual['warp.masque_sni'] ?? '';
      mqHost.text = s.manual['warp.masque_host'] ?? '';
      mqPort.text = s.manual['warp.masque_port'] ?? '';
      final v = s.manual['warp.masque_vhttp'] ?? 'auto';
      mqVhttp = _vhttps.contains(v) ? v : 'auto';
    });
  }

  void _fillAwg() {
    final s = m.warpState;
    if (s == null || !mounted) return;
    setState(() {
      _lastAwg = Map.of(s.ownAwg);
      for (final k in _awgKeys) {
        awg[k]!.text = s.ownAwg[k] ?? '';
      }
    });
  }

  /// Непустые поля AmneziaWG (значения без пробелов по краям).
  Map<String, String> _awgParams() => {
        for (final k in _awgKeys)
          if (awg[k]!.text.trim().isNotEmpty) k: awg[k]!.text.trim(),
      };

  bool get _awgInvalid => _awgKeys.any((k) => warpAwgError(k, awg[k]!.text) != null);

  Map<String, String> _params() {
    final p = {
      'warp.endpoint': endpoint.text.trim(),
      'warp.port': port.text.trim(),
      'warp.mask': mask,
      'warp.mtu': mtu.text.trim(),
      'warp.mask_host': maskHost.text.trim(),
      'warp.browser': browser,
    };
    // автопрофиль и поля профиля не тронуты: не отправлять пустые значения, иначе «Применить» сбросило бы подобранный профиль
    if (m.warpState?.autoProfile == true && p['warp.endpoint']!.isEmpty && p['warp.port']!.isEmpty && p['warp.mtu']!.isEmpty && mask.isEmpty) {
      for (final k in ['warp.endpoint', 'warp.port', 'warp.mask', 'warp.mtu']) {
        p.remove(k);
      }
    }
    return p;
  }

  Map<String, String> _masqueParams() => {
        'warp.masque_sni': mqSni.text.trim(),
        'warp.masque_vhttp': mqVhttp == 'auto' ? '' : mqVhttp,
        'warp.masque_host': mqHost.text.trim(),
        'warp.masque_port': mqPort.text.trim(),
      };

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: m,
      builder: (context, _) {
        final s = m.warpState;
        return Scaffold(
          appBar: AppBar(title: const Text('Ручные параметры')),
          body: s == null
              ? const Center(child: CircularProgressIndicator())
              : ListView(padding: const EdgeInsets.fromLTRB(16, 16, 16, _bottomPad), children: [
                  SizedBox(
                    width: double.infinity,
                    child: SegmentedButton<String>(
                      key: const Key('warp-manual-tab'),
                      segments: [
                        ButtonSegment(value: 'wireguard', label: _segText('WireGuard')),
                        ButtonSegment(value: 'awg', label: _segText('AmneziaWG'), enabled: s.hasWireGuard),
                        ButtonSegment(value: 'masque', label: _segText('MASQUE'), enabled: s.hasMasque),
                      ],
                      selected: {(tab == 'masque' && s.hasMasque) || (tab == 'awg' && s.hasWireGuard) ? tab : 'wireguard'},
                      showSelectedIcon: false,
                      onSelectionChanged: (v) => setState(() => tab = v.first),
                    ),
                  ),
                  const SizedBox(height: 4),
                  if (tab != 'awg') // у вкладки AmneziaWG своя подсказка про пустые поля (ниже): две подряд дублировали бы друг друга
                    Padding(
                      padding: const EdgeInsets.only(top: 8, bottom: 14),
                      child: Text('Пустое поле: по умолчанию. «Применить» перезапускает VPN.', style: Theme.of(context).textTheme.bodySmall),
                    ),
                  if (tab == 'masque' && s.hasMasque)
                    ..._masque(context, s)
                  else if (tab == 'awg' && s.hasWireGuard)
                    ..._awgTab(context, s)
                  else
                    ..._wireguard(context, s),
                ]),
        );
      },
    );
  }

  List<Widget> _wireguard(BuildContext context, WarpStateDto s) {
    final off = !s.enabled || s.isMasque || m.warpApplying;
    return [
      if (s.isMasque) Padding(padding: const EdgeInsets.only(bottom: 12), child: Text('Сейчас включён MASQUE: параметры WireGuard не применяются.', style: Theme.of(context).textTheme.bodySmall)),
      _field(endpoint, 'Адрес', hint: 'engage.cloudflareclient.com или 188.114.96.74', auto: s.current?.endpoint),
      Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Expanded(child: _field(port, 'Порт', hint: '2408', number: true, auto: (s.current?.port ?? 0) > 0 ? '${s.current!.port}' : null)),
        const SizedBox(width: 12),
        Expanded(child: _field(mtu, 'MTU', hint: '1280', number: true, auto: (s.current?.mtu ?? 0) > 0 ? '${s.current!.mtu}' : null)),
      ]),
      DropdownButtonFormField<String>(
        // ignore: deprecated_member_use
        value: _masks.contains(mask) ? mask : null,
        isExpanded: true,
        decoration: InputDecoration(labelText: 'Маскировка', helperText: !_masks.contains(mask) && (s.current?.mask ?? '').isNotEmpty ? 'подобрано автоматически: ${s.current!.mask == 'none' ? 'нет' : s.current!.mask}' : null),
        items: [for (final x in _masks) DropdownMenuItem(value: x, child: Text(x == 'none' ? 'нет (обычный WireGuard)' : x))],
        onChanged: (v) => setState(() => mask = v ?? ''),
      ),
      const SizedBox(height: 12),
      _field(maskHost, 'Домен маскировки', hint: 'www.google.com'),
      DropdownButtonFormField<String>(
        // ignore: deprecated_member_use
        value: browser,
        isExpanded: true,
        decoration: const InputDecoration(labelText: 'Браузер для маскировки quic'),
        items: [for (final x in _browsers) DropdownMenuItem(value: x, child: Text(x.isEmpty ? 'по умолчанию' : x))],
        onChanged: (v) => setState(() => browser = v ?? ''),
      ),
      const SizedBox(height: 12),
      Wrap(spacing: 12, runSpacing: 8, children: [
        FilledButton(
          key: const Key('warp-apply'),
          onPressed: off ? null : () async { if (await m.applyWarpParams(_params())) _fill(); },
          child: const Text('Применить'),
        ),
        OutlinedButton(
          key: const Key('warp-reset'),
          onPressed: off ? null : () async { await m.resetWarp(); _fill(); },
          child: const Text('Сбросить к умолчанию'),
        ),
      ]),
    ];
  }

  Widget _awgField(String key, {bool multiline = false}) {
    final label = '${key[0].toUpperCase()}${key.substring(1)}';
    final err = warpAwgError(key, awg[key]!.text);
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: TextField(
        key: Key('warp-awg-$key'),
        controller: awg[key],
        onChanged: (_) => setState(() {}),
        keyboardType: multiline ? TextInputType.multiline : (_awgHs.contains(key) ? TextInputType.text : TextInputType.number),
        minLines: multiline ? 1 : null,
        maxLines: multiline ? 4 : 1,
        style: multiline ? const TextStyle(fontFamily: 'monospace') : null,
        decoration: InputDecoration(labelText: label, errorText: err, errorMaxLines: 2, hintText: multiline ? '<b 0x…><r 16>' : (_awgHs.contains(key) ? 'число или a-b' : null)),
      ),
    );
  }

  List<Widget> _awgTab(BuildContext context, WarpStateDto s) {
    final small = Theme.of(context).textTheme.bodySmall;
    final busy = _busy(m);
    final off = !s.enabled || busy;
    final params = _awgParams();
    final invalid = _awgInvalid;
    return [
      Padding(
        padding: const EdgeInsets.only(bottom: 12),
        child: Text('Пусто = встроенная маскировка. Если задан хотя бы один параметр, они заменяют её целиком (как профиль из .conf).', key: const Key('warp-awg-hint'), style: small),
      ),
      if (s.isMasque) Padding(padding: const EdgeInsets.only(bottom: 12), child: Text('Сейчас включён MASQUE: параметры AmneziaWG применятся после возврата на WireGuard или AmneziaWG.', style: small)),
      Row(children: [
        for (final k in ['jc', 'jmin', 'jmax']) ...[
          if (k != 'jc') const SizedBox(width: 12),
          Expanded(child: _awgField(k)),
        ],
      ]),
      Row(children: [Expanded(child: _awgField('s1')), const SizedBox(width: 12), Expanded(child: _awgField('s2'))]),
      Row(children: [Expanded(child: _awgField('s3')), const SizedBox(width: 12), Expanded(child: _awgField('s4'))]),
      Row(children: [Expanded(child: _awgField('h1')), const SizedBox(width: 12), Expanded(child: _awgField('h2'))]),
      Row(children: [Expanded(child: _awgField('h3')), const SizedBox(width: 12), Expanded(child: _awgField('h4'))]),
      Theme(
        data: Theme.of(context).copyWith(dividerColor: Colors.transparent),
        child: ExpansionTile(
          key: const Key('warp-awg-packets'),
          tilePadding: EdgeInsets.zero,
          childrenPadding: EdgeInsets.zero,
          initiallyExpanded: _awgIs.any((k) => (s.ownAwg[k] ?? '').isNotEmpty),
          title: const Text('Пакеты I1–I5'),
          children: [for (final k in _awgIs) _awgField(k, multiline: true)],
        ),
      ),
      if (awgMissingDecoys(params))
        Container(
          key: const Key('warp-awg-no-i-warning'),
          margin: const EdgeInsets.only(top: 4, bottom: 8),
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(color: Theme.of(context).colorScheme.errorContainer, borderRadius: BorderRadius.circular(8)),
          child: Text(
            'Пакеты-приманки I1–I5 не заданы. Без них такой профиль в ряде сетей (в том числе у провайдеров РФ) пропускает через туннель только первый запрос, '
            'а при включённой цепочке через WARP проверки всех узлов будут падать. Перед «Применить» добавьте I1–I5 из рабочего конфига.',
            style: small?.copyWith(color: Theme.of(context).colorScheme.onErrorContainer),
          ),
        ),
      const SizedBox(height: 4),
      Wrap(spacing: 12, runSpacing: 8, children: [
        FilledButton(
          key: const Key('warp-awg-apply'),
          onPressed: off || invalid ? null : () async { if (await m.applyWarpAwg(params)) _fillAwg(); },
          child: const Text('Применить'),
        ),
        OutlinedButton(
          key: const Key('warp-awg-reset'),
          onPressed: off ? null : () async { if (await m.clearWarpAwg()) _fillAwg(); },
          child: const Text('Сбросить'),
        ),
      ]),
      Padding(
        padding: const EdgeInsets.only(top: 8),
        child: Text('«Сбросить» возвращает встроенную маскировку. «Применить» перезапускает VPN.', style: small),
      ),
    ];
  }

  List<Widget> _masque(BuildContext context, WarpStateDto s) {
    final small = Theme.of(context).textTheme.bodySmall;
    final info = s.masque;
    final pick = m.masquePick ?? info.lastPick;
    final busy = _busy(m);
    return [
      Text('Режим HTTP: ${masqueModeLabel(info, pick)}', key: const Key('warp-masque-mode'), style: small),
      const SizedBox(height: 2),
      Text('Адрес: ${info.host}:${info.port}${info.sni.isEmpty ? '' : ' · SNI ${info.sni}'}', style: small),
      const SizedBox(height: 12),
      DropdownButtonFormField<String>(
        key: const Key('warp-masque-vhttp'),
        // ignore: deprecated_member_use
        value: mqVhttp,
        isExpanded: true,
        decoration: const InputDecoration(labelText: 'Версия HTTP'),
        items: [for (final x in _vhttps) DropdownMenuItem(value: x, child: Text(_vhttpLabel(x)))],
        onChanged: (v) => setState(() => mqVhttp = v ?? 'auto'),
      ),
      const SizedBox(height: 12),
      _field(mqSni, 'SNI MASQUE', hint: _masqueSnis.first),
      Row(children: [
        Expanded(flex: 2, child: _field(mqHost, 'Адрес MASQUE', hint: info.host.isEmpty ? '162.159.198.2' : info.host)),
        const SizedBox(width: 12),
        Expanded(child: _field(mqPort, 'Порт MASQUE', hint: '443', number: true)),
      ]),
      Wrap(spacing: 12, runSpacing: 8, children: [
        FilledButton(
          key: const Key('warp-masque-apply'),
          onPressed: busy ? null : () async { if (await m.applyWarpMasqueParams(_masqueParams())) _fill(); },
          child: const Text('Применить'),
        ),
        OutlinedButton(
          key: const Key('warp-masque-reset'),
          onPressed: busy ? null : () async { if (await m.applyWarpMasqueParams({'warp.masque_sni': '', 'warp.masque_vhttp': '', 'warp.masque_host': '', 'warp.masque_port': ''})) _fill(); },
          child: const Text('Сбросить'),
        ),
      ]),
    ];
  }

  /// [auto] — значение, подобранное автоматически (warp.auto, подбор под сеть): пока поле пустое (ручного значения нет), оно показывается
  /// подсказкой с пометкой, а в поле не подставляется, чтобы «Применить» не закрепило его как ручное.
  Widget _field(TextEditingController c, String label, {String? hint, bool number = false, String? auto}) {
    final showAuto = auto != null && auto.isNotEmpty && c.text.trim().isEmpty;
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: TextField(
        controller: c,
        onChanged: auto == null ? null : (_) => setState(() {}),
        keyboardType: number ? TextInputType.number : TextInputType.text,
        decoration: InputDecoration(labelText: label, hintText: showAuto ? auto : hint, helperText: showAuto ? 'подобрано автоматически: $auto' : null),
      ),
    );
  }
}

/// «Аккаунт»: перегенерация, MASQUE-устройство, загрузка, свой профиль AmneziaWG, ошибки.
class WarpAccountPage extends StatelessWidget {
  const WarpAccountPage({super.key, required this.model});

  final AppModel model;

  @override
  Widget build(BuildContext context) {
    final m = model;
    return ListenableBuilder(
      listenable: m,
      builder: (context, _) {
        final s = m.warpState;
        final small = Theme.of(context).textTheme.bodySmall;
        final busy = _busy(m);
        return Scaffold(
          appBar: AppBar(title: const Text('Аккаунт WARP')),
          body: s == null
              ? const Center(child: CircularProgressIndicator())
              : ListView(padding: EdgeInsets.fromLTRB(16, 8, 16, m.warpError == null ? _bottomPad : _toastRoom), children: [
                  ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: m.warpBusy ? _spinner() : const Icon(Icons.autorenew),
                    title: const Text('Перегенерировать аккаунт'),
                    subtitle: const Text('Новые ключи; если сеть режет, можно указать прокси, иначе пойдёт через выбранный узел'),
                    enabled: !m.warpBusy,
                    onTap: () => warpRegisterDialog(context, m),
                  ),
                  ListTile(
                    key: const Key('warp-masque-register'),
                    contentPadding: EdgeInsets.zero,
                    leading: const Icon(Icons.app_registration),
                    title: Text(s.hasMasque ? 'Перерегистрировать MASQUE-устройство' : 'Зарегистрировать MASQUE-устройство'),
                    subtitle: const Text('Отдельное устройство Cloudflare для режима MASQUE'),
                    enabled: !busy,
                    onTap: () => warpRegisterDialog(context, m, masque: true),
                  ),
                  ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: const Icon(Icons.file_open_outlined),
                    title: const Text('Загрузить аккаунт'),
                    subtitle: const Text('Из буфера обмена или файла: warp-account.json, .conf'),
                    enabled: !m.warpBusy,
                    onTap: () => warpImportDialog(context, m),
                  ),
                  if (s.ownAwg.isNotEmpty) ...[
                    const Divider(height: 24),
                    Text('Свой профиль AmneziaWG (${s.ownAwgLine})', key: const Key('warp-own-awg')),
                    const SizedBox(height: 2),
                    Text(
                      'Параметры из вашего профиля заменяют маскировку целиком; подбор меняет только адрес и порт. '
                      'Вернуть встроенную маскировку: «Ручные параметры» → AmneziaWG → «Сбросить».',
                      key: const Key('warp-own-awg-hint'),
                      style: small,
                    ),
                  ],
                  if (m.warpError != null) _errorCard(context, const Key('warp-account-error'), m.warpError!),
                ]),
        );
      },
    );
  }
}

/// «Для другого устройства»: .conf, который проходит в вашей сети. Brod при этом ничего не переключает.
class WarpOtherDevicePage extends StatelessWidget {
  const WarpOtherDevicePage({super.key, required this.model});

  final AppModel model;

  @override
  Widget build(BuildContext context) {
    final m = model;
    return ListenableBuilder(
      listenable: m,
      builder: (context, _) {
        final s = m.warpState;
        return Scaffold(
          appBar: AppBar(title: const Text('Для другого устройства')),
          body: s == null
              ? const Center(child: CircularProgressIndicator())
              : ListView(padding: const EdgeInsets.fromLTRB(16, 16, 16, _bottomPad), children: [
                  OutlinedButton.icon(
                    key: const Key('warp-pick'),
                    icon: m.warpPicking ? _spinner() : const Icon(Icons.ios_share),
                    label: Text(m.warpPicking ? 'Подбираю профиль… (до нескольких минут)' : 'Создать .conf для другого устройства'),
                    onPressed: !s.enabled || s.isMasque || m.warpPicking || m.warpScanning || s.scanning
                        ? null
                        : () async {
                            final r = await m.pickWarp();
                            if (r != null && context.mounted) await warpPickDialog(context, m, r);
                          },
                  ),
                  const SizedBox(height: 8),
                  Text(
                    s.isMasque
                        ? 'Недоступно, пока включён MASQUE.'
                        : 'Профиль WARP, который проходит в вашей сети, файлом для роутера или другого приложения (AmneziaWG). Brod при этом ничего не переключает.',
                    key: const Key('warp-pick-hint'),
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                ]),
        );
      },
    );
  }
}
