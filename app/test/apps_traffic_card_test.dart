import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/monitor_page.dart';

// Карточка «Трафик по программам»: выключена по умолчанию, объяснение приватности, после включения — топ.
class _Api implements DaemonApi {
  bool on = false;
  final calls = <String>[];

  @override
  Future<AppTrafficDto> appTraffic({int days = 7}) async => AppTrafficDto(
        enabled: on,
        days: days,
        today: on ? const [AppUsageDto('firefox', 1024, 1048576)] : const [],
        range: on ? const [AppUsageDto('firefox', 2048, 2097152), AppUsageDto('git', 10, 20)] : const [],
      );

  @override
  Future<void> setAppTraffic(bool v) async {
    on = v;
    calls.add('on $v');
  }

  @override
  Future<void> clearAppTraffic() async => calls.add('clear');

  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation i) => throw UnimplementedError('${i.memberName}');
}

void main() {
  testWidgets('выключена: пояснение и кнопка; включена: список, период, очистка с подтверждением', (tester) async {
    final api = _Api();
    final m = AppModel(api, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(MaterialApp(home: Scaffold(body: SingleChildScrollView(child: AppsTrafficCard(model: m)))));
    await tester.pump();
    expect(find.text('Трафик по программам'), findsOneWidget);
    expect(find.textContaining('не попадают в отчёты и копии'), findsOneWidget);
    await tester.tap(find.text('Включить учёт'));
    await tester.pumpAndSettle();
    expect(api.calls, ['on true']);
    expect(find.text('firefox'), findsOneWidget);
    expect(find.text('git'), findsNothing, reason: 'за сегодня только firefox');
    await tester.tap(find.text('7 дн.'));
    await tester.pumpAndSettle();
    expect(find.text('git'), findsOneWidget);
    await tester.tap(find.text('Стереть'));
    await tester.pumpAndSettle();
    expect(find.text('Стереть статистику по программам?'), findsOneWidget);
    await tester.tap(find.text('Отмена'));
    await tester.pumpAndSettle();
    expect(api.calls, ['on true'], reason: 'отказ ничего не стирает');
    await tester.tap(find.text('Стереть'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Стереть'));
    await tester.pumpAndSettle();
    expect(api.calls, ['on true', 'clear']);
    m.dispose();
  });
}
