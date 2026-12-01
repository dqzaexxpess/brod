import 'package:flutter/material.dart';

/// Режим телевизора (Android TV, управление пультом). Включается при запуске: сборка с --dart-define=BROD_TV=true или система сообщила,
/// что это ТВ (UiModeManager / leanback, см. AndroidCore.isTv). Статический флаг, а не наследуемый виджет: читается из любых экранов без передачи через конструкторы.
class TvMode {
  static const bool _build = bool.fromEnvironment('BROD_TV');
  static bool _detected = false;

  /// Бета-сборка для ТВ (флаг `--dart-define=BROD_BETA=true`, скрипт `build-android-local.sh tv-beta`): метка на главном экране и в строке версии.
  static const bool beta = bool.fromEnvironment('BROD_BETA');

  static bool get enabled => _build || _detected;

  @visibleForTesting
  static set testValue(bool v) => _detected = v;

  static void detected(bool v) => _detected = v;
}

/// Тема под пульт: заметная рамка фокуса у кнопок, крупные цели нажатия, шире поля у списков. Без изменений для телефона и компьютера.
ThemeData applyTvTheme(ThemeData t) {
  final cs = t.colorScheme;
  // рамка фокуса: яркая и толстая, различимая с трёх метров на любом фоне кнопки
  final ring = WidgetStateProperty.resolveWith<BorderSide?>((s) => s.contains(WidgetState.focused) ? BorderSide(color: cs.tertiary, width: 3) : null);
  ButtonStyle style() => ButtonStyle(side: ring, minimumSize: const WidgetStatePropertyAll(Size(88, 56)), padding: const WidgetStatePropertyAll(EdgeInsets.symmetric(horizontal: 24)));
  return t.copyWith(
    focusColor: cs.primary.withValues(alpha: 0.30),
    filledButtonTheme: FilledButtonThemeData(style: style()),
    outlinedButtonTheme: OutlinedButtonThemeData(style: style()),
    textButtonTheme: TextButtonThemeData(style: style()),
    iconButtonTheme: IconButtonThemeData(style: ButtonStyle(side: ring, minimumSize: const WidgetStatePropertyAll(Size(56, 56)))),
    materialTapTargetSize: MaterialTapTargetSize.padded,
    visualDensity: VisualDensity.standard,
    inputDecorationTheme: t.inputDecorationTheme.copyWith(focusedBorder: OutlineInputBorder(borderRadius: BorderRadius.circular(12), borderSide: BorderSide(color: cs.tertiary, width: 3))),
    listTileTheme: const ListTileThemeData(contentPadding: EdgeInsets.symmetric(horizontal: 24, vertical: 6), minVerticalPadding: 10),
  );
}

/// Рамка вокруг элемента, пока в нём (или внутри) находится фокус: у круглой кнопки включения заливка совпадает с цветом подсветки, и обычного наложения не видно.
class TvFocusRing extends StatefulWidget {
  const TvFocusRing({super.key, required this.child, this.shape = BoxShape.circle, this.radius = 16, this.padding = 4});

  final Widget child;
  final BoxShape shape;
  final double radius;
  final double padding;

  @override
  State<TvFocusRing> createState() => _TvFocusRingState();
}

class _TvFocusRingState extends State<TvFocusRing> {
  bool _focus = false;

  @override
  Widget build(BuildContext context) {
    if (!TvMode.enabled) return widget.child;
    final c = Theme.of(context).colorScheme.tertiary;
    return Focus(
      canRequestFocus: false,
      skipTraversal: true,
      onFocusChange: (f) => setState(() => _focus = f),
      child: Container(
        key: const Key('tv-focus-ring'),
        padding: EdgeInsets.all(widget.padding),
        decoration: BoxDecoration(
          shape: widget.shape,
          borderRadius: widget.shape == BoxShape.circle ? null : BorderRadius.circular(widget.radius),
          border: Border.all(color: _focus ? c : Colors.transparent, width: 4),
        ),
        child: widget.child,
      ),
    );
  }
}
