import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/warp_page.dart';
import 'package:brod/src/widgets.dart';

class _WarpApi implements DaemonApi {
  WarpStateDto state = const WarpStateDto(enabled: true, current: WarpProfileDto(endpoint: '162.159.192.1', port: 2408, mask: 'quic'));
  final calls = <String>[];
  Map<String, String>? applied;

  @override
  Future<WarpStateDto> warpState() async => state;

  @override
  Future<List<WarpScanResultDto>> warpScan({bool apply = true, int stopAtGood = 0}) async {
    calls.add('scan');
    state = WarpStateDto(
        enabled: true,
        manual: scanApplies ? const {'warp.endpoint': '188.114.97.9', 'warp.port': '987', 'warp.mask': 'quic'} : const {},
        current: const WarpProfileDto(endpoint: '188.114.97.9', port: 987, mask: 'quic'),
        remembered: const WarpProfileDto(endpoint: '188.114.97.9', port: 987, mask: 'quic'));
    return const [
      WarpScanResultDto(profile: WarpProfileDto(endpoint: '162.159.192.1', port: 2408, mask: 'quic'), cls: 'timeout'),
      WarpScanResultDto(profile: WarpProfileDto(endpoint: '188.114.97.9', port: 987, mask: 'quic'), ok: true, latencyMs: 406),
      WarpScanResultDto(profile: WarpProfileDto(endpoint: '188.114.96.74', port: 2408, mask: 'none'), ok: true, latencyMs: 395),
    ];
  }

  @override
  Future<WarpPickDto> warpPick({int top = 5}) async {
    calls.add('pick');
    return const WarpPickDto(
      tried: 40,
      ranked: [WarpScanResultDto(profile: WarpProfileDto(endpoint: '162.159.192.1', port: 4500, mask: 'dns'), ok: true, latencyMs: 310, stable: 3)],
      conf: '[Interface]\nPrivateKey = fake\n',
      note: 'пояснение',
    );
  }

  @override
  Future<void> warpParams(Map<String, String> params) async {
    calls.add('params');
    applied = params;
    state = WarpStateDto(enabled: true, manual: {for (final e in params.entries) if (e.value.isNotEmpty) e.key: e.value});
  }

  @override
  Future<void> warpReset() async => calls.add('reset');

  String? regError;
  String? lastText;
  String? lastProxy;

  @override
  Future<String> warpRegister({bool replace = false, String proxy = ''}) async {
    calls.add('register');
    lastProxy = proxy;
    if (regError != null) throw ApiException(502, regError!);
    return 'WARP настроен';
  }

  @override
  Future<String> warpImportText(String text, {bool replace = false}) async {
    calls.add('import-text');
    lastText = text;
    return 'Аккаунт WARP загружен';
  }

  // MASQUE
  final settingsPut = <String, String>{};
  Map<String, String>? masqueApplied;
  bool pickOk = true;
  bool probeOk = true;
  bool scanApplies = false;

  @override
  Future<void> putSetting(String key, String value) async {
    calls.add('put $key=$value');
    settingsPut[key] = value;
    if (key == 'warp.auto') state = WarpStateDto(enabled: true, auto: value == '1', current: state.current);
    if (key == 'warp.transport') {
      state = WarpStateDto(enabled: true, transport: value, hasMasque: state.hasMasque, hasWireGuard: state.hasWireGuard, masque: state.masque);
    }
  }

  @override
  Future<String> warpMasqueRegister({bool replace = false, String proxy = ''}) async {
    calls.add('masque-register replace=$replace');
    if (regError != null) throw ApiException(502, regError!);
    state = WarpStateDto(enabled: true, transport: state.transport, hasMasque: true, masque: const WarpMasqueInfoDto(registered: true, host: '162.159.198.2', port: 443));
    return 'MASQUE-устройство зарегистрировано';
  }

  @override
  Future<WarpMasqueProbeDto> warpProbe() async {
    calls.add('probe');
    if (!probeOk) return const WarpMasqueProbeDto(ok: false, cls: 'timeout');
    return const WarpMasqueProbeDto(ok: true, latencyMs: 411);
  }

  @override
  Future<WarpMasqueProbeDto> warpMasqueProbe() async {
    calls.add('masque-probe');
    if (!probeOk) return const WarpMasqueProbeDto(ok: false, cls: 'timeout', vhttp: 'auto', host: '162.159.198.2', port: 443);
    return const WarpMasqueProbeDto(ok: true, latencyMs: 459, vhttp: 'auto', host: '162.159.198.2', port: 443);
  }

  @override
  Future<WarpMasquePickDto> warpMasquePick({bool apply = true}) async {
    calls.add('masque-pick');
    if (!pickOk) return const WarpMasquePickDto(candidates: [WarpMasqueCandidateDto(host: '162.159.198.2', vhttp: 'h3', cls: 'timeout')]);
    return const WarpMasquePickDto(
      candidates: [
        WarpMasqueCandidateDto(host: '162.159.198.1', sni: 'zt-masque.cloudflareclient.com', vhttp: 'h2', ok: true, latencyMs: 210),
        WarpMasqueCandidateDto(host: '162.159.198.2', vhttp: 'h3', cls: 'timeout'),
      ],
      applied: true,
      h3Ok: false,
      h2Ok: true,
    );
  }

  @override
  Future<void> warpMasqueParams(Map<String, String> params) async {
    calls.add('masque-params');
    masqueApplied = params;
  }

  Map<String, String>? awgApplied;
  String? awgError;

  @override
  Future<void> warpAwg(Map<String, String> params) async {
    calls.add('awg ${params.length}');
    if (awgError != null) throw ApiException(400, awgError!);
    awgApplied = params;
    state = WarpStateDto(enabled: true, ownAwg: params, current: state.current, hasMasque: state.hasMasque, hasWireGuard: state.hasWireGuard);
  }

  @override
  Future<List<SourceDto>> sources() async => const [];

  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

Finder _seg(String t) => find.descendant(of: find.byKey(const Key('warp-transport')), matching: find.text(t));

Future<void> _pump(WidgetTester tester, AppModel m) async {
  await tester.pumpWidget(MaterialApp(home: WarpPage(model: m)));
  await tester.pumpAndSettle();
}

/// Открывает подстраницу по ключу nav-строки главного экрана.
Future<void> _open(WidgetTester tester, String key) async {
  final f = find.byKey(Key(key));
  if (f.evaluate().isEmpty) await tester.dragUntilVisible(f, find.byType(ListView), const Offset(0, -200));
  await tester.ensureVisible(f);
  await tester.pumpAndSettle();
  await tester.tap(f);
  await tester.pumpAndSettle();
}

Future<void> _back(WidgetTester tester) async {
  await tester.pageBack();
  await tester.pumpAndSettle();
}

void main() {

  group('AmneziaWG: ручные параметры', () {
    Future<AppModel> openAwg(WidgetTester tester, _WarpApi api) async {
      await tester.binding.setSurfaceSize(const Size(420, 1400));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      await _pump(tester, m);
      await _open(tester, 'warp-nav-manual');
      await tester.tap(find.descendant(of: find.byKey(const Key('warp-manual-tab')), matching: find.text('AmneziaWG')));
      await tester.pumpAndSettle();
      return m;
    }

    Future<void> type(WidgetTester tester, String key, String text) async {
      final f = find.byKey(Key('warp-awg-$key'));
      await tester.ensureVisible(f);
      await tester.enterText(f, text);
      await tester.pumpAndSettle();
    }

    bool applyEnabled(WidgetTester tester) => tester.widget<FilledButton>(find.byKey(const Key('warp-awg-apply'))).onPressed != null;

    test('проверка значений по границам ядра', () {
      expect(warpAwgError('jc', ''), isNull);
      expect(warpAwgError('jc', '256'), isNull);
      expect(warpAwgError('jc', '257'), isNotNull);
      expect(warpAwgError('jmin', '4096'), isNull);
      expect(warpAwgError('s3', '4097'), isNotNull);
      expect(warpAwgError('s1', 'ab'), isNotNull);
      expect(warpAwgError('s1', '-1'), isNotNull);
      expect(warpAwgError('s1', '99999999999999999999'), isNotNull);
      expect(warpAwgError('h1', '4294967295'), isNull);
      expect(warpAwgError('h1', '4294967296'), isNotNull);
      expect(warpAwgError('h2', '100-200'), isNull);
      expect(warpAwgError('h2', '200-100'), isNotNull);
      expect(warpAwgError('h2', '1-2-3'), isNotNull);
      expect(warpAwgError('h3', 'x-2'), isNotNull);
      expect(warpAwgError('i1', '<b 0xaa><r 8>'), isNull);
      expect(warpAwgError('i1', 'x' * 4097), isNotNull);
    });

    testWidgets('вкладка: подсказка, подстановка из состояния, пакеты свёрнуты без I1–I5', (tester) async {
      final api = _WarpApi()..state = const WarpStateDto(enabled: true, ownAwg: {'jc': '4', 'h2': '100-200'});
      final m = await openAwg(tester, api);
      expect(find.textContaining('Пусто = встроенная маскировка'), findsOneWidget);
      expect(find.textContaining('заменяют её целиком'), findsOneWidget);
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-jc'))).controller!.text, '4');
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-h2'))).controller!.text, '100-200');
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-s1'))).controller!.text, '');
      expect(find.byKey(const Key('warp-awg-i1')), findsNothing); // блок свёрнут
      await tester.tap(find.text('Пакеты I1–I5'));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('warp-awg-i1')), findsOneWidget);
      expect(find.byKey(const Key('warp-awg-i5')), findsOneWidget);
      // новое состояние из ядра (например, загрузили .conf) подтягивается в поля
      api.state = const WarpStateDto(enabled: true, ownAwg: {'jc': '9', 'i1': '<b 0x01>'});
      await m.loadWarp();
      await tester.pumpAndSettle();
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-jc'))).controller!.text, '9');
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-i1'))).controller!.text, '<b 0x01>');
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-h2'))).controller!.text, '');
      m.dispose();
    });

    testWidgets('валидация: ошибка под полем, «Применить» заблокирована', (tester) async {
      final api = _WarpApi();
      final m = await openAwg(tester, api);
      expect(applyEnabled(tester), isTrue);
      await type(tester, 'jc', '300');
      expect(find.text('Целое от 0 до 256'), findsOneWidget);
      expect(applyEnabled(tester), isFalse);
      await type(tester, 'jc', '30');
      expect(find.text('Целое от 0 до 256'), findsNothing);
      expect(applyEnabled(tester), isTrue);
      await type(tester, 'h1', '9-3');
      expect(find.textContaining('Диапазон наоборот'), findsOneWidget);
      expect(applyEnabled(tester), isFalse);
      await type(tester, 'h1', '');
      expect(applyEnabled(tester), isTrue);
      m.dispose();
    });

    testWidgets('применить отправляет только непустые поля, сбросить очищает', (tester) async {
      final api = _WarpApi();
      final m = await openAwg(tester, api);
      await type(tester, 'jc', ' 4 ');
      await type(tester, 'jmin', '40');
      await type(tester, 'h2', '100-200');
      await tester.tap(find.text('Пакеты I1–I5'));
      await tester.pumpAndSettle();
      await type(tester, 'i1', '<b 0xaa><r 8>');
      await tester.tap(find.byKey(const Key('warp-awg-apply')));
      await tester.pumpAndSettle();
      expect(api.awgApplied, {'jc': '4', 'jmin': '40', 'h2': '100-200', 'i1': '<b 0xaa><r 8>'});
      expect(m.toast, contains('AmneziaWG применены'));
      // сброс
      await tester.ensureVisible(find.byKey(const Key('warp-awg-reset')));
      await tester.tap(find.byKey(const Key('warp-awg-reset')));
      await tester.pumpAndSettle();
      expect(api.awgApplied, isEmpty);
      expect(m.toast, 'Встроенная маскировка возвращена');
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-jc'))).controller!.text, '');
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-i1'))).controller!.text, '');
      m.dispose();
    });

    testWidgets('ошибка ядра показывается, поля не теряются', (tester) async {
      final api = _WarpApi()..awgError = 'параметры AmneziaWG: Jc: нужно целое от 0 до 256';
      final m = await openAwg(tester, api);
      await type(tester, 'jc', '5');
      await tester.tap(find.byKey(const Key('warp-awg-apply')));
      await tester.pumpAndSettle();
      expect(m.warpError ?? m.toast, isNot(contains('применены')));
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-jc'))).controller!.text, '5');
      m.dispose();
    });

    testWidgets('предупреждение про I1–I5: есть параметры без приманок — показано, с I1 или без параметров — нет', (tester) async {
      final api = _WarpApi();
      final m = await openAwg(tester, api);
      const warn = Key('warp-awg-no-i-warning');
      expect(find.byKey(warn), findsNothing, reason: 'параметров нет: встроенная маскировка');
      await type(tester, 'jc', '4');
      expect(find.byKey(warn), findsOneWidget);
      expect(find.textContaining('только первый запрос'), findsOneWidget);
      expect(find.textContaining('цепочке через WARP'), findsOneWidget);
      await tester.tap(find.text('Пакеты I1–I5'));
      await tester.pumpAndSettle();
      await type(tester, 'i1', '<b 0xaa>');
      expect(find.byKey(warn), findsNothing);
      await type(tester, 'i1', '');
      expect(find.byKey(warn), findsOneWidget);
      await type(tester, 'jc', '');
      expect(find.byKey(warn), findsNothing);
      m.dispose();
    });

    test('awgMissingDecoys: только при заданных параметрах и пустых I1–I5', () {
      expect(awgMissingDecoys(const {}), isFalse);
      expect(awgMissingDecoys(const {'jc': '4'}), isTrue);
      expect(awgMissingDecoys(const {'jc': '4', 'i3': 'x'}), isFalse);
      expect(awgMissingDecoys(const {'i5': 'x'}), isFalse);
    });

    testWidgets('вкладка WireGuard: значения автопрофиля — подсказкой «подобрано автоматически», в поля не подставляются', (tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 1400));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final api = _WarpApi()..state = const WarpStateDto(enabled: true, current: WarpProfileDto(endpoint: '162.159.195.1', port: 2408, mask: 'quic', mtu: 1280));
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      await _pump(tester, m);
      await _open(tester, 'warp-nav-manual');
      await tester.tap(find.descendant(of: find.byKey(const Key('warp-manual-tab')), matching: find.text('WireGuard')));
      await tester.pumpAndSettle();
      final ep = tester.widget<TextField>(find.widgetWithText(TextField, 'Адрес'));
      expect(ep.controller!.text, '', reason: 'ручного значения нет — поле пустое');
      expect(ep.decoration!.hintText, '162.159.195.1');
      expect(_autoHints(), findsNWidgets(3), reason: 'адрес, порт, MTU');
      expect(find.text('подобрано автоматически: quic'), findsOneWidget);
      // вручную введённое значение пометку снимает
      await tester.enterText(find.widgetWithText(TextField, 'Адрес'), '1.2.3.4');
      await tester.pumpAndSettle();
      expect(_autoHints(), findsNWidgets(2));
      m.dispose();
    });

    testWidgets('вкладка WireGuard: автопрофиль в manual (auto_profile) — пометка, в поля не подставляется, «Применить» его не затирает', (tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 1400));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final api = _WarpApi()
        ..state = const WarpStateDto(
            enabled: true,
            autoProfile: true,
            manual: {'warp.endpoint': '162.159.195.1', 'warp.port': '2408', 'warp.mtu': '1280', 'warp.mask': 'quic'},
            current: WarpProfileDto(endpoint: '162.159.195.1', port: 2408, mask: 'quic', mtu: 1280));
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      await _pump(tester, m);
      await _open(tester, 'warp-nav-manual');
      await tester.tap(find.descendant(of: find.byKey(const Key('warp-manual-tab')), matching: find.text('WireGuard')));
      await tester.pumpAndSettle();
      expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Адрес')).controller!.text, '');
      expect(_autoHints(), findsNWidgets(3));
      expect(find.text('подобрано автоматически: quic'), findsOneWidget);
      // свой ввод пометку снимает
      await tester.enterText(find.widgetWithText(TextField, 'Адрес'), '1.2.3.4');
      await tester.pumpAndSettle();
      expect(_autoHints(), findsNWidgets(2));
      m.dispose();
    });

    testWidgets('вкладка WireGuard: без auto_profile значения из manual — ручные, без пометки', (tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 1400));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final api = _WarpApi()
        ..state = const WarpStateDto(
            enabled: true,
            manual: {'warp.endpoint': '162.159.195.1', 'warp.port': '2408', 'warp.mask': 'quic'},
            current: WarpProfileDto(endpoint: '162.159.195.1', port: 2408, mask: 'quic', mtu: 1280));
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      await _pump(tester, m);
      await _open(tester, 'warp-nav-manual');
      await tester.tap(find.descendant(of: find.byKey(const Key('warp-manual-tab')), matching: find.text('WireGuard')));
      await tester.pumpAndSettle();
      expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Адрес')).controller!.text, '162.159.195.1');
      expect(find.text('подобрано автоматически: quic'), findsNothing);
      m.dispose();
    });

    testWidgets('вкладка WireGuard: ручные значения показываются как есть, без пометки', (tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 1400));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final api = _WarpApi()
        ..state = const WarpStateDto(
            enabled: true,
            manual: {'warp.endpoint': '1.1.1.1', 'warp.port': '987', 'warp.mtu': '1300', 'warp.mask': 'dns'},
            current: WarpProfileDto(endpoint: '1.1.1.1', port: 987, mask: 'dns', mtu: 1300));
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      await _pump(tester, m);
      await _open(tester, 'warp-nav-manual');
      await tester.tap(find.descendant(of: find.byKey(const Key('warp-manual-tab')), matching: find.text('WireGuard')));
      await tester.pumpAndSettle();
      expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Адрес')).controller!.text, '1.1.1.1');
      expect(find.textContaining('подобрано автоматически'), findsNothing);
      m.dispose();
    });

    testWidgets('вкладка недоступна без WireGuard', (tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 1400));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final api = _WarpApi()..state = const WarpStateDto(enabled: true, hasWireGuard: false, hasMasque: true, transport: 'masque', masque: WarpMasqueInfoDto(registered: true, host: 'h', port: 443));
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      await _pump(tester, m);
      await _open(tester, 'warp-nav-manual');
      final seg = tester.widget<SegmentedButton<String>>(find.byKey(const Key('warp-manual-tab')));
      expect(seg.segments.firstWhere((x) => x.value == 'awg').enabled, isFalse);
      m.dispose();
    });

    testWidgets('главный экран: «Изменить» в строке своего профиля открывает вкладку AmneziaWG', (tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 1400));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final api2 = _WarpApi()..state = const WarpStateDto(enabled: true, ownAwg: {'jc': '4', 's1': '0'}, current: WarpProfileDto(endpoint: '162.159.192.1', port: 4500, mask: 'quic'));
      final m2 = AppModel(api2, pollEvery: const Duration(hours: 1));
      await _pump(tester, m2);
      expect(find.text('свой профиль (Jc 4, S1 0)'), findsOneWidget);
      await tester.tap(find.byKey(const Key('warp-own-awg-edit')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('warp-awg-apply')), findsOneWidget);
      expect(tester.widget<TextField>(find.byKey(const Key('warp-awg-jc'))).controller!.text, '4');
      m2.dispose();
    });
  });

  test('данные: состояние WARP и итог подбора читаются из JSON', () {
    final s = WarpStateDto.fromJson({
      'enabled': true,
      'auto': false,
      'current': {'endpoint': '1.2.3.4', 'port': 987, 'mask': 'none'},
      'remembered': {'endpoint': '5.6.7.8', 'port': 2408, 'mask': 'quic', 'mtu': 1380},
      'manual': {'warp.port': '987'},
    });
    expect(s.enabled && !s.auto, isTrue);
    expect('${s.current}', '1.2.3.4:987 · без маскировки');
    expect(s.remembered!.mtu, 1380);
    expect(s.manual['warp.port'], '987');
    final r = WarpScanResultDto.fromJson({'profile': {'endpoint': 'h', 'port': 1, 'mask': 'quic'}, 'ok': true, 'latency_ms': 400});
    expect(r.ok && r.latencyMs == 400, isTrue);
  });

  test('данные: блок MASQUE состояния читается из JSON, проба и подбор тоже', () {
    final s = WarpStateDto.fromJson({
      'enabled': true,
      'transport': 'masque',
      'has_masque': true,
      'has_wireguard': false,
      'manual': {'warp.masque_vhttp': 'h2'},
      'masque': {
        'registered': true,
        'host': '162.159.198.2',
        'port': 443,
        'vhttp': 'auto',
        'last_probe': {'result': {'ok': true, 'latency_ms': 459}, 'vhttp': 'h3', 'sni': 'x.example', 'host': '162.159.198.2', 'port': 443, 'at': '2026-11-30T12:34:00Z'},
        'last_pick': {
          'candidates': [
            {'host': '1.1.1.1', 'vhttp': 'h3', 'ok': true, 'latency_ms': 100},
            {'host': '1.1.1.2', 'vhttp': 'h2', 'class': 'timeout'}
          ],
          'h3_ok': true,
          'h2_ok': false,
          'applied': true,
          'settings': {'warp.masque_vhttp': 'auto'},
        },
      },
    });
    expect(s.isMasque && s.hasMasque && !s.hasWireGuard, isTrue);
    expect(s.masque.lastProbe!.ok && s.masque.lastProbe!.latencyMs == 459 && s.masque.lastProbe!.vhttp == 'h3', isTrue);
    expect(s.masque.lastPick!.best!.host, '1.1.1.1');
    expect(s.masque.lastPick!.workingCount, 1);
    expect(s.masque.lastPick!.settings['warp.masque_vhttp'], 'auto');
    // ответ ядра без блока masque (старое ядро): значения по умолчанию, WireGuard считается доступным
    final old = WarpStateDto.fromJson({'enabled': true});
    expect(old.transport == 'wireguard' && !old.hasMasque && old.hasWireGuard && !old.masque.registered, isTrue);
    // плоский ответ POST /masque/probe
    final p = WarpMasqueProbeDto.fromJson({'ok': false, 'class': 'timeout', 'latency_ms': 0, 'vhttp': 'auto', 'host': 'h', 'port': 443});
    expect(!p.ok && p.cls == 'timeout' && p.host == 'h', isTrue);
  });

  test('режим MASQUE: при auto «фактический» выводится из подбора, при ручном h3/h2 берётся из настройки', () {
    const auto = WarpMasqueInfoDto();
    expect(masqueModeLabel(const WarpMasqueInfoDto(registered: true, active: 'h2'), null), contains('auto → h2 (туннель сейчас на h2)'));
    expect(masqueModeLabel(auto, null), contains('auto: h3, при неудаче h2'));
    expect(masqueModeLabel(auto, const WarpMasquePickDto(h3Ok: true, h2Ok: true)), 'auto → h3 (по подбору h3 проходит)');
    expect(masqueModeLabel(auto, const WarpMasquePickDto(h2Ok: true)), contains('auto → h2'));
    expect(masqueModeLabel(auto, const WarpMasquePickDto()), contains('ни h3, ни h2'));
    expect(masqueModeLabel(const WarpMasqueInfoDto(vhttp: 'h2'), const WarpMasquePickDto(h3Ok: true)), 'h2 (задан вручную)');
  });

  testWidgets('главный экран: без MASQUE-устройства сегмент MASQUE и подбор MASQUE недоступны, регистрация на странице «Аккаунт» включает MASQUE', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    expect(find.textContaining('сначала зарегистрируйте устройство'), findsOneWidget);
    await tester.tap(_seg('MASQUE')); // сегмент выключен: тап ничего не делает
    await tester.pumpAndSettle();
    expect(api.calls.where((c) => c.startsWith('put ')), isEmpty);
    await _open(tester, 'warp-nav-account');
    expect(find.text('Зарегистрировать MASQUE-устройство'), findsOneWidget);
    await tester.tap(find.byKey(const Key('warp-masque-register')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('warp-reg-go')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('masque-register replace=false'));
    expect(find.text('Перерегистрировать MASQUE-устройство'), findsOneWidget);
    await _back(tester);
    expect(m.warpState!.hasMasque, isTrue);
    expect(find.textContaining('сначала зарегистрируйте устройство'), findsNothing);
    m.dispose();
  });

  testWidgets('главный экран: герой показывает состояние, чипы режима и задержку; коротко, без разделов и без строки про цепочку', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 1000));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    expect(tester.widget<Text>(find.byKey(const Key('warp-status-line'))).data, 'Работает');
    expect(find.text('WireGuard'), findsWidgets);
    expect(find.text('AmneziaWG'), findsWidgets);
    expect(tester.widget<ChoiceChip>(find.byKey(const Key('warp-mask-quic'))).selected, isTrue);
    expect(find.textContaining('рукопожатие под выбранный протокол'), findsOneWidget);
    expect(find.textContaining('Цепочка WARP'), findsNothing);
    // всё нужное видно без прокрутки: кнопки, переключатель, три nav-строки
    for (final k in ['warp-check', 'warp-autopick', 'warp-auto', 'warp-load-profile', 'warp-nav-manual', 'warp-nav-account', 'warp-nav-other']) {
      expect(find.byKey(Key(k)).hitTestable(), findsOneWidget, reason: k);
    }
    expect(find.text('Ручные параметры'), findsOneWidget);
    expect(find.text('Аккаунт'), findsOneWidget);
    expect(find.text('Для другого устройства'), findsOneWidget);
    // подбор WireGuard: чип задержки лучшего варианта, короткий список
    await tester.tap(find.byKey(const Key('warp-autopick')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('scan'));
    expect(find.textContaining('рабочих: 2'), findsOneWidget);
    expect(find.textContaining('Применено: 188.114.97.9:987'), findsOneWidget);
    expect(find.textContaining('Применено: 188.114.97.9:987 · quic · 406 мс'), findsOneWidget);
    expect(find.textContaining('Перебирает адреса и маскировки, лучший применяет сам'), findsOneWidget);
    expect(find.text('395 мс'), findsOneWidget);
    expect(find.text('406 мс'), findsWidgets); // строка списка и чип героя (действующий профиль совпал с лучшим)
    m.dispose();
  });

  testWidgets('главный экран: статус не настроен / не отвечает', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()..state = const WarpStateDto();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    expect(find.text('Не настроен'), findsOneWidget);
    expect(tester.widget<FilledButton>(find.byKey(const Key('warp-check'))).onPressed, isNull);
    expect(tester.widget<FilledButton>(find.byKey(const Key('warp-autopick'))).onPressed, isNull);
    api.state = const WarpStateDto(enabled: true, down: true);
    await m.loadWarp();
    await tester.pumpAndSettle();
    expect(find.text('Не отвечает'), findsOneWidget);
    m.dispose();
  });

  testWidgets('главный экран: проверка WireGuard показывает итог в карточке и тостом в модели, при сбое «не отвечает (класс)»', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 1000));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    expect(find.byKey(const Key('warp-check-result')), findsNothing);
    await tester.tap(find.byKey(const Key('warp-check')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('probe'));
    expect(api.calls, isNot(contains('masque-probe')));
    expect(find.textContaining('Проверка:'), findsNothing, reason: 'строки «Проверка…» нет: состояние и задержка уже в шапке');
    expect(find.text('Работает'), findsOneWidget);
    expect(find.text('411 мс'), findsOneWidget); // чип задержки
    expect(m.toast, 'WARP работает: 411 мс');
    api.probeOk = false;
    await tester.tap(find.byKey(const Key('warp-check')));
    await tester.pumpAndSettle();
    expect(find.text('Не отвечает'), findsOneWidget, reason: 'шапка меняется по итогу проверки');
    expect(find.textContaining('Причина: timeout'), findsOneWidget);
    expect(m.toast, contains('WARP не отвечает: timeout'));
    m.dispose();
  });

  testWidgets('герой: три режима WireGuard | AmneziaWG | MASQUE пишут warp.mask и warp.transport, маскировка выбирается чипами', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 1000));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()
      ..state = const WarpStateDto(enabled: true, hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: 'h', port: 443), current: WarpProfileDto(endpoint: '162.159.192.1', port: 2408, mask: 'quic'));
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    SegmentedButton<String> seg() => tester.widget<SegmentedButton<String>>(find.byKey(const Key('warp-transport')));
    expect(seg().selected, {'awg'});
    expect(seg().segments.map((e) => e.value), ['wireguard', 'awg', 'masque']);
    // маскировка: dns
    await tester.tap(find.byKey(const Key('warp-mask-dns')));
    await tester.pumpAndSettle();
    expect(api.applied, {'warp.mask': 'dns'});
    expect(tester.widget<ChoiceChip>(find.byKey(const Key('warp-mask-dns'))).selected, isTrue);
    // WireGuard = маска none, чипов маскировки нет
    await tester.tap(_seg('WireGuard'));
    await tester.pumpAndSettle();
    expect(api.applied, {'warp.mask': 'none'});
    expect(seg().selected, {'wireguard'});
    expect(find.byKey(const Key('warp-mask-quic')), findsNothing);
    // обратно в AmneziaWG: маска по умолчанию quic
    await tester.tap(_seg('AmneziaWG'));
    await tester.pumpAndSettle();
    expect(api.applied, {'warp.mask': 'quic'});
    expect(seg().selected, {'awg'});
    // MASQUE: транспорт, потом из MASQUE в WireGuard: транспорт wireguard и маска none
    api.state = const WarpStateDto(enabled: true, hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: 'h', port: 443), current: WarpProfileDto(endpoint: '162.159.192.1', port: 2408, mask: 'quic'));
    await m.loadWarp();
    await tester.pumpAndSettle();
    await tester.tap(_seg('MASQUE'));
    await tester.pumpAndSettle();
    expect(api.settingsPut['warp.transport'], 'masque');
    expect(seg().selected, {'masque'});
    expect(find.byKey(const Key('warp-mask-quic')), findsNothing);
    api.applied = null;
    await tester.tap(_seg('WireGuard'));
    await tester.pumpAndSettle();
    expect(api.settingsPut['warp.transport'], 'wireguard');
    expect(api.applied, {'warp.mask': 'none'});
    m.dispose();
  });

  testWidgets('герой: кнопка «Загрузить свой профиль .conf» ведёт на страницу «Аккаунт»', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 1000));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final m = AppModel(_WarpApi(), pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await tester.tap(find.byKey(const Key('warp-load-profile')));
    await tester.pumpAndSettle();
    expect(find.text('Аккаунт WARP'), findsOneWidget);
    expect(find.text('Загрузить аккаунт'), findsOneWidget);
    m.dispose();
  });

  testWidgets('подбор применяет лучший вариант: ручные параметры подтягивают значения при открытой и при новой странице', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-manual');
    expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Адрес')).controller!.text, '');
    // подбор, пока страница параметров открыта (ядро кладёт лучший профиль в ручные параметры)
    api.scanApplies = true;
    unawaited(m.scanWarp());
    await tester.pumpAndSettle();
    expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Адрес')).controller!.text, '188.114.97.9');
    expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Порт')).controller!.text, '987');
    m.dispose();
  });

  testWidgets('главный экран: «Подбирать сам» пишет настройку; при MASQUE он выключен', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await tester.tap(find.byKey(const Key('warp-auto')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('put warp.auto=0'));
    api.state = const WarpStateDto(enabled: true, transport: 'masque', hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: 'h', port: 443));
    await m.loadWarp();
    await tester.pumpAndSettle();
    expect(tester.widget<SwitchListTile>(find.byKey(const Key('warp-auto'))).onChanged, isNull);
    m.dispose();
  });

  testWidgets('главный экран: свой профиль AmneziaWG виден в чипе и на странице «Аккаунт», без него строки нет', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()
      ..state = const WarpStateDto(enabled: true, ownAwg: {'jc': '4', 's1': '0', 'i1': '<b 0x01>'}, current: WarpProfileDto(endpoint: '162.159.192.1', port: 4500, mask: 'quic'));
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    expect(find.text('свой профиль (Jc 4, S1 0, I1)'), findsOneWidget);
    expect(find.byKey(const Key('warp-mask-quic')), findsNothing);
    await _open(tester, 'warp-nav-account');
    expect(find.text('Свой профиль AmneziaWG (Jc 4, S1 0, I1)'), findsOneWidget);
    expect(find.textContaining('Параметры из вашего профиля заменяют маскировку'), findsOneWidget);
    await _back(tester);
    m.dispose();
  });

  testWidgets('страница «Аккаунт»: без своего профиля AmneziaWG блока нет', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final m = AppModel(_WarpApi(), pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-account');
    expect(find.byKey(const Key('warp-own-awg')), findsNothing);
    expect(find.text('Перегенерировать аккаунт'), findsOneWidget);
    m.dispose();
  });

  testWidgets('MASQUE: переключатель транспорта, проверка, подбор, итог и чипы режима', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()
      ..state = const WarpStateDto(enabled: true, hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: '162.159.198.2', port: 443), current: WarpProfileDto(endpoint: '162.159.192.1', port: 2408, mask: 'quic'));
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await tester.tap(_seg('MASQUE'));
    await tester.pumpAndSettle();
    expect(api.settingsPut['warp.transport'], 'masque');
    expect(find.text('авто h3/h2'), findsOneWidget);
    expect(find.byKey(const Key('warp-mask-quic')), findsNothing);
    // проверка: итог в чипе задержки
    await tester.tap(find.byKey(const Key('warp-check')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('masque-probe'));
    expect(find.text('459 мс'), findsOneWidget);
    // подбор MASQUE: итог и лучший вариант
    await tester.tap(find.byKey(const Key('warp-autopick')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('masque-pick'));
    expect(api.calls, isNot(contains('scan')));
    expect(find.textContaining('Подбор: h3 нет, h2 работает; рабочих 1 из 2'), findsOneWidget);
    expect(find.textContaining('Применено: h2 · 162.159.198.1 · zt-masque.cloudflareclient.com · 210 мс'), findsOneWidget);
    expect(find.text('210 мс'), findsOneWidget);
    // обратно на WireGuard
    await tester.tap(_seg('WireGuard'));
    await tester.pumpAndSettle();
    expect(api.settingsPut['warp.transport'], 'wireguard');
    // подбор WireGuard вызывает scan, а не masque-pick
    await tester.tap(find.byKey(const Key('warp-autopick')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('scan'));
    m.dispose();
  });

  testWidgets('MASQUE: проба без ответа показывается в герое', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()
      ..probeOk = false
      ..state = const WarpStateDto(enabled: true, transport: 'masque', hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: '162.159.198.2', port: 443));
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await tester.tap(find.byKey(const Key('warp-check')));
    await tester.pumpAndSettle();
    expect(find.text('Не отвечает'), findsOneWidget, reason: 'шапка меняется по итогу проверки');
    expect(find.textContaining('Причина: timeout'), findsOneWidget);
    m.dispose();
  });

  testWidgets('ручные параметры: вкладка WireGuard уходит одной записью, при MASQUE «Применить» выключен', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-manual');
    await tester.enterText(find.widgetWithText(TextField, 'Адрес'), '188.114.96.74');
    await tester.enterText(find.widgetWithText(TextField, 'Порт'), '2408');
    await tester.tap(find.byKey(const Key('warp-apply')));
    await tester.pumpAndSettle();
    expect(api.applied!['warp.endpoint'], '188.114.96.74');
    expect(api.applied!['warp.port'], '2408');
    expect(api.applied!['warp.mtu'], '');
    await tester.tap(find.byKey(const Key('warp-reset')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('reset'));
    // MASQUE-вкладки нет без устройства
    expect(tester.widget<SegmentedButton<String>>(find.byKey(const Key('warp-manual-tab'))).segments.last.enabled, isFalse);
    api.state = const WarpStateDto(enabled: true, transport: 'masque', hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: 'h', port: 443));
    await m.loadWarp();
    await tester.pumpAndSettle();
    expect(tester.widget<FilledButton>(find.byKey(const Key('warp-apply'))).onPressed, isNull);
    m.dispose();
  });

  testWidgets('ручные параметры: вкладка MASQUE уходит одной записью, пустое значение = умолчание', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()
      ..state = const WarpStateDto(enabled: true, hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: '162.159.198.2', port: 443), current: WarpProfileDto(endpoint: '162.159.192.1', port: 2408, mask: 'quic'));
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-manual');
    await tester.tap(find.descendant(of: find.byKey(const Key('warp-manual-tab')), matching: find.text('MASQUE')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('warp-masque-mode')), findsOneWidget);
    expect(find.textContaining('auto: h3, при неудаче h2'), findsWidgets);
    await tester.enterText(find.widgetWithText(TextField, 'SNI MASQUE'), ' zt-masque.cloudflareclient.com ');
    await tester.enterText(find.widgetWithText(TextField, 'Порт MASQUE'), '8443');
    await tester.tap(find.byKey(const Key('warp-masque-apply')));
    await tester.pumpAndSettle();
    expect(api.masqueApplied, {'warp.masque_sni': 'zt-masque.cloudflareclient.com', 'warp.masque_vhttp': '', 'warp.masque_host': '', 'warp.masque_port': '8443'});
    await tester.tap(find.byKey(const Key('warp-masque-reset')));
    await tester.pumpAndSettle();
    expect(api.masqueApplied, {'warp.masque_sni': '', 'warp.masque_vhttp': '', 'warp.masque_host': '', 'warp.masque_port': ''});
    m.dispose();
  });

  testWidgets('ошибка регистрации MASQUE: карточка под героем и на странице «Аккаунт»; подбор без рабочих вариантов говорит об этом', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()
      ..regError = 'смена ключа на MASQUE: HTTP 403'
      ..pickOk = false
      ..state = const WarpStateDto(enabled: true, transport: 'masque', hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: '162.159.198.2', port: 443));
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await tester.tap(find.byKey(const Key('warp-autopick')));
    await tester.pumpAndSettle();
    expect(find.textContaining('Подбор: рабочих вариантов нет (из 1)'), findsOneWidget);
    await _open(tester, 'warp-nav-account');
    await tester.tap(find.byKey(const Key('warp-masque-register')));
    await tester.pumpAndSettle();
    expect(find.text('Заменить MASQUE-устройство?'), findsOneWidget); // уже зарегистрировано: замена с подтверждением
    await tester.tap(find.byKey(const Key('warp-reg-go')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('masque-register replace=true'));
    expect(m.warpError, contains('HTTP 403'));
    expect(find.byKey(const Key('warp-account-error')), findsOneWidget);
    await _back(tester);
    expect(find.byKey(const Key('warp-error')), findsOneWidget);
    m.dispose();
  });

  testWidgets('«Для другого устройства»: .conf показывает профили и предупреждение про ключ, «Копировать» кладёт .conf в буфер', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    String? copied;
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') copied = (call.arguments as Map)['text'] as String?;
      return null;
    });
    addTearDown(() => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-other');
    expect(find.text('Создать .conf для другого устройства'), findsOneWidget);
    expect(find.textContaining('Brod при этом ничего не переключает'), findsOneWidget);
    await tester.tap(find.byKey(const Key('warp-pick')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('pick'));
    expect(find.text('Профиль WARP для другого клиента'), findsOneWidget);
    expect(find.textContaining('Проверено вариантов: 40'), findsOneWidget);
    expect(find.textContaining('162.159.192.1:4500'), findsOneWidget);
    expect(find.textContaining('приватный ключ'), findsOneWidget);
    await tester.tap(find.byKey(const Key('warp-pick-copy')));
    await tester.pumpAndSettle();
    expect(copied, '[Interface]\nPrivateKey = fake\n');
    expect(find.text('Профиль WARP для другого клиента'), findsNothing);
    m.dispose();
  });

  testWidgets('«Для другого устройства»: при MASQUE кнопка .conf заблокирована', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()..state = const WarpStateDto(enabled: true, transport: 'masque', hasMasque: true, masque: WarpMasqueInfoDto(registered: true, host: 'h', port: 443));
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-other');
    expect(tester.widget<OutlinedButton>(find.byKey(const Key('warp-pick'))).onPressed, isNull);
    m.dispose();
  });

  test('данные: свои параметры AmneziaWG читаются из own_awg, строка без значений I1–I5, старое ядро поля не шлёт', () {
    final s = WarpStateDto.fromJson({
      'enabled': true,
      'own_awg': {'S1': '15', 'jc': '4', 'i1': '<b 0xdeadbeef>', 'jmax': '70', 'h1': '100-200'},
    });
    expect(s.ownAwg['jc'], '4');
    expect(s.ownAwg['s1'], '15'); // ключи приводятся к нижнему регистру
    expect(s.ownAwgLine, 'Jc 4, Jmax 70, S1 15, H1 100-200, I1');
    expect(WarpStateDto.fromJson({'enabled': true}).ownAwgLine, '');
  });

  testWidgets('длинная ошибка не перекрывает подпись «Перегенерировать аккаунт», итог остаётся на странице «Аккаунт»', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 800)); // телефон: сообщение занимает несколько строк
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi()..regError = 'Регистрация WARP не удалась. Напрямую: api.cloudflareclient.com: таймаут; api.cloudflareclient.com без SNI: TLS не отвечает. Через прокси: не задан. Через узел: нет активного узла.';
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-account');
    await tester.tap(find.text('Перегенерировать аккаунт'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('warp-reg-go')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('register'));
    expect(m.warpError, contains('Через узел: нет активного узла'));
    // то, что показывает оболочка (Shell): тост с этим же текстом
    final ctx = tester.element(find.byType(WarpAccountPage));
    showToast(ctx, m.warpError!, error: true);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    await tester.drag(find.byType(ListView), const Offset(0, -3000));
    await tester.pump();
    final toast = tester.getRect(find.byType(SnackBar));
    final sub = tester.getRect(find.textContaining('Новые ключи'));
    expect(sub.bottom, lessThanOrEqualTo(toast.top), reason: 'подпись пункта видна над сообщением');
    expect(find.byKey(const Key('warp-account-error')), findsOneWidget);
    expect(tester.getRect(find.byKey(const Key('warp-account-error'))).bottom, lessThanOrEqualTo(toast.top), reason: 'последний элемент страницы тоже виден над сообщением');
    m.dispose();
  });

  testWidgets('регистрация: прокси из диалога уходит демону', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-account');
    await tester.tap(find.text('Перегенерировать аккаунт'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byKey(const Key('warp-reg-proxy')), ' socks5://127.0.0.1:1080 ');
    await tester.tap(find.byKey(const Key('warp-reg-go')));
    await tester.pumpAndSettle();
    expect(api.lastProxy, 'socks5://127.0.0.1:1080');
    m.dispose();
  });

  testWidgets('загрузка аккаунта: вставка из буфера обмена и ручной ввод конфига .conf уходят демону текстом', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    const conf = '[Interface]\nPrivateKey = fake\nAddress = 172.16.0.2/32\n[Peer]\nPublicKey = fake\nEndpoint = e.example:2408\n';
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.getData') return <String, dynamic>{'text': conf};
      return null;
    });
    addTearDown(() => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));
    final api = _WarpApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _pump(tester, m);
    await _open(tester, 'warp-nav-account');
    await tester.tap(find.text('Загрузить аккаунт'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('warp-import-paste')));
    await tester.pumpAndSettle();
    expect(find.textContaining('PrivateKey = fake'), findsOneWidget);
    await tester.tap(find.byKey(const Key('warp-import-go')));
    await tester.pumpAndSettle();
    expect(api.calls, contains('import-text'));
    expect(api.lastText, conf.trim());
    m.dispose();
  });

}

/// Пометки «подобрано автоматически: значение» у адреса, порта и MTU (пометка маскировки с её значением считается отдельно).
Finder _autoHints() => find.byWidgetPredicate((w) => w is Text && (w.data ?? '').startsWith('подобрано автоматически: ') && !(w.data ?? '').endsWith(': quic'));
