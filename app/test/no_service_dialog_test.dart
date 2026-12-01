import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/no_service_dialog.dart';

void main() {
  Future<bool?> open(WidgetTester t, String tap) async {
    bool? result;
    await t.pumpWidget(MaterialApp(
      home: Builder(builder: (ctx) => TextButton(onPressed: () async => result = await showNoServiceDialog(ctx), child: const Text('go'))),
    ));
    await t.tap(find.text('go'));
    await t.pumpAndSettle();
    expect(find.textContaining('setup.exe'), findsOneWidget);
    expect(find.textContaining('автообновления'), findsOneWidget);
    await t.tap(find.text(tap));
    await t.pumpAndSettle();
    return result;
  }

  testWidgets('«Понятно» — не подключать', (t) async {
    expect(await open(t, 'Понятно'), isFalse);
  });

  testWidgets('«Подключить всё равно» — подключать', (t) async {
    expect(await open(t, 'Подключить всё равно'), isTrue);
  });
}
