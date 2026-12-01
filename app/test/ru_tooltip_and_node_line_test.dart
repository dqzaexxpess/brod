// Мелочи приёмки Windows: подсказка стрелки назад по-русски и «не проверен» только когда замеров нет.
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/nodes_page.dart';
import 'package:brod/src/ui.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'app_test.dart' show FakeApi, AliveRunner;

void main() {
  test('checkedTail: «не проверен» только без замеров', () {
    expect(NodeTile.checkedTail(const NodeDto(id: 'a', proto: 'vless', server: 's', port: 1)), 'не проверен');
    expect(NodeTile.checkedTail(const NodeDto(id: 'a', proto: 'vless', server: 's', port: 1, latencyMs: 120)), isNull);
    expect(NodeTile.checkedTail(const NodeDto(id: 'a', proto: 'vless', server: 's', port: 1, speedKBps: 500)), isNull);
    expect(NodeTile.checkedTail(const NodeDto(id: 'a', proto: 'vless', server: 's', port: 1, udp: 'good')), isNull);
    expect(NodeTile.checkedTail(NodeDto(id: 'a', proto: 'vless', server: 's', port: 1, l2At: DateTime.now())), 'проверен только что');
  });

  testWidgets('стрелка назад в AppBar подписана по-русски', (tester) async {
    final api = FakeApi();
    final m = AppModel(api, runner: AliveRunner(api), pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(VpnApp(model: m));
    await tester.pump();
    final ctx = tester.element(find.byType(Scaffold).first);
    Navigator.push(ctx, MaterialPageRoute<void>(builder: (_) => Scaffold(appBar: AppBar(title: const Text('Вложенная страница')))));
    await tester.pumpAndSettle();
    expect(find.byTooltip('Назад'), findsOneWidget);
    expect(find.byTooltip('Back'), findsNothing);
    final l = MaterialLocalizations.of(tester.element(find.text('Вложенная страница')));
    expect([l.copyButtonLabel, l.cutButtonLabel, l.pasteButtonLabel, l.selectAllButtonLabel], ['Копировать', 'Вырезать', 'Вставить', 'Выбрать все'],
        reason: 'меню выделения текста: полный русский перевод Material, а не только «Назад» и «Закрыть»');
    m.dispose();
  });
}
