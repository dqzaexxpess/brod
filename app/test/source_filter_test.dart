// Отдельный фильтр «Мои подписки» на вкладке «Узлы» (ишью #3): свои подписки не теряются среди публичных.
import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/nodes_page.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';

class _Api implements DaemonApi {
  final sourceCalls = <String>[];
  List<NodeDto> list = const [];

  @override
  Future<List<NodeDto>> nodes({bool alive = false, bool favorites = false, int limit = 300, String source = ''}) async {
    sourceCalls.add(source);
    return list;
  }

  @override
  Future<List<SourceDto>> sources() async => const [];

  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

SourceDto _src(String name, {bool user = false, String title = '', int present = 0}) =>
    SourceDto(name: name, host: '$name.example', enabled: true, userAdded: user, title: title, present: present);

void main() {
  test('свои подписки: фильтр доходит до запроса узлов и снимается', () async {
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    m.sources = [_src('public-a'), _src('mine', user: true, title: 'Моя подписка', present: 12)];
    expect(m.userSources.map((s) => s.name), ['mine']);
    await m.loadNodes();
    expect(api.sourceCalls.last, '', reason: 'без фильтра запрос идёт по всем источникам');
    m.setSourceFilter('mine');
    await Future<void>.delayed(Duration.zero);
    expect(api.sourceCalls.last, 'mine');
    m.setSourceFilter(null);
    await Future<void>.delayed(Duration.zero);
    expect(api.sourceCalls.last, '');
    m.dispose();
  });

  test('свои подписки: публичный источник фильтром не выбирается, удалённая подписка снимает фильтр', () async {
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    m.sources = [_src('public-a'), _src('mine', user: true)];
    m.sourceFilter = 'public-a';
    expect(m.activeSourceFilter, isNull, reason: 'только источники, добавленные пользователем');
    m.sourceFilter = 'mine';
    expect(m.activeSourceFilter, 'mine');
    m.sources = [_src('public-a')];
    expect(m.activeSourceFilter, isNull, reason: 'подписку удалили: фильтр считается снятым');
    await m.loadNodes();
    expect(api.sourceCalls.last, '');
    m.dispose();
  });

  test('свои серверы и цепочки: псевдоисточник own выбирается и без единой подписки', () async {
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    m.sources = [_src('public-a')];
    expect(m.userSources, isEmpty);
    m.setSourceFilter(AppModel.ownSourceName);
    await Future<void>.delayed(Duration.zero);
    expect(m.activeSourceFilter, 'own');
    expect(api.sourceCalls.last, 'own', reason: 'цепочки лежат в источнике own (store.OwnSource)');
    m.setSourceFilter(null);
    await Future<void>.delayed(Duration.zero);
    expect(api.sourceCalls.last, '');
    m.dispose();
  });

  testWidgets('чип «Мои подписки и серверы» виден всегда, первым, и ведёт к фильтру own', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 800));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    m.sources = [_src('public-a')]; // своих подписок нет: раньше чипа не было вовсе
    await tester.pumpWidget(MaterialApp(home: Scaffold(body: NodesPage(model: m, visible: true))));
    await tester.pump();
    expect(find.text('Все узлы'), findsOneWidget);
    expect(tester.getTopLeft(find.byKey(const Key('source-filter'))).dx, lessThan(tester.getTopLeft(find.text('Живые')).dx), reason: 'чип первый в ряду');
    await tester.tap(find.byKey(const Key('source-filter')));
    await tester.pumpAndSettle();
    expect(find.text('Все узлы'), findsNWidgets(2), reason: 'подпись чипа и пункт меню');
    await tester.tap(find.text('Мои серверы и цепочки'));
    await tester.pumpAndSettle();
    expect(m.activeSourceFilter, 'own');
    expect(api.sourceCalls.last, 'own');
    expect(find.text('Мои серверы и цепочки'), findsOneWidget, reason: 'выбранный фильтр подписан на чипе');
    await tester.tap(find.byIcon(Icons.close).last);
    await tester.pumpAndSettle();
    expect(m.activeSourceFilter, isNull);
    m.dispose();
  });

  testWidgets('меню «Все узлы» и «Все страны» сбрасывают фильтр (у PopupMenuButton выбор null считается отменой меню)', (tester) async {
    await tester.binding.setSurfaceSize(const Size(1400, 800));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    m.sources = [_src('public-a'), _src('mine', user: true, title: 'Моя подписка', present: 3)];
    api.list = const [
      NodeDto(id: 'a', proto: 'vless', server: 'a.example', port: 443, exit: ExitDto(ip: '1.1.1.1', country: 'RU')),
      NodeDto(id: 'b', proto: 'vless', server: 'b.example', port: 443, exit: ExitDto(ip: '2.2.2.2', country: 'SE')),
    ];
    await tester.pumpWidget(MaterialApp(home: Scaffold(body: NodesPage(model: m, visible: true))));
    await tester.pump();
    await m.loadNodes();
    await tester.pump();
    m.setCountry('RU');
    await tester.pump();
    await tester.tap(find.byTooltip('Страна выхода'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Все страны'));
    await tester.pumpAndSettle();
    expect(m.countryFilter, isNull, reason: 'после выбора России вернуться на все страны через меню было нельзя');
    m.setCountry('SE');
    await tester.pump();
    await tester.tap(find.byIcon(Icons.close).last);
    await tester.pumpAndSettle();
    expect(m.countryFilter, isNull, reason: 'крестик на чипе страны тоже сбрасывает');
    m.setSourceFilter('mine');
    await tester.pump();
    await tester.tap(find.byKey(const Key('source-filter')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Все узлы'));
    await tester.pumpAndSettle();
    expect(m.activeSourceFilter, isNull);
    m.dispose();
  });

  testWidgets('ряд фильтров в узком окне прокручивается мышью (перетаскивание и колесо): «Страна» достижима', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 800));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final api = _Api();
    api.list = const [NodeDto(id: 'a', proto: 'vless', server: 'a.example', port: 443, exit: ExitDto(ip: '1.1.1.1', country: 'RU'))];
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    m.sources = [_src('public-a')];
    await tester.pumpWidget(MaterialApp(home: Scaffold(body: NodesPage(model: m, visible: true))));
    await tester.pump();
    await m.loadNodes();
    await tester.pump();
    final chip = find.byTooltip('Страна выхода');
    expect(chip, findsNothing, reason: 'в окне 420 px ряд обрезан, чип страны ещё не построен');
    final row = find.byKey(const Key('source-filter'));
    // колесо мыши (вертикальное) двигает ряд вбок
    final mouse = TestPointer(1, PointerDeviceKind.mouse);
    mouse.hover(tester.getCenter(row));
    await tester.sendEventToBinding(mouse.scroll(const Offset(0, 600)));
    await tester.pumpAndSettle();
    expect(chip, findsOneWidget, reason: 'после прокрутки колесом чип страны достижим');
    m.dispose();
  });
}
