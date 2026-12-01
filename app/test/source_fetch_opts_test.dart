// Свой User-Agent и HWID источника, предупреждение о приватности, настройка «проверять узлы после обновления подписок».
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/sources_page.dart';

class _Api implements DaemonApi {
  _Api(this.sourcesList, {Map<String, String>? settings}) : _settings = settings ?? {};

  List<SourceDto> sourcesList;
  final Map<String, String> _settings;
  final calls = <String>[];

  @override
  Future<List<SourceDto>> sources() async => sourcesList;

  @override
  Future<Map<String, String>> settings() async => Map.of(_settings);

  @override
  Future<void> putSetting(String key, String value) async {
    calls.add('set:$key=$value');
    _settings[key] = value;
  }

  @override
  Future<void> addSource(String name, String url) async => calls.add('add:$name|$url');

  @override
  Future<void> setSourceOptions(String name, String userAgent, bool hwid) async => calls.add('opts:$name|$userAgent|$hwid');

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

void main() {
  test('SourceDto: старый демон без полей даёт значения по умолчанию', () {
    final old = SourceDto.fromJson({'name': 'a', 'host': 'h', 'enabled': true});
    expect(old.userAgent, '');
    expect(old.hwid, false);
    final n = SourceDto.fromJson({'name': 'a', 'host': 'h', 'user_agent': 'Happ/1.0', 'hwid': true});
    expect(n.userAgent, 'Happ/1.0');
    expect(n.hwid, true);
  });

  testWidgets('строка про свой User-Agent и HWID есть только у источника с настройками', (tester) async {
    await _open(tester, _Api([
      const SourceDto(name: 'plain', host: 'a.example', enabled: true, userAdded: true),
      const SourceDto(name: 'special', host: 'b.example', enabled: true, userAdded: true, userAgent: 'Happ/1.0', hwid: true),
    ]));
    expect(find.byKey(const Key('fetchOptsLine')), findsOneWidget);
    expect(find.text('свой User-Agent · HWID устройства отправляется'), findsOneWidget);
  });

  testWidgets('диалог параметров: предупреждение появляется при включении HWID, сохранение доходит до API', (tester) async {
    final api = _Api([const SourceDto(name: 'plain', host: 'a.example', enabled: true, userAdded: true)]);
    await _open(tester, api);
    await tester.tap(find.byIcon(Icons.tune));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('hwidWarning')), findsNothing);
    await tester.enterText(find.byKey(const Key('sourceUserAgent')), '  Happ/2.0 ');
    await tester.tap(find.byKey(const Key('sourceHwid')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('hwidWarning')), findsOneWidget);
    expect(find.textContaining('Сервер подписки сможет отличать это устройство'), findsOneWidget);
    await tester.tap(find.text('Сохранить'));
    await tester.pumpAndSettle();
    expect(api.calls, contains('opts:plain|Happ/2.0|true'));
  });

  testWidgets('отмена диалога ничего не меняет', (tester) async {
    final api = _Api([const SourceDto(name: 'plain', host: 'a.example', enabled: true, userAdded: true)]);
    await _open(tester, api);
    await tester.tap(find.byIcon(Icons.tune));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('sourceHwid')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Отмена'));
    await tester.pumpAndSettle();
    expect(api.calls.where((c) => c.startsWith('opts:')), isEmpty);
  });

  testWidgets('добавление источника: без параметров один вызов (как раньше), с параметрами добавляются настройки загрузки', (tester) async {
    final api = _Api([]);
    await _open(tester, api);
    Future<void> add(String name, {bool opts = false}) async {
      await tester.tap(find.text('Добавить источник'));
      await tester.pumpAndSettle();
      final fields = find.byType(TextField);
      await tester.enterText(fields.at(0), name);
      await tester.enterText(fields.at(1), 'https://sub.example/$name');
      if (opts) {
        await tester.tap(find.byKey(const Key('fetchOptsTile')));
        await tester.pumpAndSettle();
        await tester.enterText(find.byKey(const Key('sourceUserAgent')), 'UA/3');
        await tester.tap(find.byKey(const Key('sourceHwid')));
        await tester.pumpAndSettle();
      }
      await tester.tap(find.text('Добавить').last);
      await tester.pumpAndSettle();
    }

    await add('one');
    expect(api.calls, ['add:one|https://sub.example/one']);
    api.calls.clear();
    await add('two', opts: true);
    expect(api.calls, ['add:two|https://sub.example/two', 'opts:two|UA/3|true']);
  });

  testWidgets('проверка узлов после обновления: по умолчанию «как обычно», выбор сохраняется настройкой демона', (tester) async {
    final api = _Api([const SourceDto(name: 'a', host: 'a.example', enabled: true, userAdded: true)]);
    final m = await _open(tester, api);
    expect(m.checkAfterRefresh, 'auto');
    expect(find.text('Как обычно'), findsOneWidget);
    await tester.tap(find.byKey(const Key('checkAfterRefreshMenu')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Не запускать').last);
    await tester.pumpAndSettle();
    expect(api.calls, contains('set:check.after_refresh=off'));
    expect(m.checkAfterRefresh, 'off');
  });

  test('checkAfterRefresh: неизвестное значение считается «как обычно»', () async {
    final m = AppModel(_Api([], settings: {'check.after_refresh': 'мусор'}), pollEvery: const Duration(hours: 1));
    await m.loadSettings();
    expect(m.checkAfterRefresh, 'auto');
  });
}
