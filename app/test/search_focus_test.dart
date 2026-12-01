import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/widgets.dart';

void main() {
  testWidgets('нажатие вне поля снимает фокус (dropFocus): после возврата с другого экрана клавиатура не поднимается', (tester) async {
    final node = FocusNode();
    addTearDown(node.dispose);
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: Column(children: [
          TextField(focusNode: node, onTapOutside: dropFocus),
          const SizedBox(height: 300, width: double.infinity, child: ColoredBox(color: Colors.transparent, key: Key('outside'))),
        ]),
      ),
    ));
    await tester.tap(find.byType(TextField));
    await tester.pump();
    expect(node.hasFocus, isTrue);
    await tester.tap(find.byKey(const Key('outside')));
    await tester.pump();
    expect(node.hasFocus, isFalse);
  });

  test('каждое поле поиска и фильтра в lib/src снимает фокус при нажатии вне поля (onTapOutside)', () {
    final bad = <String>[];
    for (final f in Directory('lib/src').listSync().whereType<File>().where((f) => f.path.endsWith('.dart'))) {
      final s = f.readAsStringSync();
      for (final m in RegExp(r'prefixIcon: (const )?Icon\(Icons\.search\)').allMatches(s)) {
        final from = m.start > 700 ? m.start - 700 : 0;
        final to = m.end + 500 > s.length ? s.length : m.end + 500;
        final win = s.substring(from, to);
        if (!win.contains('onTapOutside')) bad.add('${f.path}:${s.substring(0, m.start).split('\n').length}');
      }
    }
    expect(bad, isEmpty, reason: 'добавьте onTapOutside: dropFocus (widgets.dart) к полям поиска');
  });
}
