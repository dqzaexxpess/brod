// Общий слой фокуса ТВ (tv_focus.dart): автофокус в диалогах и меню, возврат потерянного фокуса, рамка, «Назад» с геймпада и Esc,
// отсутствие ловушек (цветовой круг, обход всех вкладок). Режим ТВ включается тем же флагом, что в приложении (TvMode.testValue).
import 'package:brod/src/color_picker.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/no_service_dialog.dart';
import 'package:brod/src/qr_dialog.dart';
import 'package:brod/src/tv_focus.dart';
import 'package:brod/src/tv_mode.dart';
import 'package:brod/src/ui.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'app_test.dart' show AliveRunner, FakeApi;

/// Мини-приложение с теми же подключениями, что у VpnApp в режиме ТВ: тема, наблюдатель маршрутов, слой фокуса.
Widget _app(Widget home) => MaterialApp(
      theme: applyTvTheme(ThemeData(useMaterial3: true)),
      navigatorObservers: [TvFocus.observer],
      builder: (context, child) => tvWrap(child!),
      home: home,
    );

class _Host extends StatelessWidget {
  const _Host({required this.open, this.resultSink});
  final Future<Object?> Function(BuildContext) open;
  final ValueNotifier<Object?>? resultSink;

  @override
  Widget build(BuildContext context) => Scaffold(
        body: Center(
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            FilledButton(key: const Key('open'), autofocus: true, onPressed: () async {
                final r = await open(context);
                resultSink?.value = r;
              }, child: const Text('Открыть')),
            const SizedBox(height: 40),
            OutlinedButton(key: const Key('other'), onPressed: () {}, child: const Text('Другая')),
          ]),
        ),
      );
}

Widget _confirm(BuildContext c) => AlertDialog(
      title: const Text('Удалить?'),
      content: const Text('Сервер будет удалён'),
      actions: [
        TextButton(key: const Key('cancel'), onPressed: () => Navigator.pop(c, 'cancel'), child: const Text('Отмена')),
        FilledButton(key: const Key('ok'), onPressed: () => Navigator.pop(c, 'ok'), child: const Text('Удалить')),
      ],
    );

bool _isAncestor(Element anc, Element el) {
  var found = false;
  el.visitAncestorElements((a) {
    if (identical(a, anc)) {
      found = true;
      return false;
    }
    return true;
  });
  return found;
}

/// Ключ виджета, внутри которого сейчас фокус (поднимаясь по предкам от фокусного элемента).
bool _focusUnder(WidgetTester t, Key key) {
  final ctx = FocusManager.instance.primaryFocus?.context;
  if (ctx == null) return false;
  final target = find.byKey(key).evaluate();
  if (target.isEmpty) return false;
  final e = target.first;
  return identical(e, ctx) || _isAncestor(e, ctx as Element);
}

// В простых приложениях можно ждать до покоя; в полном (VpnApp) есть бесконечные анимации, там считаем кадры.
Future<void> _settle(WidgetTester t) => t.pumpAndSettle();

Future<void> _frames(WidgetTester t) async {
  for (var i = 0; i < 6; i++) {
    await t.pump(const Duration(milliseconds: 150));
  }
}

void main() {
  setUp(() {
    TvMode.testValue = true;
    TvFocus.observer.reset();
  });
  tearDown(() => TvMode.testValue = false);

  testWidgets('диалог подтверждения: фокус сразу на первом действии, Enter и Select нажимают, рамка видна', (t) async {
    final sink = ValueNotifier<Object?>(null);
    await t.pumpWidget(_app(_Host(open: (c) => showDialog(context: c, builder: _confirm), resultSink: sink)));
    await _settle(t);
    expect(_focusUnder(t, const Key('open')), isTrue, reason: 'на странице автофокус на кнопке');
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await _settle(t);
    expect(find.text('Удалить?'), findsOneWidget);
    expect(_focusUnder(t, const Key('cancel')), isTrue, reason: 'в диалоге фокус на первом действии без нажатий');
    expect(find.byKey(const Key('tv-focus-layer-ring')), findsOneWidget, reason: 'вокруг него рамка слоя фокуса');
    // обход: вправо на «Удалить», Select нажимает
    await t.sendKeyEvent(LogicalKeyboardKey.arrowRight);
    await t.pump();
    expect(_focusUnder(t, const Key('ok')), isTrue);
    await t.sendKeyEvent(LogicalKeyboardKey.select);
    await _settle(t);
    expect(sink.value, 'ok');
    expect(find.text('Удалить?'), findsNothing);
    expect(_focusUnder(t, const Key('open')), isTrue, reason: 'после закрытия фокус вернулся на кнопку, открывшую диалог');
  });

  testWidgets('«Назад» (pop), Esc и кнопка B геймпада закрывают диалог', (t) async {
    final sink = ValueNotifier<Object?>('нет');
    await t.pumpWidget(_app(_Host(open: (c) => showDialog(context: c, builder: _confirm), resultSink: sink)));
    await _settle(t);
    for (final close in <Future<void> Function()>[
      () async => t.binding.handlePopRoute(),
      () => t.sendKeyEvent(LogicalKeyboardKey.escape),
      () => t.sendKeyEvent(LogicalKeyboardKey.gameButtonB),
    ]) {
      await t.sendKeyEvent(LogicalKeyboardKey.enter);
      await _settle(t);
      expect(find.text('Удалить?'), findsOneWidget);
      await close();
      await _settle(t);
      expect(find.text('Удалить?'), findsNothing);
      expect(_focusUnder(t, const Key('open')), isTrue);
    }
  });

  testWidgets('диалог с полем ввода: автофокус поля не отбирается, стрелка вниз уходит из поля к кнопкам', (t) async {
    final c = TextEditingController();
    await t.pumpWidget(_app(_Host(open: (ctx) => showDialog(
          context: ctx,
          builder: (d) => AlertDialog(
            title: const Text('Имя'),
            content: TextField(key: const Key('field'), controller: c, autofocus: true),
            actions: [TextButton(key: const Key('cancel'), onPressed: () => Navigator.pop(d), child: const Text('Отмена')), FilledButton(key: const Key('ok'), onPressed: () => Navigator.pop(d), child: const Text('Готово'))],
          ),
        ))));
    await _settle(t);
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await _settle(t);
    expect(_focusUnder(t, const Key('field')), isTrue, reason: 'autofocus поля сохранён слоем фокуса');
    await t.sendKeyEvent(LogicalKeyboardKey.arrowDown);
    await t.pump();
    expect(_focusUnder(t, const Key('field')), isFalse, reason: 'из поля можно уйти D-Pad: не ловушка');
    expect(_focusUnder(t, const Key('cancel')) || _focusUnder(t, const Key('ok')), isTrue);
  });

  testWidgets('диалог без своего фокуса со списком действий: фокус на первом пункте, поле ввода не берётся первым', (t) async {
    await t.pumpWidget(_app(_Host(open: (ctx) => showDialog(
          context: ctx,
          builder: (d) => SimpleDialog(title: const Text('Выбор'), children: [
            TextField(key: const Key('search')),
            ListTile(key: const Key('a'), title: const Text('Первый'), onTap: () => Navigator.pop(d, 'a')),
            ListTile(key: const Key('b'), title: const Text('Второй'), onTap: () => Navigator.pop(d, 'b')),
          ]),
        ))));
    await _settle(t);
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await _settle(t);
    expect(_focusUnder(t, const Key('a')), isTrue, reason: 'поле поиска пропущено (иначе на ТВ поднялась бы экранная клавиатура)');
    await t.sendKeyEvent(LogicalKeyboardKey.arrowDown);
    await t.pump();
    expect(_focusUnder(t, const Key('b')), isTrue);
  });

  testWidgets('всплывающее меню: фокус внутри меню, Enter выбирает пункт', (t) async {
    String? picked;
    await t.pumpWidget(_app(Scaffold(
      body: Center(
        child: PopupMenuButton<String>(
          key: const Key('menu'),
          onSelected: (v) => picked = v,
          itemBuilder: (_) => const [PopupMenuItem(value: 'one', child: Text('Один')), PopupMenuItem(value: 'two', child: Text('Два'))],
        ),
      ),
    )));
    await _settle(t);
    await t.sendKeyEvent(LogicalKeyboardKey.arrowDown); // пока ничего не в фокусе, первая стрелка берёт первый элемент
    await t.pump();
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await _settle(t);
    expect(find.text('Один'), findsOneWidget);
    final f = FocusManager.instance.primaryFocus;
    expect(f?.context?.findAncestorWidgetOfExactType<PopupMenuItem<String>>(), isNotNull, reason: 'фокус на пункте меню');
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await _settle(t);
    expect(picked, isNotNull);
  });

  testWidgets('потерянный фокус возвращается: элемент исчез при пересборке', (t) async {
    final show = ValueNotifier(true);
    await t.pumpWidget(_app(Scaffold(
      body: ValueListenableBuilder<bool>(
        valueListenable: show,
        builder: (_, v, _) => Column(children: [if (v) TextButton(key: const Key('gone'), autofocus: true, onPressed: () {}, child: const Text('Исчезнет')), TextButton(key: const Key('stay'), onPressed: () {}, child: const Text('Остаётся'))]),
      ),
    )));
    await _settle(t);
    expect(_focusUnder(t, const Key('gone')), isTrue);
    show.value = false;
    await _settle(t);
    expect(_focusUnder(t, const Key('stay')), isTrue, reason: 'фокус не пропал, пульт не «мёртвый»');
  });

  testWidgets('не ТВ: слой не вмешивается', (t) async {
    TvMode.testValue = false;
    await t.pumpWidget(MaterialApp(builder: (c, child) => tvWrap(child!), home: const Scaffold(body: Center(child: Text('x')))));
    await _settle(t);
    expect(find.byType(TvFocusLayer), findsNothing);
    expect(FocusManager.instance.primaryFocus is FocusScopeNode || FocusManager.instance.primaryFocus == null, isTrue);
  });

  testWidgets('цветовой круг не ловушка: стрелки уходят на обход, правка по Select, второй Select возвращает обход', (t) async {
    Color? got;
    await t.binding.setSurfaceSize(const Size(960, 900));
    addTearDown(() => t.binding.setSurfaceSize(null));
    await t.pumpWidget(_app(Scaffold(body: SingleChildScrollView(child: ColorPickerPanel(initial: const Color(0xFFFF0000), onChanged: (c) => got = c)))));
    await _settle(t);
    // дойти до круга: ищем фокус на круге обходом вниз/вправо
    bool onWheel() => FocusManager.instance.primaryFocus?.context?.findAncestorWidgetOfExactType<Semantics>()?.properties.label?.startsWith('Цветовой круг') ?? false;
    for (var i = 0; i < 30 && !onWheel(); i++) {
      await t.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await t.pump();
    }
    expect(onWheel(), isTrue, reason: 'круг достижим обходом');
    final before = got;
    await t.sendKeyEvent(LogicalKeyboardKey.arrowRight);
    await t.pump();
    expect(got, before, reason: 'вне режима правки стрелка не меняет цвет');
    // выход из круга стрелкой вниз/вправо должен быть возможен
    var left = false;
    for (final k in [LogicalKeyboardKey.arrowDown, LogicalKeyboardKey.arrowUp, LogicalKeyboardKey.arrowRight, LogicalKeyboardKey.arrowLeft]) {
      await t.sendKeyEvent(k);
      await t.pump();
      if (!onWheel()) {
        left = true;
        break;
      }
    }
    expect(left, isTrue, reason: 'из круга можно выйти D-Pad');
    // обратно на круг и в режим правки
    for (var i = 0; i < 40 && !onWheel(); i++) {
      await t.sendKeyEvent(LogicalKeyboardKey.arrowUp);
      await t.pump();
    }
    expect(onWheel(), isTrue);
    await t.sendKeyEvent(LogicalKeyboardKey.select);
    await t.pump();
    expect(find.byKey(const Key('wheel-tv-hint')), findsOneWidget);
    await t.sendKeyEvent(LogicalKeyboardKey.arrowRight);
    await t.pump();
    expect(got, isNot(before), reason: 'в режиме правки стрелка меняет оттенок');
    await t.sendKeyEvent(LogicalKeyboardKey.select);
    await t.pump();
    final h = got;
    await t.sendKeyEvent(LogicalKeyboardKey.arrowRight);
    await t.pump();
    expect(got, h, reason: 'после второго Select правка выключена');
  });

  group('настоящие диалоги приложения', () {
    final cases = <String, Future<Object?> Function(BuildContext)>{
      'QR-код': (c) => showQrDialog(c, title: 'QR', link: 'vless://u@h.example:443#x', secret: true),
      'без службы': (c) => showNoServiceDialog(c),
      'выбор цвета': (c) => showColorPickerDialog(c, initial: const Color(0xFF3F7DE0)),
    };
    cases.forEach((name, open) {
      testWidgets(name, (t) async {
        await t.binding.setSurfaceSize(const Size(960, 800));
        addTearDown(() => t.binding.setSurfaceSize(null));
        await t.pumpWidget(_app(_Host(open: open)));
        await _settle(t);
        await t.sendKeyEvent(LogicalKeyboardKey.enter);
        await _settle(t);
        bool inDialog() => FocusManager.instance.primaryFocus?.context?.findAncestorWidgetOfExactType<AlertDialog>() != null;
        expect(inDialog(), isTrue, reason: '$name: фокус сразу в диалоге');
        final seen = <FocusNode>{};
        for (var i = 0; i < 40; i++) {
          await t.sendKeyEvent([LogicalKeyboardKey.arrowDown, LogicalKeyboardKey.arrowRight, LogicalKeyboardKey.arrowDown, LogicalKeyboardKey.arrowUp, LogicalKeyboardKey.arrowLeft][i % 5]);
          await t.pump();
          expect(inDialog(), isTrue, reason: '$name: фокус ушёл из диалога на шаге $i');
          seen.add(FocusManager.instance.primaryFocus!);
        }
        expect(seen.length, greaterThan(1), reason: '$name: фокус застрял');
        await t.sendKeyEvent(LogicalKeyboardKey.escape);
        await _settle(t);
        expect(find.byType(AlertDialog), findsNothing, reason: '$name: Esc закрывает');
      });
    });
  });

  group('обход всего приложения: нет ловушек', () {
    Future<(AppModel, FakeApi)> boot(WidgetTester t) async {
      await t.binding.setSurfaceSize(const Size(960, 540));
      addTearDown(() => t.binding.setSurfaceSize(null));
      final api = FakeApi();
      final m = AppModel(api, runner: AliveRunner(api), pollEvery: const Duration(hours: 1));
      await t.pumpWidget(VpnApp(model: m));
      await m.start();
      await _frames(t);
      return (m, api);
    }

    Future<void> end(WidgetTester t, AppModel m) async {
      m.dispose();
      await t.pumpWidget(const SizedBox());
    }

    // 40 нажатий стрелками в разные стороны: фокус всё время на настоящем виджете и успевает побывать на нескольких
    Future<void> sweep(WidgetTester t, String where) async {
      final seen = <FocusNode>{};
      const keys = [LogicalKeyboardKey.arrowDown, LogicalKeyboardKey.arrowDown, LogicalKeyboardKey.arrowRight, LogicalKeyboardKey.arrowDown, LogicalKeyboardKey.arrowLeft, LogicalKeyboardKey.arrowUp];
      for (var i = 0; i < 40; i++) {
        await t.sendKeyEvent(keys[i % keys.length]);
        await t.pump(const Duration(milliseconds: 50));
        final f = FocusManager.instance.primaryFocus;
        expect(f != null && f is! FocusScopeNode, isTrue, reason: '$where: фокус пропал на шаге $i');
        seen.add(f!);
      }
      expect(seen.length, greaterThan(1), reason: '$where: фокус застрял на одном элементе');
    }

    testWidgets('главная', (t) async {
      final (m, _) = await boot(t);
      await sweep(t, 'главная');
      await end(t, m);
    });

    for (final tab in ['Узлы', 'Монитор', 'Настройки']) {
      testWidgets(tab, (t) async {
        final (m, _) = await boot(t);
        await t.tap(find.text(tab).first);
        await _frames(t);
        await sweep(t, tab);
        await end(t, m);
      });
    }
  });
}
