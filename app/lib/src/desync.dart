import 'dart:io';

import 'package:flutter/material.dart';

import 'api.dart';

/// Выбор desync в правиле (движок обхода DPI, core/desync.go): профиль off | auto | custom, пресет, поля вручную и подбор под сеть.

/// Готовый набор движка: имя как в `DesyncCandidates` ядра, подпись для списка.
class DesyncPresetInfo {
  const DesyncPresetInfo(this.name, this.title, {this.linuxOnly = false, this.androidToo = false});

  final String name;
  final String title;
  final bool linuxOnly; // ложный пакет: только Linux
  final bool androidToo; // …и ещё Android (ядро Brod предлагает его там кандидатом подбора, по умолчанию не включает)
}

const desyncPresetInfos = <DesyncPresetInfo>[
  DesyncPresetInfo('split-sni', 'Разрез ClientHello на имени сайта'),
  DesyncPresetInfo('disorder-midsld', 'Первый кусок позже второго'),
  DesyncPresetInfo('fake-ttl', 'Ложный ClientHello с коротким TTL', linuxOnly: true, androidToo: true),
  DesyncPresetInfo('fake-ttl-rnd', 'Ложный ClientHello со случайными полями и именем', linuxOnly: true, androidToo: true),
  DesyncPresetInfo('fake-md5sig', 'Ложный ClientHello с подписью TCP-MD5', linuxOnly: true),
  DesyncPresetInfo('oob-sni', 'Срочный байт после первого куска (рискованно)', linuxOnly: true, androidToo: true),
];

/// Ложные пакеты, доступные на платформе (как в `desyncPlatformNote`): Linux все, Android короткий TTL, Windows ни одного. Уже выбранное значение остаётся в списке.
Map<String, String> desyncFoolingsFor(String current, {bool? linux, bool? android}) {
  final allowed = (linux ?? Platform.isLinux)
      ? desyncFoolings.keys.toSet()
      : (android ?? Platform.isAndroid)
          ? {'', 'ttl'}
          : {''};
  return {for (final e in desyncFoolings.entries) if (allowed.contains(e.key) || e.key == current) e.key: e.value};
}

const desyncFoolings = {'': 'без ложного пакета', 'ttl': 'короткий TTL', 'md5sig': 'подпись TCP-MD5', 'badsum': 'битая сумма (нужны права)', 'badseq': 'сдвиг номера (нужны права)'};

final _pointRe = RegExp(r'^([1-9][0-9]{0,4}|(sni_start|sni_mid|sni_end|midsld|sni_ext|ext_start)([+-][0-9]{1,4})?)$');
final _hostRe = RegExp(r'^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$');

/// Значение редактора desync: то, что хранится в поле `desync` правила. Поля, которых редактор не знает, при правке не теряются.
class DesyncSpec {
  DesyncSpec({this.profile = 'off', this.preset = '', this.split = '', this.disorder = false, this.fooling = '', this.fakeTtl = '', this.fakeSni = '', this.pauseMin = '', this.pauseMax = '', this.oob = false, List<String>? fakeMods, Map<String, dynamic>? extra}) : fakeMods = fakeMods ?? [], extra = extra ?? {};

  String profile; // off | auto | custom
  String preset; // только при auto; пусто — первый набор платформы
  String split; // точки разреза через запятую
  bool disorder;
  String fooling; // '' | ttl | md5sig | badsum | badseq
  String fakeTtl, fakeSni, pauseMin, pauseMax;
  bool oob; // один срочный байт после первого куска (Linux и Android)
  List<String> fakeMods; // rnd | rndsni: случайные поля и имя в ложном пакете
  final Map<String, dynamic> extra;

  static const _known = {'profile', 'preset', 'split', 'disorder', 'fooling', 'fake_ttl', 'fake_sni', 'fake_mods', 'oob', 'pause_min_ms', 'pause_max_ms'};

  factory DesyncSpec.fromJson(Map<String, dynamic>? j) {
    if (j == null) return DesyncSpec();
    String num0(Object? v) => v is num && v != 0 ? '${v.toInt()}' : '';
    final p = (j['profile'] as String?) ?? 'off';
    return DesyncSpec(
      profile: const {'off', 'auto', 'custom'}.contains(p) ? p : 'off',
      preset: (j['preset'] as String?) ?? '',
      split: [for (final s in (j['split'] as List?) ?? const []) '$s'].join(', '),
      disorder: j['disorder'] == true,
      fooling: (j['fooling'] as String?) ?? '',
      fakeTtl: num0(j['fake_ttl']),
      fakeSni: (j['fake_sni'] as String?) ?? '',
      oob: j['oob'] == true,
      fakeMods: [for (final m in (j['fake_mods'] as List?) ?? const []) '$m'],
      pauseMin: num0(j['pause_min_ms']),
      pauseMax: num0(j['pause_max_ms']),
      extra: {for (final e in j.entries) if (!_known.contains(e.key)) e.key: e.value},
    );
  }

  List<String> get points => split.split(RegExp(r'[\s,;]+')).map((e) => e.trim().toLowerCase()).where((e) => e.isNotEmpty).toList();

  /// Текст ошибки для профиля custom (как проверяет ядро), иначе null.
  String? validate() {
    if (profile != 'custom') return null;
    final pts = points;
    if (pts.length > 16) return 'Точек разреза не больше 16';
    for (final s in pts) {
      if (!_pointRe.hasMatch(s)) return 'Точка разреза «$s»: нужно число байт (1–65535) или sni_start, sni_mid, midsld, sni_end, sni_ext, ext_start с поправкой вида +1';
    }
    if (pts.isEmpty && !disorder && fooling.isEmpty && !oob) return 'Задайте разрез, disorder или ложный пакет';
    final ttl = fakeTtl.trim().isEmpty ? 0 : int.tryParse(fakeTtl.trim());
    if (ttl == null || ttl < 0 || ttl > 255) return 'TTL ложного пакета от 1 до 255';
    if (ttl != 0 && fooling.isEmpty && !disorder) return 'TTL нужен только вместе с ложным пакетом или disorder';
    if (fakeSni.trim().isNotEmpty) {
      if (fooling.isEmpty) return 'Имя в ложном пакете задаётся только вместе со способом ложного пакета';
      if (!_hostRe.hasMatch(fakeSni.trim().toLowerCase())) return 'Имя в ложном пакете: нужно имя сайта вроде www.example.com';
    }
    if (fakeMods.isNotEmpty && fooling.isEmpty) return 'Случайные поля ложного пакета задаются только вместе со способом ложного пакета';
    if (fakeMods.contains('rndsni') && fakeSni.trim().isNotEmpty) return 'Случайное имя заменяет имя в ложном пакете: задайте что-то одно';
    final lo = pauseMin.trim().isEmpty ? 0 : int.tryParse(pauseMin.trim());
    final hi = pauseMax.trim().isEmpty ? 0 : int.tryParse(pauseMax.trim());
    if (lo == null || hi == null || lo < 0 || hi < 0 || lo > 5000 || hi > 5000) return 'Пауза от 0 до 5000 мс';
    if (hi != 0 && hi < lo) return 'Верхняя граница паузы меньше нижней';
    return null;
  }

  /// Поле `desync` правила; null — поля нет. [hadBefore]: у правила оно уже было; выключенный профиль тогда сохраняется как {profile: off}.
  Map<String, dynamic>? toJson({bool hadBefore = false}) {
    switch (profile) {
      case 'off':
        return hadBefore ? {...extra, 'profile': 'off'} : null;
      case 'auto':
        return {...extra, 'profile': 'auto', if (preset.isNotEmpty) 'preset': preset}; // extra: поля более новой версии ядра, которых редактор не знает, не теряем
      default:
        int n(String s) => int.tryParse(s.trim()) ?? 0;
        return {
          'profile': 'custom',
          if (points.isNotEmpty) 'split': points,
          if (disorder) 'disorder': true,
          if (fooling.isNotEmpty) 'fooling': fooling,
          if (n(fakeTtl) != 0) 'fake_ttl': n(fakeTtl),
          if (fakeSni.trim().isNotEmpty) 'fake_sni': fakeSni.trim().toLowerCase(),
          if (fakeMods.isNotEmpty) 'fake_mods': fakeMods,
          if (oob) 'oob': true,
          if (n(pauseMin) != 0) 'pause_min_ms': n(pauseMin),
          if (n(pauseMax) != 0) 'pause_max_ms': n(pauseMax),
          ...extra,
        };
    }
  }
}

/// Строка итога пробы: «2 из 3, 340 мс».
/// Что умеет desync на этой платформе (по коду движка): Linux всё; Windows разрез и обратный порядок без драйвера и прав, без ложного пакета; Android
/// разрез, обратный порядок и ложный пакет с коротким TTL. Подпись TCP MD5 только на Linux (на Android ядро чаще её не даёт).
String desyncPlatformNote({bool? linux, bool? windows, bool? android}) {
  if (linux ?? Platform.isLinux) return 'На Linux доступно всё: разрез, обратный порядок кусков, ложный пакет с коротким TTL и с подписью TCP MD5.';
  if (windows ?? Platform.isWindows) return 'На Windows доступны разрез и обратный порядок кусков; ложный пакет и подпись MD5 недоступны. Права администратора и драйвер WinDivert для desync не нужны (драйвер нужен только подмене SNI).';
  if (android ?? Platform.isAndroid) return 'На Android доступны разрез, обратный порядок кусков и ложный пакет с коротким TTL; подпись MD5 только на Linux.';
  return '';
}

String desyncItemText(DesyncPickItemDto i) => '${i.ok} из ${i.total}${i.ok > 0 && i.avgMs > 0 ? ', ${i.avgMs} мс' : ''}';

/// Раздел «Обход DPI (desync)» в диалоге правила. [onPick] запускает подбор по доменам (`DaemonApi.desyncPick`); null — кнопки нет (Android, ядро без подбора).
/// [domains] — тестовые домены для подбора (пусто — по умолчанию демона). [onTakeOver] зовётся, когда desync включается (профиль или применённый результат):
/// диалог снимает несовместимые дробление TLS и подмену SNI и возвращает строку-пояснение, если что-то снял.
class DesyncSection extends StatefulWidget {
  const DesyncSection({super.key, required this.spec, this.onPick, this.onChanged, this.onTakeOver, this.domains});

  final DesyncSpec spec;
  final Future<DesyncPickDto> Function(List<String> domains)? onPick;
  final VoidCallback? onChanged;
  final String? Function()? onTakeOver;
  final List<String> Function()? domains;

  @override
  State<DesyncSection> createState() => _DesyncSectionState();
}

class _DesyncSectionState extends State<DesyncSection> {
  DesyncSpec get s => widget.spec;
  late final split = TextEditingController(text: s.split);
  late final ttl = TextEditingController(text: s.fakeTtl);
  late final sni = TextEditingController(text: s.fakeSni);
  late final pmin = TextEditingController(text: s.pauseMin);
  late final pmax = TextEditingController(text: s.pauseMax);
  bool busy = false;
  DesyncPickDto? result;
  String error = '';
  String notice = ''; // что сняли при включении desync

  void _changed() {
    widget.onChanged?.call();
    setState(() {});
  }

  @override
  void dispose() {
    for (final c in [split, ttl, sni, pmin, pmax]) {
      c.dispose();
    }
    super.dispose();
  }

  List<DesyncPresetInfo> get _presets => [for (final p in desyncPresetInfos) if (!p.linuxOnly || Platform.isLinux || (p.androidToo && Platform.isAndroid)) p];

  Future<void> _pick() async {
    setState(() {
      busy = true;
      error = '';
      result = null;
    });
    try {
      final r = await widget.onPick!(widget.domains?.call() ?? const []);
      if (mounted) setState(() => result = r);
    } on ApiException catch (e) {
      if (mounted) setState(() => error = e.message);
    } catch (e) {
      if (mounted) setState(() => error = 'Подбор не удался: $e');
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  void _apply(DesyncPickItemDto it) {
    final n = DesyncSpec.fromJson(it.rule);
    s
      ..profile = n.profile
      ..preset = n.preset
      ..split = n.split
      ..disorder = n.disorder
      ..fooling = n.fooling
      ..fakeTtl = n.fakeTtl
      ..fakeSni = n.fakeSni
      ..fakeMods = n.fakeMods
      ..oob = n.oob
      ..pauseMin = n.pauseMin
      ..pauseMax = n.pauseMax;
    notice = widget.onTakeOver?.call() ?? '';
    split.text = s.split;
    ttl.text = s.fakeTtl;
    sni.text = s.fakeSni;
    pmin.text = s.pauseMin;
    pmax.text = s.pauseMax;
    _changed();
  }

  @override
  Widget build(BuildContext context) {
    final small = Theme.of(context).textTheme.bodySmall;
    final pr = result;
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      SegmentedButton<String>(
        key: const Key('desync-profile'),
        showSelectedIcon: false,
        segments: [for (final e in const {'off': 'Выкл', 'auto': 'Авто', 'custom': 'Вручную'}.entries) ButtonSegment(value: e.key, label: FittedBox(fit: BoxFit.scaleDown, child: Text(e.value, maxLines: 1, softWrap: false)))],
        selected: {s.profile},
        onSelectionChanged: (v) {
          final wasOff = s.profile == 'off';
          s.profile = v.first;
          notice = (wasOff && s.profile != 'off' ? widget.onTakeOver?.call() : null) ?? '';
          _changed();
        },
      ),
      Padding(
        padding: const EdgeInsets.only(top: 6, bottom: 4),
        child: Text(
          switch (s.profile) {
            'auto' => 'Первый пакет соединения режется набором из списка; без выбора берётся первый набор платформы. Только для «напрямую» и вместо дробления и подмены SNI выше.',
            'custom' => 'Свои точки разреза и ложный пакет. Только для «напрямую» и вместо дробления и подмены SNI выше.',
            _ => 'Движок desync не применяется. Он режет первый пакет TLS на части, меняет их порядок или подсовывает ложный пакет, чтобы оборудование провайдера не узнало запрос. Работает не у всех провайдеров: «Подобрать под мою сеть» покажет, поможет ли у вас.',
          },
          style: small,
        ),
      ),
      Padding(
        key: const Key('desync-platform'),
        padding: const EdgeInsets.only(bottom: 8),
        child: Text(desyncPlatformNote(), style: small),
      ),
      if (s.profile == 'auto')
        DropdownButtonFormField<String>(
          key: const Key('desync-preset'),
          initialValue: _presets.any((p) => p.name == s.preset) ? s.preset : '',
          isExpanded: true,
          decoration: const InputDecoration(labelText: 'Набор', border: OutlineInputBorder(), isDense: true),
          items: [
            const DropdownMenuItem(value: '', child: Text('Первый набор платформы')),
            for (final p in _presets) DropdownMenuItem(value: p.name, child: Text(p.title, overflow: TextOverflow.ellipsis)),
          ],
          onChanged: (v) {
            s.preset = v ?? '';
            _changed();
          },
        ),
      if (s.profile == 'custom') ...[
        _tf(split, 'Точки разреза', 'sni_mid, midsld+1, 2', (v) => s.split = v, helper: 'Число байт или sni_start, sni_mid, sni_end, midsld, sni_ext, ext_start с поправкой +N / −N'),
        SwitchListTile(
          key: const Key('desync-disorder'),
          contentPadding: EdgeInsets.zero,
          dense: true,
          title: const Text('Первый кусок позже (disorder)'),
          value: s.disorder,
          onChanged: (v) {
            s.disorder = v;
            _changed();
          },
        ),
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: DropdownButtonFormField<String>(
            key: const Key('desync-fooling'),
            initialValue: desyncFoolings.containsKey(s.fooling) ? s.fooling : '',
            isExpanded: true,
            decoration: const InputDecoration(labelText: 'Ложный пакет', border: OutlineInputBorder(), isDense: true),
            items: [for (final e in desyncFoolingsFor(s.fooling).entries) DropdownMenuItem(value: e.key, child: Text(e.value))],
            onChanged: (v) {
              s.fooling = v ?? '';
              _changed();
            },
          ),
        ),
        _tf(ttl, 'TTL ложного пакета', '4', (v) => s.fakeTtl = v, number: true),
        _tf(sni, 'Имя в ложном пакете', 'www.google.com', (v) => s.fakeSni = v),
        if (s.fooling.isNotEmpty) ...[
          SwitchListTile(
            key: const Key('desync-mod-rnd'),
            contentPadding: EdgeInsets.zero,
            dense: true,
            title: const Text('Случайные поля в ложном пакете'),
            subtitle: const Text('random и session id ложного ClientHello заменяются случайными байтами'),
            value: s.fakeMods.contains('rnd'),
            onChanged: (v) {
              v ? s.fakeMods.add('rnd') : s.fakeMods.remove('rnd');
              _changed();
            },
          ),
          SwitchListTile(
            key: const Key('desync-mod-rndsni'),
            contentPadding: EdgeInsets.zero,
            dense: true,
            title: const Text('Случайное имя в ложном пакете'),
            subtitle: const Text('Вместо заданного имени; поле имени выше тогда не нужно'),
            value: s.fakeMods.contains('rndsni'),
            onChanged: (v) {
              v ? s.fakeMods.add('rndsni') : s.fakeMods.remove('rndsni');
              _changed();
            },
          ),
        ],
        if (Platform.isLinux || Platform.isAndroid)
          SwitchListTile(
            key: const Key('desync-oob'),
            contentPadding: EdgeInsets.zero,
            dense: true,
            title: const Text('Срочный байт после первого куска (oob)'),
            subtitle: const Text('Сервер его отбрасывает, DPI видит лишний байт. Сервер, читающий срочные данные в поток, оборвёт соединение: включайте после подбора'),
            value: s.oob,
            onChanged: (v) {
              s.oob = v;
              _changed();
            },
          ),
        Row(children: [
          Expanded(child: _tf(pmin, 'Пауза от, мс', '0', (v) => s.pauseMin = v, number: true)),
          const SizedBox(width: 8),
          Expanded(child: _tf(pmax, 'до, мс', '0', (v) => s.pauseMax = v, number: true)),
        ]),
      ],
      if (notice.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 6), child: Text(notice, key: const Key('desync-notice'), style: small)),
      if (s.validate() case final e?) Padding(padding: const EdgeInsets.only(top: 6), child: Text(e, key: const Key('desync-error'), style: TextStyle(color: Theme.of(context).colorScheme.error, fontSize: 12))),
      if (widget.onPick != null) ...[
        const SizedBox(height: 10),
        Align(
          alignment: Alignment.centerLeft,
          child: OutlinedButton.icon(
            key: const Key('desync-pick'),
            icon: busy ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)) : const Icon(Icons.search),
            label: Text(busy ? 'Подбор идёт…' : 'Подобрать под мою сеть'),
            onPressed: busy ? null : _pick,
          ),
        ),
        Padding(
          padding: const EdgeInsets.only(top: 4),
          child: Text('Пробует наборы против сайтов правила (или тестовых по умолчанию) мимо VPN; до двух минут. Результат подставляется сюда, правило сохраняется кнопкой «Готово».', style: small),
        ),
      ],
      if (error.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 6), child: Text(error, key: const Key('desync-pick-error'), style: TextStyle(color: Theme.of(context).colorScheme.error))),
      if (pr != null) _results(pr, small),
    ]);
  }

  Widget _results(DesyncPickDto pr, TextStyle? small) {
    return Column(key: const Key('desync-results'), crossAxisAlignment: CrossAxisAlignment.start, children: [
      const SizedBox(height: 8),
      if (pr.baseline != null) Text('Без обхода: ${desyncItemText(pr.baseline!)}${_firstError(pr.baseline!)}', style: small),
      for (final it in pr.results)
        ListTile(
          key: Key('desync-result-${it.name}'),
          contentPadding: EdgeInsets.zero,
          dense: true,
          title: Text(it.title.isEmpty ? it.name : it.title, overflow: TextOverflow.ellipsis),
          subtitle: Text('${desyncItemText(it)}${it.best(pr) ? ' · лучший' : ''}'),
          trailing: it.ok > 0 && it.rule != null ? TextButton(onPressed: () => _apply(it), child: const Text('Применить')) : null,
        ),
      if (pr.note.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 4), child: Text(pr.note, style: small)),
    ]);
  }

  Widget _tf(TextEditingController c, String label, String hint, void Function(String) on, {String? helper, bool number = false}) => Padding(
        padding: const EdgeInsets.only(top: 8),
        child: TextField(
          controller: c,
          keyboardType: number ? TextInputType.number : null,
          onChanged: (v) {
            on(v);
            widget.onChanged?.call();
            setState(() {});
          },
          decoration: InputDecoration(labelText: label, hintText: hint, helperText: helper, helperMaxLines: 2, border: const OutlineInputBorder(), isDense: true),
        ),
      );
}

/// Первая причина сбоя пробы для строки итога: если без обхода не открылось ничего, видно, это блок или, скажем, нет сети.
String _firstError(DesyncPickItemDto i) {
  if (i.ok > 0) return '';
  for (final d in i.domains) {
    if (d.error.isNotEmpty) return ' (${d.domain}: ${d.error})';
  }
  return '';
}

extension on DesyncPickItemDto {
  bool best(DesyncPickDto p) => p.best != null && p.best!.name == name;
}
