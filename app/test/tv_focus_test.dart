// Управление пультом (Android TV): фокус, Enter/Select, D-Pad, «Назад», без вкладки «Прокси».
import 'package:brod/src/model.dart';
import 'package:brod/src/tv_mode.dart';
import 'package:brod/src/ui.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'app_test.dart' show AliveRunner, FakeApi;

Future<void> _end(WidgetTester t, AppModel m) async {
  m.dispose();
  await t.pumpWidget(const SizedBox());
}

Future<(AppModel, FakeApi)> _boot(WidgetTester t) async {
  await t.binding.setSurfaceSize(const Size(960, 540)); // типичный логический размер ТВ (1080p при плотности 2): широкий экран, слева панель вкладок
  addTearDown(() => t.binding.setSurfaceSize(null));
  final api = FakeApi();
  final m = AppModel(api, runner: AliveRunner(api), pollEvery: const Duration(hours: 1));
  await t.pumpWidget(VpnApp(model: m));
  await m.start();
  await t.pump();
  await t.pump(const Duration(milliseconds: 300));
  return (m, api);
}

void main() {
  setUp(() => TvMode.testValue = true);
  tearDown(() => TvMode.testValue = false);

  testWidgets('главная на ТВ: фокус сразу на кнопке включения, Enter включает VPN', (t) async {
    final (m, api) = await _boot(t);
    final focused = FocusManager.instance.primaryFocus?.context?.widget;
    expect(focused, isNotNull);
    expect(find.descendant(of: find.byKey(const Key('power')), matching: find.byWidget(focused!)), findsOneWidget, reason: 'кнопка включения в фокусе без нажатий');
    expect(find.byKey(const Key('tv-focus-ring')), findsOneWidget, reason: 'вокруг неё видимая рамка фокуса');
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await t.pump();
    expect(api.calls, contains('set on=true mode=null'));
    await _end(t, m);
  });

  testWidgets('кнопка Select (центр D-Pad) тоже включает', (t) async {
    final (m, api) = await _boot(t);
    await t.sendKeyEvent(LogicalKeyboardKey.select);
    await t.pump();
    expect(api.calls.where((c) => c.startsWith('set on=')), isNotEmpty);
    await _end(t, m);
  });

  testWidgets('D-Pad влево уходит на панель вкладок, Enter открывает вкладку; «Прокси» на ТВ нет', (t) async {
    final (m, _) = await _boot(t);
    expect(find.text('Прокси'), findsNothing);
    expect(find.text('Узлы'), findsWidgets);
    await t.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
    await t.pump();
    // фокус на панели: стрелка вниз → «Узлы», Enter открывает
    await t.sendKeyEvent(LogicalKeyboardKey.arrowDown);
    await t.pump();
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await t.pump(const Duration(milliseconds: 400));
    expect(find.byKey(const Key('power')), findsNothing, reason: 'главная сменилась вкладкой «Узлы»');
    await _end(t, m);
  });

  testWidgets('«Назад» с другой вкладки возвращает на главную, а не выходит', (t) async {
    final (m, _) = await _boot(t);
    await t.tap(find.text('Настройки').first);
    await t.pump(const Duration(milliseconds: 400));
    expect(find.byKey(const Key('power')), findsNothing);
    await t.binding.handlePopRoute();
    await t.pump(const Duration(milliseconds: 400));
    expect(find.byKey(const Key('power')), findsOneWidget);
    await _end(t, m);
  });

  testWidgets('не ТВ: «Прокси» на месте, рамки фокуса нет', (t) async {
    TvMode.testValue = false;
    final (m, _) = await _boot(t);
    expect(find.text('Прокси'), findsWidgets);
    expect(find.byKey(const Key('tv-focus-ring')), findsNothing);
    await _end(t, m);
  });

  testWidgets('тема ТВ: крупные кнопки и толстая рамка фокуса', (t) async {
    final th = applyTvTheme(ThemeData(useMaterial3: true));
    final style = th.filledButtonTheme.style!;
    expect(style.minimumSize!.resolve({}), const Size(88, 56));
    expect(style.side!.resolve({WidgetState.focused})!.width, 3);
    expect(style.side!.resolve({}), isNull);
  });
}
