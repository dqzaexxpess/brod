// Диалог «Добавить с телефона» и разбор присланного текста: подписка уходит в источники, остальное в «Мои серверы».
import 'dart:io';

import 'package:brod/src/api.dart';
import 'package:brod/src/lan_add_dialog.dart';
import 'package:brod/src/lan_receive.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/own_page.dart';
import 'package:brod/src/tv_mode.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qr_flutter/qr_flutter.dart';

class _Api implements DaemonApi {
  final calls = <String>[];
  @override
  Future<List<SourceDto>> sources() async => [];
  @override
  Future<Map<String, String>> settings() async => {};
  @override
  Future<void> addSource(String name, String url) async => calls.add('source:$name|$url');
  @override
  Future<List<NodeDto>> nodes({bool alive = false, bool favorites = false, int limit = 300, String source = ''}) async => [];
  @override
  Future<String> addOwn(String text) async {
    calls.add('own:$text');
    return 'добавлено: 1';
  }

  @override
  void close() {}
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

Future<LanReceiver> _loopback(Future<bool> Function(String) cb, Duration ttl) => LanReceiver.start(onText: cb, ttl: ttl, bind: InternetAddress.loopbackIPv4);

void main() {
  setUpAll(() => HttpOverrides.global = null); // TestWidgetsFlutterBinding подменяет HttpClient (всегда 400); нужен настоящий
  test('разбор: одна строка http(s) — подписка, остальное — свои серверы', () {
    expect(looksLikeSubscriptionUrl('https://example.com/sub?token=1'), isTrue);
    expect(looksLikeSubscriptionUrl('  http://h/s  '), isTrue);
    expect(looksLikeSubscriptionUrl('vless://u@h:443#x'), isFalse);
    expect(looksLikeSubscriptionUrl('https://a/b\nvless://x'), isFalse);
    expect(looksLikeSubscriptionUrl('[Interface]\nPrivateKey = k'), isFalse);
    expect(looksLikeSubscriptionUrl('https://'), isFalse);
  });

  test('importReceived: маршрутизация по виду текста', () async {
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    expect(await importReceived(m, 'https://sub.example/x'), isTrue);
    expect(await importReceived(m, 'vless://u@h:443#x'), isTrue);
    expect(api.calls, ['source:sub.example|https://sub.example/x', 'own:vless://u@h:443#x']);
  });

  testWidgets('диалог показывает QR, адрес, предупреждение про HTTP; после отправки закрывается и импортирует', (t) async {
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    // сокеты в FakeAsync не работают: приём создаём заранее в реальной зоне (тот же обработчик, что у диалога)
    final rx = (await t.runAsync(() => _loopback((text) => importReceived(m, text), const Duration(minutes: 5))))!;
    addTearDown(rx.close);
    await t.pumpWidget(MaterialApp(
      home: Scaffold(
        body: Builder(
          builder: (c) => TextButton(
            onPressed: () => showDialog<void>(
              context: c,
              builder: (_) => LanAddDialog(
                model: m,
                start: (cb, ttl) async => rx,
              ),
            ),
            child: const Text('go'),
          ),
        ),
      ),
    ));
    await t.tap(find.text('go'));
    await t.pump();
    await t.pump(const Duration(milliseconds: 400));
    expect(find.byType(QrImageView), findsOneWidget);
    expect(find.byKey(const Key('lan-url')), findsOneWidget);
    expect(find.textContaining(rx.url.toString()), findsWidgets);
    expect(find.byKey(const Key('lan-warning')), findsOneWidget);
    expect(find.textContaining('без шифрования'), findsOneWidget);

    await t.runAsync(() async {
      final c = HttpClient();
      final r = await c.postUrl(rx.url);
      r.headers.contentType = ContentType.parse('text/plain');
      r.write('vless://u@h:443#x');
      final res = await r.close();
      expect(res.statusCode, 200);
      await res.drain<void>();
      c.close();
      await rx.done;
      await Future<void>.delayed(const Duration(milliseconds: 50));
    });
    await t.pumpAndSettle();
    expect(find.byType(LanAddDialog), findsNothing, reason: 'после успешной отправки диалог закрывается сам');
    expect(api.calls, ['own:vless://u@h:443#x']);
  });

  testWidgets('нет локальной сети: понятное сообщение вместо QR', (t) async {
    final m = AppModel(_Api(), pollEvery: const Duration(hours: 1));
    await t.pumpWidget(MaterialApp(home: LanAddDialog(model: m, start: (cb, ttl) => throw const LanReceiveException('Нет подключения к локальной сети'))));
    await t.pump();
    await t.pump();
    expect(find.textContaining('Нет подключения к локальной сети'), findsOneWidget);
    expect(find.byType(QrImageView), findsNothing);
  });

  testWidgets('«Мои серверы»: кнопка «Добавить с телефона» только в режиме ТВ', (t) async {
    final m = AppModel(_Api(), pollEvery: const Duration(hours: 1));
    await t.binding.setSurfaceSize(const Size(900, 1600));
    addTearDown(() => t.binding.setSurfaceSize(null));
    addTearDown(() => TvMode.testValue = false);
    TvMode.testValue = false;
    await t.pumpWidget(MaterialApp(home: OwnPage(model: m)));
    await t.pumpAndSettle();
    expect(find.text('Добавить с телефона'), findsNothing);
    TvMode.testValue = true;
    await t.pumpWidget(MaterialApp(home: OwnPage(key: UniqueKey(), model: m)));
    await t.pumpAndSettle();
    expect(find.text('Добавить с телефона'), findsOneWidget);
  });
}
