import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/settings_page.dart';

class _Api implements DaemonApi {
  final puts = <String>[];
  final Map<String, String> initial;
  _Api(Map<String, String> initial) : initial = {...initial};

  @override
  Future<List<SourceDto>> sources() async => const [];

  @override
  Future<Map<String, String>> settings() async => initial;

  @override
  Future<void> putSetting(String key, String value) async {
    puts.add('$key=$value');
    initial[key] = value;
  }

  QuicTestDto? report;
  Object? testError;
  int tests = 0;
  final applied = <String>[];

  @override
  Future<QuicTestDto> quicTest() async {
    tests++;
    if (testError != null) throw testError!;
    return report!;
  }

  @override
  Future<void> quicApply(String variant) async {
    applied.add(variant);
    final parts = variant.split(':');
    initial['quic.opener'] = parts.first;
    initial['quic.opener_count'] = '0';
    initial['quic.opener_len'] = '0';
    initial['quic.opener_ttl'] = '0';
    for (final p in parts.skip(1)) {
      final k = {'c': 'quic.opener_count', 'l': 'quic.opener_len', 't': 'quic.opener_ttl'}[p[0]]!;
      initial[k] = p.substring(1);
    }
  }

  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

Future<(AppModel, _Api)> _pump(WidgetTester tester, Map<String, String> settings, {bool openSub = true}) async {
  await tester.binding.setSurfaceSize(const Size(420, 900));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  final api = _Api(settings);
  final m = AppModel(api, pollEvery: const Duration(hours: 1));
  await tester.pumpWidget(MaterialApp(home: Scaffold(body: SettingsPage(model: m))));
  await tester.pumpAndSettle();
  await tester.tap(find.text('Маршрутизация'));
  await tester.pumpAndSettle();
  if (openSub) {
    await tester.tap(find.text('QUIC Opener'));
    await tester.pumpAndSettle();
  }
  return (m, api);
}

void main() {
  test('quicOpener: по умолчанию и при незнакомом значении off', () {
    final m = AppModel(_Api({}), pollEvery: const Duration(hours: 1));
    expect(m.quicOpener, 'off');
    m.settings = {'quic.opener': 'мусор'};
    expect(m.quicOpener, 'off');
    m.settings = {'quic.opener': 'auto'};
    expect(m.quicOpener, 'auto');
    m.settings = {'quic.opener': 'on'};
    expect(m.quicOpener, 'on');
    m.dispose();
  });

  testWidgets('в списке «Маршрутизации» одна короткая строка с режимом, подробности на подстранице', (tester) async {
    final (m, _) = await _pump(tester, {'quic.opener': 'auto_v2', 'killswitch.enabled': '1'}, openSub: false);
    final row = find.text('QUIC Opener');
    await tester.scrollUntilVisible(row, 300, scrollable: find.byType(Scrollable).first);
    expect(find.textContaining('авто v2'), findsOneWidget);
    expect(find.textContaining('Нужен не всем'), findsNothing);
    expect(find.byType(SegmentedButton<String>), findsNothing);
    expect(find.byKey(const Key('quic-test-run')), findsNothing);
    await tester.tap(row);
    await tester.pumpAndSettle();
    expect(find.byType(QuicOpenerPage), findsOneWidget);
    expect(find.textContaining('Нужен не всем'), findsOneWidget);
    expect(find.byKey(const Key('quic-test-run')), findsOneWidget);
    m.dispose();
  });

  test('quicModeLabel: подписи режимов', () {
    expect(quicModeLabel('off'), 'выключен');
    expect(quicModeLabel('мусор'), 'выключен');
    expect(quicModeLabel('auto'), 'авто');
    expect(quicModeLabel('on'), 'включён');
    expect(quicModeLabel('on_v2'), 'включён v2');
  });

  testWidgets('настройка на подстранице: предупреждение, по умолчанию Выкл, выбор пишет quic.opener', (tester) async {
    final (m, api) = await _pump(tester, {'quic.opener': 'off', 'killswitch.enabled': '1'});
    expect(find.textContaining('Нужен не всем'), findsOneWidget);
    expect(find.text('Выключено: узлы работают как обычно.'), findsOneWidget);
    await tester.ensureVisible(find.text('Авто'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Авто'));
    await tester.pumpAndSettle();
    expect(api.puts, contains('quic.opener=auto'));
    expect(m.quicOpener, 'auto');
    await tester.tap(find.text('Вкл'));
    await tester.pumpAndSettle();
    expect(api.puts, contains('quic.opener=on'));
    m.dispose();
  });

  test('quicVariant собирается из настроек и совпадает с записью демона', () {
    final m = AppModel(_Api({}), pollEvery: const Duration(hours: 1));
    expect(m.quicVariant, 'off');
    m.settings = {'quic.opener': 'on_v2', 'quic.opener_count': '3', 'quic.opener_len': '600', 'quic.opener_ttl': '4'};
    expect(m.quicVariant, 'on_v2:c3:l600:t4');
    m.settings = {'quic.opener': 'on', 'quic.opener_count': '2', 'quic.opener_len': '600', 'quic.opener_ttl': '0'};
    expect(m.quicVariant, 'on:c2'); // длина у не-v2 режима не считается
    m.settings = {'quic.opener': 'off', 'quic.opener_count': '2'};
    expect(m.quicVariant, 'off');
    m.dispose();
  });

  QuicTestDto sample({String best = 'on_v2:c3'}) => QuicTestDto(nodeCount: 2, best: best, verdict: 'Без приманки QUIC не проходит; вариант $best проходит (2 из 2 попыток).', notes: const ['на узле abc вариант не сработал'], rows: const [
        QuicTestRowDto(variant: 'off', result: 'fails', tries: 4, ok: 0, nodes: 2, reason: 'timeout'),
        QuicTestRowDto(variant: 'on', result: 'fails', tries: 4, ok: 0, nodes: 2, reason: 'timeout'),
        QuicTestRowDto(variant: 'on_v2:c3', result: 'works', tries: 4, ok: 4, nodes: 2, nodesOk: 2, medianMs: 340),
        QuicTestRowDto(variant: 'on_v2:l600', result: 'partial', tries: 4, ok: 1, nodes: 2, nodesOk: 1, medianMs: 900),
      ]);

  testWidgets('замер: кнопка, таблица, «Применить лучший» пишет вариант и обновляет настройки', (tester) async {
    final (m, api) = await _pump(tester, {'quic.opener': 'off', 'killswitch.enabled': '1'});
    api.report = sample();
    final run = find.byKey(const Key('quic-test-run'));
    await tester.scrollUntilVisible(run, 300, scrollable: find.byType(Scrollable).first);
    expect(find.text('Проверить на моей сети'), findsOneWidget);
    expect(find.byKey(const Key('quic-test-apply')), findsNothing);
    await tester.ensureVisible(run);
    await tester.pumpAndSettle();
    await tester.tap(run);
    await tester.pumpAndSettle();
    expect(api.tests, 1);
    expect(find.byKey(const Key('quic-row-on_v2:c3')), findsOneWidget);
    expect(find.text('340 мс'), findsOneWidget);
    expect(find.text('4 из 4'), findsOneWidget);
    expect(find.text('не работает'), findsNWidgets(2));
    expect(find.text('нестабильно'), findsOneWidget);
    expect(find.textContaining('вариант on_v2:c3 проходит'), findsOneWidget);
    expect(find.textContaining('на узле abc'), findsOneWidget);
    final apply = find.byKey(const Key('quic-test-apply'));
    expect(find.text('Применить лучший: on_v2:c3'), findsOneWidget);
    await tester.ensureVisible(apply);
    await tester.pumpAndSettle();
    await tester.tap(apply);
    await tester.pumpAndSettle();
    expect(api.applied, ['on_v2:c3']);
    expect(m.quicOpener, 'on_v2');
    expect(m.quicVariant, 'on_v2:c3');
    expect(apply, findsNothing);
    expect(find.byKey(const Key('quic-test-applied')), findsOneWidget);
    m.dispose();
  });

  testWidgets('замер: off лучший и уже включено другое — кнопка «Выключить Opener»; ошибка показывается', (tester) async {
    final (m, api) = await _pump(tester, {'quic.opener': 'on', 'killswitch.enabled': '1'});
    api.report = sample(best: 'off');
    final run = find.byKey(const Key('quic-test-run'));
    await tester.scrollUntilVisible(run, 300, scrollable: find.byType(Scrollable).first);
    await tester.ensureVisible(run);
    await tester.pumpAndSettle();
    await tester.tap(run);
    await tester.pumpAndSettle();
    expect(find.text('Выключить Opener'), findsOneWidget);
    api.testError = ApiException(409, 'замер уже идёт');
    await tester.ensureVisible(run);
    await tester.pumpAndSettle();
    await tester.tap(run);
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('quic-test-error')), findsOneWidget);
    expect(find.text('замер уже идёт'), findsOneWidget);
    m.dispose();
  });

  testWidgets('замер: ничего не прошло — кнопки применения нет', (tester) async {
    final (m, api) = await _pump(tester, {'quic.opener': 'off', 'killswitch.enabled': '1'});
    api.report = const QuicTestDto(nodeCount: 1, verdict: 'Ни один вариант не прошёл.', rows: [QuicTestRowDto(variant: 'off', result: 'fails', tries: 2, nodes: 1, reason: 'timeout')]);
    final run = find.byKey(const Key('quic-test-run'));
    await tester.scrollUntilVisible(run, 300, scrollable: find.byType(Scrollable).first);
    await tester.ensureVisible(run);
    await tester.pumpAndSettle();
    await tester.tap(run);
    await tester.pumpAndSettle();
    expect(find.textContaining('Ни один вариант не прошёл'), findsOneWidget);
    expect(find.byKey(const Key('quic-test-apply')), findsNothing);
    m.dispose();
  });
}
