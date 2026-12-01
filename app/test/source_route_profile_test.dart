// Профиль маршрутизации на источник подписки и предложения профилей от подписок (экран «Источники»).
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/sources_page.dart';

class _Api implements DaemonApi {
  _Api(this.sourcesList, {this.offers = const [], this.profilesList = const []});

  List<SourceDto> sourcesList;
  List<RouteOfferDto> offers;
  List<RouteProfileDto> profilesList;
  final calls = <String>[];

  @override
  Future<List<SourceDto>> sources() async => sourcesList;

  @override
  Future<Map<String, String>> settings() async => {};

  @override
  Future<List<RouteOfferDto>> routeOffers() async => offers;

  @override
  Future<List<RouteProfileDto>> routeProfiles() async => profilesList;

  @override
  Future<void> setSourceRouteProfile(String source, String profileId) async => calls.add('bind:$source|$profileId');

  @override
  Future<RouteProfileDto> acceptRouteOffer(String source, {String name = '', bool bind = false}) async {
    calls.add('accept:$source|bind=$bind');
    return RouteProfileDto(id: 'n', name: 'n');
  }

  @override
  Future<void> dismissRouteOffer(String source) async => calls.add('dismiss:$source');

  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

Future<AppModel> _open(WidgetTester tester, _Api api) async {
  await tester.binding.setSurfaceSize(const Size(900, 1600));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  final m = AppModel(api, pollEvery: const Duration(hours: 1));
  await tester.pumpWidget(MaterialApp(home: SourcesPage(model: m)));
  await tester.pumpAndSettle();
  return m;
}

SourceDto _src(String name, {String routeProfile = ''}) => SourceDto(name: name, host: '$name.example', enabled: true, userAdded: true, routeProfile: routeProfile);

final _games = RouteProfileDto(id: 'p1', name: 'Игры', rules: 3);
final _work = RouteProfileDto(id: 'p2', name: 'Работа', rules: 1, active: true);

void main() {
  test('DTO: старый демон без полей даёт значения по умолчанию', () {
    expect(SourceDto.fromJson({'name': 'a', 'host': 'h'}).routeProfile, '');
    expect(SourceDto.fromJson({'name': 'a', 'host': 'h', 'route_profile': 'p1'}).routeProfile, 'p1');
    final o = RouteOfferDto.fromJson({
      'source': 'S',
      'name': 'Россия',
      'rules': [
        {'id': 'r1', 'enabled': true, 'action': 'direct', 'title': 'Напрямую: домены', 'match': {'domain_suffix': ['yandex.ru']}}
      ],
      'notes': ['нет встроенного списка для geosite:x'],
    });
    expect(o.source, 'S');
    expect(o.rules.single.action, 'direct');
    expect(o.rules.single.match.domainSuffix, ['yandex.ru']);
    expect(o.notes.single, contains('geosite:x'));
    expect(RouteOfferDto.fromJson({}).rules, isEmpty);
  });

  testWidgets('без привязки и без предложения строк нет', (tester) async {
    await _open(tester, _Api([_src('A')], profilesList: [_games, _work]));
    expect(find.byKey(const Key('routeProfileLine')), findsNothing);
    expect(find.byKey(const Key('routeOfferLine')), findsNothing);
  });

  testWidgets('привязанный профиль показан по названию; выбор и снятие уходят в API', (tester) async {
    final api = _Api([_src('A', routeProfile: 'p1'), _src('B')], profilesList: [_games, _work]);
    await _open(tester, api);
    expect(find.text('Профиль маршрутизации: Игры'), findsOneWidget);

    await tester.tap(find.byKey(const Key('routeProfileBtn-B')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('routeProfileOpt-p2')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('routeProfileSave')));
    await tester.pumpAndSettle();
    expect(api.calls, ['bind:B|p2']);

    // снятие у A
    await tester.tap(find.byKey(const Key('routeProfileBtn-A')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('routeProfileNone')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('routeProfileSave')));
    await tester.pumpAndSettle();
    expect(api.calls, ['bind:B|p2', 'bind:A|']);

    // без изменений ничего не отправляется
    await tester.tap(find.byKey(const Key('routeProfileBtn-A')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('routeProfileSave')));
    await tester.pumpAndSettle();
    expect(api.calls.length, 2);
  });

  final offer = RouteOfferDto(
    source: 'A',
    name: 'Россия',
    rules: [RouteRuleDto(id: 'r1', title: 'Напрямую: домены', action: 'direct', match: RouteMatch(domainSuffix: ['yandex.ru']))],
    notes: ['нет встроенного списка для geosite:x'],
  );

  testWidgets('предложение подписки: правила и пропущенное видны; принять без привязки по умолчанию', (tester) async {
    final api = _Api([_src('A')], offers: [offer], profilesList: [_work]);
    await _open(tester, api);
    expect(find.byKey(const Key('routeOfferLine')), findsOneWidget);
    await tester.tap(find.byKey(const Key('routeOfferView')));
    await tester.pumpAndSettle();
    expect(find.textContaining('yandex.ru'), findsWidgets);
    expect(find.textContaining('geosite:x'), findsOneWidget);
    expect(api.calls, isEmpty); // просмотр ничего не меняет
    await tester.tap(find.byKey(const Key('routeOfferAccept')));
    await tester.pumpAndSettle();
    expect(api.calls, ['accept:A|bind=false']);
  });

  testWidgets('предложение: привязка по галочке и отклонение', (tester) async {
    final api = _Api([_src('A')], offers: [offer], profilesList: [_work]);
    await _open(tester, api);
    await tester.tap(find.byKey(const Key('routeOfferView')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('routeOfferBind')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('routeOfferAccept')));
    await tester.pumpAndSettle();
    expect(api.calls, ['accept:A|bind=true']);

    api.calls.clear();
    await tester.tap(find.byKey(const Key('routeOfferView')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('routeOfferDismiss')));
    await tester.pumpAndSettle();
    expect(api.calls, ['dismiss:A']);
  });

  testWidgets('старый демон без маршрута предложений: экран работает, уведомления об ошибке нет', (tester) async {
    final api = _OldApi([_src('A')]);
    final m = await _open(tester, api);
    expect(m.routeOffers, isEmpty);
    expect(find.byKey(const Key('routeOfferLine')), findsNothing);
    expect(m.toast, isNull);
  });
}

class _OldApi extends _Api {
  _OldApi(super.sourcesList);

  @override
  Future<List<RouteOfferDto>> routeOffers() async => throw ApiException(404, 'not found');
}
