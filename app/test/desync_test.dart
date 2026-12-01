import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/desync.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/rules_page.dart';

DesyncPickDto _pickResult() => DesyncPickDto.fromJson({
      'pick': {
        'domains': ['www.youtube.com', 'i.ytimg.com'],
        'baseline': {'name': 'none', 'ok': 0, 'total': 2, 'avg_ms': 0, 'domains': []},
        'results': [
          {'name': 'split-sni', 'title': 'Разрез ClientHello на имени сайта', 'ok': 2, 'total': 2, 'avg_ms': 310, 'rule': {'profile': 'auto', 'preset': 'split-sni'}},
          {
            'name': 'split-midsld',
            'title': 'Разрез в середине домена второго уровня',
            'ok': 1,
            'total': 2,
            'avg_ms': 500,
            'rule': {'profile': 'custom', 'split': ['midsld'], 'pause_min_ms': 20}
          },
          {'name': 'fake-ttl', 'title': 'Ложный ClientHello', 'ok': 0, 'total': 2, 'avg_ms': 0, 'rule': {'profile': 'auto', 'preset': 'fake-ttl'}},
        ],
        'best': {'name': 'split-sni', 'title': 'Разрез ClientHello на имени сайта', 'ok': 2, 'total': 2, 'avg_ms': 310, 'rule': {'profile': 'auto', 'preset': 'split-sni'}},
        'note': 'Подсказка',
      },
    });

/// Минимальный API для страницы правил: остальное не вызывается.
class _RulesApi implements DaemonApi {
  @override
  Future<RouteRulesDto> routeRules() async => RouteRulesDto([], ['geosite-youtube']);

  @override
  Future<List<RouteProfileDto>> routeProfiles() async => const [RouteProfileDto(id: 'main', name: 'Основной', rules: 0, active: true)];

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

void main() {
  desyncPlatformFoolingTests();
  group('DesyncSpec', () {
    test('круг: JSON → поля → JSON, неизвестные поля сохраняются', () {
      final j = {'profile': 'custom', 'split': ['2', 'midsld+1'], 'disorder': true, 'fooling': 'ttl', 'fake_ttl': 4, 'fake_sni': 'www.google.com', 'pause_min_ms': 10, 'pause_max_ms': 30, 'future': 'x'};
      final s = DesyncSpec.fromJson(j);
      expect(s.split, '2, midsld+1');
      expect(s.validate(), isNull);
      expect(s.toJson(), j);
    });

    test('off: без поля остаётся без поля, с полем — {profile: off}', () {
      expect(DesyncSpec.fromJson(null).toJson(), isNull);
      expect(DesyncSpec().toJson(hadBefore: true), {'profile': 'off'});
      expect(DesyncSpec.fromJson({'profile': 'мусор'}).profile, 'off');
    });

    test('auto: пресет или без него; поля вручную не уходят', () {
      expect(DesyncSpec(profile: 'auto').toJson(), {'profile': 'auto'});
      expect(DesyncSpec(profile: 'auto', preset: 'split-sni', split: '3').toJson(), {'profile': 'auto', 'preset': 'split-sni'});
    });

    test('проверка custom повторяет ядро', () {
      expect(DesyncSpec(profile: 'custom').validate(), contains('Задайте'));
      expect(DesyncSpec(profile: 'custom', split: 'sni_mid, ???').validate(), contains('Точка разреза'));
      expect(DesyncSpec(profile: 'custom', split: '0').validate(), contains('Точка разреза'));
      expect(DesyncSpec(profile: 'custom', split: 'sni_mid', fakeTtl: '4').validate(), contains('TTL нужен'));
      expect(DesyncSpec(profile: 'custom', split: 'sni_mid', fakeSni: 'www.google.com').validate(), contains('Имя в ложном'));
      expect(DesyncSpec(profile: 'custom', fooling: 'ttl', fakeSni: 'не имя').validate(), contains('Имя в ложном'));
      expect(DesyncSpec(profile: 'custom', split: 'sni_mid', pauseMin: '50', pauseMax: '10').validate(), contains('Верхняя граница'));
      expect(DesyncSpec(profile: 'custom', split: 'sni_mid', pauseMin: '9999').validate(), contains('Пауза'));
      expect(DesyncSpec(profile: 'custom', split: 'sni_mid, midsld-1, ext_start+2', disorder: true, fakeTtl: '8').validate(), isNull);
      expect(DesyncSpec(profile: 'off', split: 'мусор').validate(), isNull, reason: 'выключенный профиль не проверяется');
    });

    test('ответ подбора разбирается, в том числе в обёртке API', () {
      final r = _pickResult();
      expect(r.results, hasLength(3));
      expect(r.best?.name, 'split-sni');
      expect(r.baseline?.ok, 0);
      expect(r.results[1].rule?['split'], ['midsld']);
      expect(desyncItemText(r.results[0]), '2 из 2, 310 мс');
      expect(desyncItemText(r.baseline!), '0 из 2');
      expect(DesyncPickDto.fromJson({'domains': ['a.example.com']}).domains, ['a.example.com']);
    });
  });

  Future<RouteRuleDto?> open(WidgetTester tester, RouteRuleDto initial, {Future<DesyncPickDto> Function(List<String>)? onPick}) async {
    RouteRuleDto? result;
    await tester.binding.setSurfaceSize(const Size(600, 1200));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(
          body: TextButton(
            onPressed: () async => result = await showDialog<RouteRuleDto>(context: context, builder: (_) => RuleDialog(initial: initial, sets: const [], onPickDesync: onPick)),
            child: const Text('open'),
          ),
        ),
      ),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    return Future.value(null).then((_) => result);
  }

  RouteRuleDto direct({Map<String, dynamic>? desync}) => RouteRuleDto(action: 'direct', match: RouteMatch(domainSuffix: ['youtube.com']), desync: desync);

  testWidgets('раздел desync есть только у «напрямую»', (tester) async {
    await open(tester, RouteRuleDto(match: RouteMatch(domainSuffix: ['a.org'])));
    expect(find.byKey(const Key('desync-tile')), findsNothing);
    await tester.tap(find.text('Напрямую'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('desync-tile')), findsOneWidget);
  });

  testWidgets('профиль auto с пресетом сохраняется в правило', (tester) async {
    RouteRuleDto? saved;
    await tester.binding.setSurfaceSize(const Size(600, 1200));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(body: TextButton(onPressed: () async => saved = await showDialog<RouteRuleDto>(context: context, builder: (_) => RuleDialog(initial: direct(), sets: const [])), child: const Text('open'))),
      ),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('desync-tile')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('desync-pick')), findsNothing, reason: 'без onPickDesync кнопки подбора нет');
    await tester.tap(find.text('Авто'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('desync-preset')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Первый кусок позже второго').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Готово'));
    await tester.pumpAndSettle();
    expect(saved?.desync, {'profile': 'auto', 'preset': 'disorder-midsld'});
  });

  testWidgets('custom: ошибка в точке разреза не даёт сохранить; без изменений поле desync остаётся как было', (tester) async {
    final keep = {'profile': 'custom', 'split': ['2', 'midsld'], 'disorder': true, 'fake_ttl': 4, 'future': 1};
    RouteRuleDto? saved;
    await tester.binding.setSurfaceSize(const Size(600, 1200));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(body: TextButton(onPressed: () async => saved = await showDialog<RouteRuleDto>(context: context, builder: (_) => RuleDialog(initial: direct(desync: keep), sets: const [])), child: const Text('open'))),
      ),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('desync-profile')), findsOneWidget, reason: 'раздел раскрыт, если профиль включён');
    await tester.enterText(find.widgetWithText(TextField, 'Точки разреза'), '2, ???');
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('desync-error')), findsOneWidget);
    await tester.tap(find.text('Готово'));
    await tester.pumpAndSettle();
    expect(saved, isNull);
    expect(find.textContaining('Точка разреза'), findsWidgets);
    await tester.enterText(find.widgetWithText(TextField, 'Точки разреза'), '2, midsld');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Готово'));
    await tester.pumpAndSettle();
    expect(saved?.desync, keep);
  });

  testWidgets('desync вместе с подменой SNI не сохраняется', (tester) async {
    RouteRuleDto? saved;
    await tester.binding.setSurfaceSize(const Size(600, 1200));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final r = direct(desync: {'profile': 'auto'});
    r.tlsSpoof = 'www.cloudflare.com';
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(body: TextButton(onPressed: () async => saved = await showDialog<RouteRuleDto>(context: context, builder: (_) => RuleDialog(initial: r, sets: const [])), child: const Text('open'))),
      ),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Готово'));
    await tester.pumpAndSettle();
    expect(saved, isNull);
    expect(find.textContaining('Выберите одно'), findsOneWidget);
  });

  testWidgets('подбор: результаты списком, «Применить» подставляет набор, ошибка показывается', (tester) async {
    RouteRuleDto? saved;
    var calls = 0;
    await tester.binding.setSurfaceSize(const Size(600, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    List<String>? gotDomains;
    Future<DesyncPickDto> pick(List<String> domains) async {
      gotDomains = domains;
      calls++;
      if (calls == 1) throw ApiException(409, 'подбор desync уже идёт');
      return _pickResult();
    }

    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(body: TextButton(onPressed: () async => saved = await showDialog<RouteRuleDto>(context: context, builder: (_) => RuleDialog(initial: direct(), sets: const [], onPickDesync: pick)), child: const Text('open'))),
      ),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('desync-tile')));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.byKey(const Key('desync-pick')));
    await tester.tap(find.byKey(const Key('desync-pick')));
    await tester.pumpAndSettle();
    expect(find.text('подбор desync уже идёт'), findsOneWidget);
    expect(gotDomains, ['youtube.com'], reason: 'подбор идёт по сайтам правила');
    await tester.tap(find.byKey(const Key('desync-pick')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('desync-results')), findsOneWidget);
    expect(find.textContaining('Без обхода: 0 из 2'), findsOneWidget);
    expect(find.textContaining('2 из 2, 310 мс · лучший'), findsOneWidget);
    expect(find.text('Применить'), findsNWidgets(2), reason: 'у набора без единого открывшегося домена кнопки нет');
    // второй набор — custom: поля подставляются
    await tester.tap(find.text('Применить').last);
    await tester.pumpAndSettle();
    expect(find.widgetWithText(TextField, 'midsld'), findsOneWidget);
    await tester.tap(find.text('Готово'));
    await tester.pumpAndSettle();
    expect(saved?.desync, {'profile': 'custom', 'split': ['midsld'], 'pause_min_ms': 20});
  });

  testWidgets('включение desync снимает подмену SNI и дробление TLS с пояснением', (tester) async {
    RouteRuleDto? saved;
    await tester.binding.setSurfaceSize(const Size(600, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final r = direct();
    r.tlsSpoof = 'www.cloudflare.com';
    r.tlsRecordFragment = true;
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(body: TextButton(onPressed: () async => saved = await showDialog<RouteRuleDto>(context: context, builder: (_) => RuleDialog(initial: r, sets: const [])), child: const Text('open'))),
      ),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('desync-tile')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Авто'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('desync-notice')), findsOneWidget);
    expect(find.textContaining('выключены'), findsOneWidget);
    await tester.tap(find.text('Готово'));
    await tester.pumpAndSettle();
    expect(saved?.desync, {'profile': 'auto'});
    expect(saved?.tlsSpoof, '');
    expect(saved?.tlsRecordFragment, false);
  });

  testWidgets('«Применить» результата подбора тоже снимает старый способ', (tester) async {
    RouteRuleDto? saved;
    await tester.binding.setSurfaceSize(const Size(600, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final r = direct();
    r.tlsFragment = true;
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(
            body: TextButton(onPressed: () async => saved = await showDialog<RouteRuleDto>(context: context, builder: (_) => RuleDialog(initial: r, sets: const [], onPickDesync: (_) async => _pickResult())), child: const Text('open'))),
      ),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('desync-tile')));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.byKey(const Key('desync-pick')));
    await tester.tap(find.byKey(const Key('desync-pick')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Применить').first);
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('desync-notice')), findsOneWidget);
    await tester.tap(find.text('Готово'));
    await tester.pumpAndSettle();
    expect(saved?.desync, {'profile': 'auto', 'preset': 'split-sni'});
    expect(saved?.tlsFragment, false);
  });

  testWidgets('шаблон «Обход DPI без VPN»: перед добавлением спрашивается способ, платформенный выбран заранее, отмена ничего не добавляет', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1600));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final m = AppModel(_RulesApi(), pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Шаблоны правил'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Обход DPI без VPN'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('dpi-method-desync')), findsOneWidget);
    expect(find.byKey(const Key('dpi-method-spoof')), findsOneWidget);
    expect(find.byKey(const Key('dpi-method-fragment')), findsOneWidget);
    expect(find.textContaining('по умолчанию'), findsOneWidget);
    // отмена: правил нет
    await tester.tap(find.text('Отмена'));
    await tester.pumpAndSettle();
    expect(m.rules, isEmpty);
    // выбор подмены SNI
    await tester.tap(find.text('Обход DPI без VPN'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('dpi-method-spoof')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Добавить'));
    await tester.pumpAndSettle();
    expect(m.rules, hasLength(2));
    expect(m.rules.first.action, 'block');
    expect(m.rules[1].tlsSpoof, 'www.cloudflare.com');
    expect(m.rules[1].desync, isNull);
  });

  testWidgets('шаблон: выбор desync даёт профиль auto без подмены SNI', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1600));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final m = AppModel(_RulesApi(), pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Шаблоны правил'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Обход DPI без VPN'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('dpi-method-desync')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Добавить'));
    await tester.pumpAndSettle();
    expect(m.rules[1].desync, {'profile': 'auto'});
    expect(m.rules[1].tlsSpoof, '');
    expect(m.rules[1].tlsRecordFragment, false);
  });
}

void desyncPlatformFoolingTests() {
  test('профиль auto сохраняет неизвестные поля более нового ядра', () {
    final spec = DesyncSpec.fromJson({'profile': 'auto', 'preset': 'split-sni', 'future_field': 7});
    expect(spec.toJson()?['future_field'], 7);
    expect(spec.toJson()?['profile'], 'auto');
  });

  test('ложные пакеты по платформам: Linux все, Android только ttl, Windows ни одного; выбранное значение остаётся', () {
    expect(desyncFoolingsFor('', linux: true).keys, desyncFoolings.keys);
    expect(desyncFoolingsFor('', linux: false, android: true).keys, ['', 'ttl']);
    expect(desyncFoolingsFor('', linux: false, android: false).keys, ['']);
    expect(desyncFoolingsFor('md5sig', linux: false, android: true).keys, ['', 'ttl', 'md5sig'], reason: 'уже выбранное значение не пропадает из списка');
  });
}
