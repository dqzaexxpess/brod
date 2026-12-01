import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/dns_servers.dart';

void main() {
  test('допустимые записи', () {
    for (final v in [
      '',
      '1.1.1.1',
      '1.1.1.1, dns.google\nhttps://dns.google/dns-query',
      'tls://9.9.9.9:853 udp://[2001:4860:4860::8888]:53 2001:4860:4860::8888',
      'tcp://dns.quad9.net',
    ]) {
      expect(validateDnsServers(v), isNull, reason: v);
    }
  });

  test('недопустимые записи', () {
    for (final v in ['ftp://1.1.1.1', '1.1.1.1:99999', '1.1.1.1:x', 'bad host!', '-a.com', '0.0.0.0', '999.1.1.1', 'udp://1.1.1.1/p', 'https://', '[::1', 'https://u@h', 'https://h/a?b=1']) {
      expect(validateDnsServers(v), isNotNull, reason: v);
    }
    expect(validateDnsServers(List.generate(9, (i) => '10.0.0.${i + 1}').join(' ')), contains('Не больше'));
  });

  test('повторы не считаются; описание', () {
    expect(validateDnsServers(List.filled(12, '1.1.1.1').join(' ')), isNull);
    expect(dnsServersSummary(''), contains('1.1.1.1'));
    expect(dnsServersSummary('8.8.8.8'), '8.8.8.8');
    expect(dnsServersSummary('8.8.8.8,1.1.1.1'), contains('2 серверов'));
  });

  testWidgets('страница: ошибка блокирует сохранение, корректный список возвращается через запятую', (tester) async {
    String? result = 'нет';
    await tester.pumpWidget(MaterialApp(
      home: Builder(builder: (c) => TextButton(onPressed: () async => result = await openDnsServersPage(c, '8.8.8.8'), child: const Text('open'))),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byKey(const Key('dns-servers-field')), 'bad host!');
    await tester.pump();
    expect(tester.widget<FilledButton>(find.byKey(const Key('dns-servers-save'))).onPressed, isNull);
    await tester.enterText(find.byKey(const Key('dns-servers-field')), '1.1.1.1\ndns.google');
    await tester.pump();
    await tester.tap(find.byKey(const Key('dns-servers-save')));
    await tester.pumpAndSettle();
    expect(result, '1.1.1.1,dns.google');
  });
}
