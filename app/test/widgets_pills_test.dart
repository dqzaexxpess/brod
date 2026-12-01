import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/widgets.dart';

void main() {
  testWidgets('таблетка «мой» стоит первой, даже когда сверху есть другие (leading)', (tester) async {
    final node = NodeDto.fromJson({'id': 'a', 'proto': 'hysteria2', 'server': '1.2.3.4', 'port': 443, 'own': true, 'latency_ms': 120});
    await tester.pumpWidget(MaterialApp(home: Scaffold(body: NodePills(node: node, leading: const [Pill(text: 'выход работает', icon: Icons.check, color: Colors.green)]))));
    final own = tester.getTopLeft(find.text('мой'));
    final lead = tester.getTopLeft(find.text('выход работает'));
    expect(own.dx < lead.dx || own.dy < lead.dy, isTrue, reason: '«мой» левее или выше остальных');
  });
}
