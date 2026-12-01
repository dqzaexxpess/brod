import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/monitor_page.dart';

// Карточка «Проверка сервисов»: до нажатия только пояснение, после — тип адреса и статус каждого сервиса, ошибка показывается в карточке.
class _Api implements DaemonApi {
  int calls = 0;
  bool fail = false;

  @override
  Future<ServiceReportDto> serviceCheck() async {
    calls++;
    if (fail) throw ApiException(404, 'узла нет в базе: активного узла нет');
    return const ServiceReportDto(
      ip: '203.0.113.9',
      country: 'DE',
      ipKind: 'datacenter',
      ipFlags: ['vpn'],
      note: 'Эвристика по ответам сайтов.',
      services: [
        ServiceResultDto(id: 'chatgpt', name: 'ChatGPT', status: 'available', detail: 'регион допущен'),
        ServiceResultDto(id: 'gemini', name: 'Gemini', status: 'unavailable', detail: 'недоступен в этой стране'),
        ServiceResultDto(id: 'netflix', name: 'Netflix', status: 'limited', detail: 'только оригиналы', region: 'DE'),
        ServiceResultDto(id: 'youtube-premium', name: 'YouTube Premium', status: 'unknown', detail: 'сеть'),
      ],
    );
  }

  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation i) => throw UnimplementedError('${i.memberName}');
}

void main() {
  testWidgets('кнопка запускает проверку и показывает статусы сервисов', (tester) async {
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: Scaffold(body: SingleChildScrollView(child: ServiceCheckCard(model: m)))));
    expect(find.text('Проверка сервисов'), findsOneWidget);
    expect(find.textContaining('Входа в аккаунты нет'), findsOneWidget);
    expect(api.calls, 0, reason: 'без нажатия запросов нет');
    await tester.tap(find.text('Проверить'));
    await tester.pumpAndSettle();
    expect(api.calls, 1);
    expect(find.text('Выход: 203.0.113.9 DE'), findsOneWidget);
    expect(find.textContaining('дата-центр (помечен: vpn)'), findsOneWidget);
    expect(find.text('ChatGPT: Доступен'), findsOneWidget);
    expect(find.text('Gemini: Недоступен'), findsOneWidget);
    expect(find.text('Netflix: Ограничен [DE]'), findsOneWidget);
    expect(find.text('только оригиналы'), findsOneWidget);
    expect(find.text('YouTube Premium: Не удалось проверить'), findsOneWidget);
    expect(find.text('Эвристика по ответам сайтов.'), findsOneWidget);
  });

  testWidgets('ошибка демона показывается в карточке', (tester) async {
    final api = _Api()..fail = true;
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: Scaffold(body: SingleChildScrollView(child: ServiceCheckCard(model: m)))));
    await tester.tap(find.text('Проверить'));
    await tester.pumpAndSettle();
    expect(find.textContaining('активного узла нет'), findsOneWidget);
    expect(find.text('Проверить'), findsOneWidget, reason: 'кнопка снова доступна');
  });
}
