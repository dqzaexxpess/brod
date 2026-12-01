import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/color_picker.dart';

String _text(WidgetTester t, Finder f) => t.widget<TextField>(f).controller!.text;

void main() {
  test('HEX туда и обратно, HSV пересчитывается', () {
    expect(colorToHex(const Color(0xFF3F7DE0)), '#3F7DE0');
    expect(colorToHex(const Color(0xFF00000A)), '#00000A');
    final h = HSVColor.fromColor(const Color(0xFFFF0000));
    expect((h.hue, h.saturation, h.value), (0.0, 1.0, 1.0));
    expect(HSVColor.fromAHSV(1, 120, 1, 1).toColor().toARGB32(), 0xFF00FF00);
    expect(colorToHex(HSVColor.fromColor(const Color(0xFF3F7DE0)).toColor()), '#3F7DE0');
  });

  test('контраст по WCAG: известные значения', () {
    expect(contrastRatio(Colors.black, Colors.white), closeTo(21, 0.01));
    expect(contrastRatio(Colors.white, Colors.white), closeTo(1, 0.001));
    expect(contrastRatio(const Color(0xFF777777), Colors.white), closeTo(4.48, 0.02));
    expect(onColor(const Color(0xFFFFEB3B)), Colors.black);
    expect(onColor(const Color(0xFF1A237E)), Colors.white);
  });

  test('слишком светлый акцент в светлой теме даёт замечание и находит читаемую замену', () {
    const pale = Color(0xFFFFF59D);
    expect(accentIssues(pale, Brightness.light), isNotEmpty);
    final fix = suggestReadable(pale, Brightness.light);
    expect(fix, isNotNull);
    expect(accentIssues(fix!, Brightness.light), isEmpty);
    expect(suggestReadable(fix, Brightness.light), isNull);
  });

  testWidgets('HEX и круг синхронизируются в обе стороны', (t) async {
    Color? got = const Color(0xFF000000);
    await t.pumpWidget(MaterialApp(
      home: Scaffold(body: SingleChildScrollView(child: ColorPickerPanel(initial: const Color(0xFFFF0000), onChanged: (c) => got = c))),
    ));
    final field = find.byType(TextField);
    expect(_text(t, field), '#FF0000');

    await t.enterText(field, '#00FF00');
    await t.pump();
    expect(got?.toARGB32(), 0xFF00FF00);

    await t.enterText(field, '#12');
    await t.pump();
    expect(got, isNull);
    expect(find.text('Нужно шесть цифр или букв a–f'), findsOneWidget);

    await t.tap(find.bySemanticsLabel('#3F7DE0'));
    await t.pump();
    expect(_text(t, field), '#3F7DE0');
    expect(got?.toARGB32(), 0xFF3F7DE0);

    // тап по кругу у правого края: оттенок около 0 (красный), HEX переписан
    final box = t.getRect(find.byWidgetPredicate((w) => w is CustomPaint && w.painter.runtimeType.toString() == '_WheelPainter'));
    await t.tapAt(Offset(box.right - 4, box.center.dy));
    await t.pump();
    final hue = HSVColor.fromColor(got!).hue;
    expect(hue < 5 || hue > 355, isTrue);
    expect(_text(t, field), colorToHex(got!));
  });

  testWidgets('предупреждение о контрасте появляется, «ближайший читаемый» его снимает', (t) async {
    Color? got;
    await t.pumpWidget(MaterialApp(
      home: Scaffold(body: SingleChildScrollView(child: ColorPickerPanel(initial: const Color(0xFFFFF59D), onChanged: (c) => got = c))),
    ));
    expect(find.text('Плохо читается в этой теме'), findsOneWidget);
    await t.pump(suggestDebounce + const Duration(milliseconds: 50)); // подбор считается после паузы
    await t.tap(find.textContaining('Взять ближайший читаемый'));
    await t.pump();
    expect(find.text('Плохо читается в этой теме'), findsNothing);
    expect(accentIssues(got!, Brightness.light), isEmpty);
  });

  testWidgets('лаг: подбор «читаемого» не считается на каждый кадр, а один раз после паузы', (t) async {
    suggestReadableCalls = 0;
    await t.pumpWidget(MaterialApp(
      home: Scaffold(body: SingleChildScrollView(child: ColorPickerPanel(initial: const Color(0xFFFFF59D), onChanged: (_) {}))),
    ));
    expect(find.text('Плохо читается в этой теме'), findsOneWidget);
    expect(suggestReadableCalls, 0, reason: 'само предупреждение подбор не запускает');

    // перетаскивание по кругу: много кадров подряд с разными бледными цветами
    final box = t.getRect(find.byWidgetPredicate((w) => w is CustomPaint && w.painter.runtimeType.toString() == '_WheelPainter'));
    final g = await t.startGesture(box.center + const Offset(10, 0));
    for (var i = 0; i < 30; i++) {
      await g.moveBy(const Offset(1, 1));
      await t.pump(const Duration(milliseconds: 16));
    }
    expect(suggestReadableCalls, 0, reason: 'во время движения тяжёлый расчёт не идёт');
    await g.up();

    await t.pump(suggestDebounce + const Duration(milliseconds: 50));
    expect(suggestReadableCalls, lessThanOrEqualTo(1), reason: 'после паузы — один расчёт на итоговый цвет');

    // перерисовки без смены цвета (тема, размер, фокус) расчёт не повторяют
    final after = suggestReadableCalls;
    for (var i = 0; i < 10; i++) {
      await t.pump(const Duration(milliseconds: 16));
      t.element(find.byType(ColorPickerPanel)).markNeedsBuild();
      await t.pump();
    }
    await t.pump(suggestDebounce * 2);
    expect(suggestReadableCalls, after);
  });
}
