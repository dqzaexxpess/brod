import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/rules_page.dart';
import 'package:brod/src/tv_mode.dart';

/// Минимальный API для страницы правил: остальное не вызывается (noSuchMethod бросит, если вызовется).
class _RulesApi implements DaemonApi {
  final calls = <String>[];
  var profiles = const [RouteProfileDto(id: 'main', name: 'Основной', rules: 0, active: true)];

  var rules = <RouteRuleDto>[];

  @override
  Future<RouteRulesDto> routeRules() async => RouteRulesDto([for (final r in rules) r.copy()], ['geosite-youtube']);

  @override
  Future<List<RouteProfileDto>> routeProfiles() async => profiles;

  @override
  Future<RouteProfileDto> createRouteProfile(String name, {String from = ''}) async {
    calls.add('create $name from=$from');
    final p = RouteProfileDto(id: 'p1', name: name);
    profiles = [...profiles, p];
    return p;
  }

  @override
  Future<String?> activateRouteProfile(String id) async {
    calls.add('activate $id');
    profiles = [for (final p in profiles) RouteProfileDto(id: p.id, name: p.name, rules: p.rules, active: p.id == id)];
    return null;
  }

  String? testFail;

  @override
  Future<RuleTestDto> testRouteRule(String target) async {
    calls.add('test $target');
    if (testFail != null) throw ApiException(400, testFail!);
    return RuleTestDto(
        kind: 'domain', host: target, layer: 'user', ruleNo: 2, ruleTitle: 'Свои', action: 'proxy', exit: 'node', exitLabel: 'страна NL', ruleText: 'domain_suffix=[a.com]',
        depends: const [RuleTestDepDto(no: 1, title: 'Порт', needs: ['port'])]);
  }

  List<RouteRuleDto>? putted;

  @override
  Future<String?> putRouteRules(List<RouteRuleDto> r) async {
    calls.add('put ${r.length}');
    putted = r;
    rules = [for (final x in r) x.copy()];
    return null;
  }

  @override
  Future<String> shareRouteProfile(String id) async => 'brod://route/x';

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

/// Страница правил, открытая поверх главной (иначе назад идти некуда).
Future<void> _openRules(WidgetTester tester, AppModel m) async {
  await tester.pumpWidget(MaterialApp(home: Builder(builder: (c) => Scaffold(body: TextButton(onPressed: () => Navigator.push(c, MaterialPageRoute<void>(builder: (_) => RulesPage(model: m))), child: const Text('open'))))));
  await tester.tap(find.text('open'));
  await tester.pumpAndSettle();
}

void main() {
  RouteRuleDto rule() => RouteRuleDto(id: 'r1', title: 'Своё', action: 'direct', match: RouteMatch()..domainSuffix = ['a.com']);

  testWidgets('назад без правок уходит сразу, без вопроса', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final m = AppModel(_RulesApi()..rules = [rule()], pollEvery: const Duration(hours: 1));
    await _openRules(tester, m);
    await tester.pageBack();
    await tester.pumpAndSettle();
    expect(find.text('Есть неприменённые правки'), findsNothing);
    expect(find.byType(RulesPage), findsNothing);
  });

  testWidgets('назад при неприменённых правках: «Остаться» оставляет страницу и правки', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final m = AppModel(_RulesApi()..rules = [rule()], pollEvery: const Duration(hours: 1));
    await _openRules(tester, m);
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();
    await tester.pageBack();
    await tester.pumpAndSettle();
    expect(find.text('Есть неприменённые правки'), findsOneWidget);
    await tester.tap(find.byKey(const Key('rules-leave-stay')));
    await tester.pumpAndSettle();
    expect(find.byType(RulesPage), findsOneWidget);
    expect(m.rulesDirty, isTrue);
    expect(m.rules.single.enabled, isFalse);
  });

  testWidgets('назад при неприменённых правках: «Отбросить» возвращает правила демона и закрывает страницу', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _RulesApi()..rules = [rule()];
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _openRules(tester, m);
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();
    await tester.pageBack();
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('rules-leave-discard')));
    await tester.pumpAndSettle();
    expect(find.byType(RulesPage), findsNothing);
    expect(m.rulesDirty, isFalse);
    expect(m.rules.single.enabled, isTrue);
    expect(api.putted, isNull, reason: 'на демон ничего не отправлялось');
  });

  testWidgets('назад при неприменённых правках: «Применить» сохраняет и закрывает страницу', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _RulesApi()..rules = [rule()];
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await _openRules(tester, m);
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();
    await tester.pageBack();
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('rules-leave-apply')));
    await tester.pumpAndSettle();
    expect(find.byType(RulesPage), findsNothing);
    expect(api.putted?.single.enabled, isFalse);
    expect(m.rulesDirty, isFalse);
  });

  testWidgets('заголовок диалога: правка существующего — «Правило N», новое — «Новое правило»', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final m = AppModel(_RulesApi()..rules = [rule(), RouteRuleDto(id: 'r2', title: 'Другое', action: 'block', match: RouteMatch()..domainSuffix = ['b.com'])], pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Другое'));
    await tester.pumpAndSettle();
    expect(find.text('Правило 2'), findsOneWidget);
    expect(find.text('Новое правило'), findsNothing);
    await tester.tap(find.text('Отмена'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Добавить правило'));
    await tester.pumpAndSettle();
    expect(find.text('Новое правило'), findsOneWidget);
  });

  testWidgets('ТВ: порядок правил меняется кнопками «Выше» и «Ниже» (перетаскивания с пульта нет)', (tester) async {
    TvMode.testValue = true;
    addTearDown(() => TvMode.testValue = false);
    await tester.binding.setSurfaceSize(const Size(1400, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _RulesApi()
      ..rules = [
        RouteRuleDto(id: 'a', title: 'Первое', action: 'direct', match: RouteMatch()..domainSuffix = ['a.com']),
        RouteRuleDto(id: 'b', title: 'Второе', action: 'block', match: RouteMatch()..domainSuffix = ['b.com']),
      ];
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    expect(find.byTooltip('Выше'), findsNWidgets(2));
    await tester.tap(find.byTooltip('Выше').last);
    await tester.pumpAndSettle();
    expect(m.rules.map((r) => r.id), ['b', 'a']);
    await tester.tap(find.byTooltip('Ниже').first);
    await tester.pumpAndSettle();
    expect(m.rules.map((r) => r.id), ['a', 'b']);
    TvMode.testValue = false;
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    expect(find.byTooltip('Выше'), findsNothing, reason: 'на телефоне кнопок нет, остаётся перетаскивание');
  });

  testWidgets('переключатель правила: выключает без удаления, ждёт «Применить»', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _RulesApi()..rules = [RouteRuleDto(id: 'r1', title: 'Своё', action: 'direct', match: RouteMatch()..domainSuffix = ['a.com'])];
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    expect(m.rules.single.enabled, isTrue);
    expect(m.rulesDirty, isFalse);
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();
    expect(m.rules.length, 1, reason: 'правило не удалено');
    expect(m.rules.single.enabled, isFalse);
    expect(m.rulesDirty, isTrue);
    expect(find.text('Применить'), findsOneWidget);
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();
    expect(m.rules.single.enabled, isTrue);
  });

  testWidgets('проверка правила: ответ с правилом, выходом и зависящими правилами; ошибка сервера', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _RulesApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('rule-test-result')), findsNothing);
    await tester.enterText(find.byKey(const Key('rule-test-field')), 'a.com');
    await tester.tap(find.byKey(const Key('rule-test-run')));
    await tester.pumpAndSettle();
    expect(api.calls, ['test a.com']);
    expect(find.text('Сработает правило №2 «Свои»'), findsOneWidget);
    expect(find.textContaining('страна NL'), findsOneWidget);
    expect(find.textContaining('№1 «Порт» — нужно: порт'), findsOneWidget);
    api.testFail = 'пустой запрос';
    await tester.tap(find.byKey(const Key('rule-test-run')));
    await tester.pumpAndSettle();
    expect(find.text('пустой запрос'), findsOneWidget);
    expect(find.byKey(const Key('rule-test-result')), findsNothing);
  });

  testWidgets('страница правил: меню профилей и добавление правил списком', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _RulesApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    expect(find.text('Основной'), findsOneWidget, reason: 'в заголовке имя активного профиля');

    // меню профилей
    await tester.tap(find.text('Основной'));
    await tester.pumpAndSettle();
    expect(find.text('Новый пустой профиль…'), findsOneWidget);
    expect(find.text('Копия активного профиля…'), findsOneWidget);
    await tester.tap(find.text('Новый пустой профиль…'));
    await tester.pumpAndSettle();
    await tester.enterText(find.descendant(of: find.byType(AlertDialog), matching: find.byType(TextField)), 'Работа');
    await tester.tap(find.text('Готово'));
    await tester.pumpAndSettle();
    expect(api.calls, ['create Работа from=']);
    expect(find.text('Работа'), findsOneWidget, reason: 'новый профиль появился в списке');
    // переключение на него
    await tester.tap(find.text('Работа'));
    await tester.pumpAndSettle();
    expect(api.calls.last, 'activate p1');
    expect(m.activeProfile?.name, 'Работа');
  });

  testWidgets('«Добавить списком» создаёт по правилу на каждый вид и сообщает о неразобранном', (tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _RulesApi();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: RulesPage(model: m)));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Добавить списком'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Напрямую'));
    await tester.enterText(find.descendant(of: find.byType(AlertDialog), matching: find.byType(TextField)), 'example.com\n203.0.113.0/24\nпусть-не-разберётся\nprocess:firefox');
    await tester.tap(find.text('Добавить'));
    await tester.pumpAndSettle();
    expect(m.rules.length, 3, reason: 'сайты, IP и процессы — три отдельных правила');
    expect(m.rules.every((r) => r.action == 'direct'), isTrue);
    expect(m.rules.map((r) => r.title).toSet(), {'Список: Сайты', 'Список: IP-адреса', 'Список: Процессы'});
    expect(m.rulesDirty, isTrue);

    // пустой ввод не закрывает диалог и объясняет
    await tester.tap(find.byTooltip('Добавить списком'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Добавить'));
    await tester.pumpAndSettle();
    expect(find.text('Список пуст'), findsOneWidget);
  });
}
