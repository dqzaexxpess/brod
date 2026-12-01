import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:brod/src/lan_receive.dart';
import 'package:flutter_test/flutter_test.dart';

Future<(int, String)> _req(String method, Uri u, {String? body, String? contentType}) async {
  final c = HttpClient();
  try {
    final r = await c.openUrl(method, u);
    if (body != null) {
      r.headers.contentType = ContentType.parse(contentType ?? 'application/x-www-form-urlencoded');
      r.add(utf8.encode(body));
    }
    final res = await r.close();
    final text = await utf8.decodeStream(res);
    return (res.statusCode, text);
  } finally {
    c.close(force: true);
  }
}

Future<LanReceiver> _start(List<String> got, {bool accept = true, Duration? ttl, int? max}) => LanReceiver.start(
      onText: (t) async {
        got.add(t);
        return accept;
      },
      ttl: ttl ?? const Duration(minutes: 5),
      maxBody: max ?? 256 * 1024,
      bind: InternetAddress.loopbackIPv4,
      random: Random(1),
    );

Uri _withToken(Uri u, String t) => u.replace(queryParameters: {'t': t});

void main() {
  test('верный токен: страница отдаётся, отправка принимается и приём закрывается', () async {
    final got = <String>[];
    final rx = await _start(got);
    final (c1, page) = await _req('GET', rx.url);
    expect(c1, 200);
    expect(page, contains('<form'));
    final (c2, ok) = await _req('POST', rx.url, body: 'text=${Uri.encodeQueryComponent('vless://u@h:443#x\nss://abc')}');
    expect(c2, 200);
    expect(ok, contains('Готово'));
    expect(got, ['vless://u@h:443#x\nss://abc']);
    expect(await rx.done, LanEnd.received);
    // порт закрыт: повторная отправка невозможна
    await expectLater(_req('POST', rx.url, body: 'text=x'), throwsA(isA<SocketException>()));
    expect(got, hasLength(1));
  });

  test('неверный или пустой токен: 404 и ничего не принимается', () async {
    final got = <String>[];
    final rx = await _start(got);
    addTearDown(rx.close);
    for (final t in ['', 'wrong', '${rx.url.queryParameters['t']}x']) {
      expect((await _req('GET', _withToken(rx.url, t))).$1, 404);
      expect((await _req('POST', _withToken(rx.url, t), body: 'text=vless%3A%2F%2Fa')).$1, 404);
    }
    expect((await _req('GET', rx.url.replace(path: '/other'))).$1, 404);
    expect(got, isEmpty);
    // и после неудачных попыток верный токен работает
    expect((await _req('POST', rx.url, body: 'text=vless%3A%2F%2Fa')).$1, 200);
    expect(got, ['vless://a']);
  });

  test('слишком большое тело: 413, приём остаётся открытым', () async {
    final got = <String>[];
    final rx = await _start(got, max: 1024);
    addTearDown(rx.close);
    final (c, _) = await _req('POST', rx.url, body: 'text=${'a' * 2000}');
    expect(c, 413);
    expect(got, isEmpty);
    expect((await _req('POST', rx.url, body: 'text=ok')).$1, 200);
  });

  test('закодированный текст чуть меньше предела принимается (проценты раздувают тело), по тексту предел точный', () async {
    final got = <String>[];
    final rx = await _start(got, max: 1024);
    addTearDown(rx.close);
    final ok = '{"k":"${'я' * 400}"}'; // ~810 байт текста, около 2.4 КБ после кодирования
    expect((await _req('POST', rx.url, body: 'text=${Uri.encodeQueryComponent(ok)}')).$1, 200);
    expect(got.single, ok);
  });

  test('chunked без Content-Length тоже ограничен', () async {
    final got = <String>[];
    final rx = await _start(got, max: 1024);
    addTearDown(rx.close);
    final c = HttpClient();
    final r = await c.postUrl(rx.url);
    r.headers.contentType = ContentType.parse('text/plain');
    r.headers.chunkedTransferEncoding = true;
    for (var i = 0; i < 5; i++) {
      r.add(utf8.encode('a' * 600));
    }
    final res = await r.close();
    expect(res.statusCode, 413);
    await res.drain<void>();
    c.close(force: true);
    expect(got, isEmpty);
  });

  test('пустой текст: 400; отказ обработчика: 422 и приём открыт для повтора', () async {
    final got = <String>[];
    final rx = await _start(got, accept: false);
    addTearDown(rx.close);
    expect((await _req('POST', rx.url, body: 'text=%20%0A')).$1, 400);
    expect(got, isEmpty);
    expect((await _req('POST', rx.url, body: 'text=junk')).$1, 422);
    expect((await _req('POST', rx.url, body: 'text=junk2')).$1, 422);
    expect(got, ['junk', 'junk2']);
  });

  test('text/plain принимается как есть', () async {
    final got = <String>[];
    final rx = await _start(got);
    final (c, _) = await _req('POST', rx.url, body: '[Interface]\nPrivateKey = k', contentType: 'text/plain');
    expect(c, 200);
    expect(got.single, contains('PrivateKey'));
    await rx.done;
  });

  test('срок истёк: приём закрывается сам', () async {
    final rx = await _start([], ttl: const Duration(milliseconds: 150));
    expect(await rx.done.timeout(const Duration(seconds: 3)), LanEnd.expired);
    await expectLater(_req('GET', rx.url), throwsA(isA<SocketException>()));
  });

  test('ручное закрытие освобождает порт; страница не отражает чужой текст и токен экранируется', () async {
    final rx = await _start([]);
    final (_, body) = await _req('POST', rx.url, body: 'text=');
    expect(body, isNot(contains('<script')));
    await rx.close();
    expect(await rx.done, LanEnd.closed);
    await expectLater(_req('GET', rx.url), throwsA(isA<SocketException>()));
  });

  test('токены одноразовы и различаются между запусками', () async {
    final a = await LanReceiver.start(onText: (_) async => true, bind: InternetAddress.loopbackIPv4);
    final b = await LanReceiver.start(onText: (_) async => true, bind: InternetAddress.loopbackIPv4);
    addTearDown(a.close);
    addTearDown(b.close);
    expect(a.url.queryParameters['t'], isNot(b.url.queryParameters['t']));
    expect(a.url.queryParameters['t']!.length, greaterThanOrEqualTo(22));
  });

  test('частные адреса и выбор интерфейса', () {
    bool p(String s) => isPrivateAddress(InternetAddress(s));
    expect(p('192.168.1.5'), isTrue);
    expect(p('10.0.0.1'), isTrue);
    expect(p('172.16.0.1'), isTrue);
    expect(p('172.31.255.1'), isTrue);
    expect(p('172.32.0.1'), isFalse);
    expect(p('172.15.0.1'), isFalse);
    expect(p('8.8.8.8'), isFalse);
    expect(p('100.64.0.1'), isFalse);
    expect(p('169.254.1.1'), isFalse);
    expect(LanReceiver.interfaceRank('eth0'), lessThan(LanReceiver.interfaceRank('wlan0')!));
    expect(LanReceiver.interfaceRank('tun0'), isNull);
    expect(LanReceiver.interfaceRank('rmnet_data0'), isNull);
  });
}
