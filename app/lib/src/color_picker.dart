import 'dart:async';
import 'dart:math' as math;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'prefs.dart';
import 'tv_mode.dart';

// ---- чистая арифметика цвета (без виджетов, покрыта юнит-тестами) ----

/// «#RRGGBB» заглавными, без прозрачности.
String colorToHex(Color c) => '#${(c.toARGB32() & 0xFFFFFF).toRadixString(16).padLeft(6, '0').toUpperCase()}';

/// Относительная яркость по WCAG 2.x (0 — чёрный, 1 — белый).
double relativeLuminance(Color c) {
  double lin(double v) => v <= 0.03928 ? v / 12.92 : math.pow((v + 0.055) / 1.055, 2.4).toDouble();
  return 0.2126 * lin(c.r) + 0.7152 * lin(c.g) + 0.0722 * lin(c.b);
}

/// Отношение контраста по WCAG, от 1 до 21.
double contrastRatio(Color a, Color b) {
  final la = relativeLuminance(a), lb = relativeLuminance(b);
  final hi = math.max(la, lb), lo = math.min(la, lb);
  return (hi + 0.05) / (lo + 0.05);
}

/// Чёрный или белый, что читается на данном фоне лучше (для галочек и подписей на цветных кружках).
Color onColor(Color bg) => contrastRatio(bg, Colors.white) >= contrastRatio(bg, Colors.black) ? Colors.white : Colors.black;

/// Один непройденный порог контраста.
class ContrastIssue {
  const ContrastIssue(this.what, this.ratio, this.needed);
  final String what;
  final double ratio;
  final double needed;
  String get text => '$what: ${ratio.toStringAsFixed(1)}:1, нужно не меньше ${needed.toStringAsFixed(needed == needed.roundToDouble() ? 0 : 1)}:1';
}

/// Проверка акцента так, как приложение его использует: из него строится схема (ColorScheme.fromSeed).
/// Графика (сам цвет и заливка кнопки на фоне) — порог 3:1, текст на кнопке — 4.5:1.
List<ContrastIssue> accentIssues(Color seed, Brightness b) {
  final cs = ColorScheme.fromSeed(seedColor: seed, brightness: b);
  final out = <ContrastIssue>[];
  void check(String what, Color fg, Color bg, double need) {
    final r = contrastRatio(fg, bg);
    if (r < need) out.add(ContrastIssue(what, r, need));
  }

  check('цвет на фоне', seed, cs.surface, 3);
  check('кнопка на фоне', cs.primary, cs.surface, 3);
  check('текст на кнопке', cs.onPrimary, cs.primary, 4.5);
  return out;
}

/// Сколько раз считался подбор читаемого цвета (для теста: подбор тяжёлый и не должен идти на каждый кадр).
@visibleForTesting
int suggestReadableCalls = 0;

/// Пауза после последнего движения, через которую считается подбор «ближайшего читаемого».
const suggestDebounce = Duration(milliseconds: 250);

/// Ближайший по HSV вариант без замечаний (сдвиг яркости и насыщенности, оттенок тот же); null — нечего предложить или и так всё в порядке.
Color? suggestReadable(Color seed, Brightness b) {
  suggestReadableCalls++;
  if (accentIssues(seed, b).isEmpty) return null;
  final h = HSVColor.fromColor(seed);
  Color? best;
  var bestDist = double.infinity;
  for (var i = -50; i <= 50; i++) {
    for (var j = -12; j <= 12; j++) {
      final dv = i * 0.02, ds = j * 0.05;
      final v = h.value + dv, s = h.saturation + ds;
      if (v < 0 || v > 1 || s < 0 || s > 1) continue;
      final d = dv * dv + ds * ds * 0.5;
      if (d >= bestDist) continue;
      final c = h.withValue(v).withSaturation(s).toColor();
      if (accentIssues(c, b).isEmpty) {
        best = c;
        bestDist = d;
      }
    }
  }
  return best;
}

/// Готовые цвета сетки: акценты приложения и несколько нейтральных.
const pickerSwatches = <int>[
  0xFF2E8B7A, 0xFF3F7DE0, 0xFF7C5CE0, 0xFFE0803F, 0xFFD9527A, 0xFF607080, 0xFFD64545, 0xFF3E9B4F, 0xFF8DB63C, 0xFFE0A33F, 0xFF29A3C7, 0xFF4A55B8, 0xFF9B2D4E, 0xFF4CC3A0, //
  0xFF1E1E1E, 0xFF9E9E9E, 0xFFFFFFFF, 0xFF5D4037,
];

// ---- виджеты ----

/// Выбор цвета: круг (оттенок, насыщенность), ползунок яркости, сетка готовых цветов, поле HEX.
/// [onChanged] получает цвет, либо null, пока HEX в поле не разобрался.
class ColorPickerPanel extends StatefulWidget {
  const ColorPickerPanel({super.key, required this.initial, required this.onChanged, this.checkContrast = true});
  final Color initial;
  final ValueChanged<Color?> onChanged;
  final bool checkContrast;

  @override
  State<ColorPickerPanel> createState() => _ColorPickerPanelState();
}

class _ColorPickerPanelState extends State<ColorPickerPanel> {
  late HSVColor _hsv = HSVColor.fromColor(widget.initial);
  late final TextEditingController _hex = TextEditingController(text: colorToHex(widget.initial));

  Color get _color => _hsv.toColor();

  // Кэш проверки контраста. build вызывается на каждый кадр перетаскивания, а подбор suggestReadable — это ~2500 вызовов
  // ColorScheme.fromSeed (по одному на проверку кандидата): раньше он шёл прямо в build и интерфейс подвисал, пока висело предупреждение.
  // Теперь замечания считаются один раз на пару (цвет, яркость темы), а подбор — один раз после паузы в движении.
  int? _issuesKey;
  List<ContrastIssue> _issues = const [];
  int? _fixKey;
  Color? _fix;
  Timer? _fixTimer;

  List<ContrastIssue> _issuesFor(Color c, Brightness b) {
    final key = c.toARGB32() * 2 + (b == Brightness.dark ? 1 : 0);
    if (key != _issuesKey) {
      _issuesKey = key;
      _issues = accentIssues(c, b);
      _fixTimer?.cancel();
      _fixTimer = null;
      if (_issues.isNotEmpty && key != _fixKey) {
        _fixTimer = Timer(suggestDebounce, () {
          _fixTimer = null;
          if (!mounted) return;
          setState(() {
            _fixKey = key;
            _fix = suggestReadable(c, b);
          });
        });
      }
    }
    return _issues;
  }

  @override
  void dispose() {
    _fixTimer?.cancel();
    _hex.dispose();
    super.dispose();
  }

  void _setHsv(HSVColor h) {
    setState(() {
      _hsv = h;
      _hex.value = TextEditingValue(text: colorToHex(_color), selection: const TextSelection.collapsed(offset: 7));
    });
    widget.onChanged(_color);
  }

  /// Серому и чёрному оттенок не определён: оставляем прежний, чтобы круг не дёргался.
  HSVColor _fromColor(Color c) {
    final h = HSVColor.fromColor(c);
    return h.saturation == 0 || h.value == 0 ? h.withHue(_hsv.hue) : h;
  }

  void _onHex(String t) {
    final c = parseHexColor(t);
    setState(() {
      if (c != null) _hsv = _fromColor(c);
    });
    widget.onChanged(c);
  }

  @override
  Widget build(BuildContext context) {
    final cs = Theme.of(context).colorScheme;
    final parsed = parseHexColor(_hex.text);
    final b = Theme.of(context).brightness;
    final issues = widget.checkContrast && parsed != null ? _issuesFor(parsed, b) : const <ContrastIssue>[];
    final fix = issues.isEmpty || _fixKey != _issuesKey ? null : _fix;
    return Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      Center(child: SizedBox(width: 220, height: 220, child: _Wheel(hsv: _hsv, onChanged: _setHsv))),
      const SizedBox(height: 8),
      Row(children: [
        Icon(Icons.brightness_6_outlined, size: 20, color: cs.onSurfaceVariant),
        Expanded(
          child: Slider(
            value: _hsv.value,
            semanticFormatterCallback: (v) => 'Яркость ${(v * 100).round()} процентов',
            onChanged: (v) => _setHsv(_hsv.withValue(v)),
          ),
        ),
      ]),
      Wrap(spacing: 6, runSpacing: 6, alignment: WrapAlignment.center, children: [
        for (final s in pickerSwatches)
          Semantics(
            button: true,
            selected: parsed?.toARGB32() == s,
            label: colorToHex(Color(s)),
            child: InkWell(
              customBorder: const CircleBorder(),
              onTap: () => _setHsv(_fromColor(Color(s))),
              child: Container(
                width: 30,
                height: 30,
                decoration: BoxDecoration(shape: BoxShape.circle, color: Color(s), border: Border.all(color: parsed?.toARGB32() == s ? cs.onSurface : cs.outlineVariant, width: parsed?.toARGB32() == s ? 3 : 1)),
              ),
            ),
          ),
      ]),
      const SizedBox(height: 12),
      Row(children: [
        Container(width: 40, height: 40, decoration: BoxDecoration(shape: BoxShape.circle, color: parsed ?? Colors.transparent, border: Border.all(color: cs.outline))),
        const SizedBox(width: 12),
        Expanded(
          child: TextField(
            controller: _hex,
            maxLength: 7,
            inputFormatters: [FilteringTextInputFormatter.allow(RegExp(r'[#0-9a-fA-F]'))],
            decoration: InputDecoration(labelText: 'HEX, например #3F7DE0', errorText: _hex.text.isNotEmpty && parsed == null ? 'Нужно шесть цифр или букв a–f' : null, counterText: '', isDense: true),
            onChanged: _onHex,
          ),
        ),
      ]),
      if (issues.isNotEmpty) ...[
        const SizedBox(height: 12),
        Container(
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(color: cs.errorContainer, borderRadius: BorderRadius.circular(12)),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Row(children: [
              Icon(Icons.warning_amber_rounded, size: 20, color: cs.onErrorContainer),
              const SizedBox(width: 8),
              Expanded(child: Text('Плохо читается в этой теме', style: TextStyle(fontWeight: FontWeight.w600, color: cs.onErrorContainer))),
            ]),
            for (final i in issues) Padding(padding: const EdgeInsets.only(top: 4), child: Text(i.text, style: TextStyle(fontSize: 12, color: cs.onErrorContainer))),
            const SizedBox(height: 4),
            Text('Это только предупреждение: цвет можно применить как есть.', style: TextStyle(fontSize: 12, color: cs.onErrorContainer)),
            if (fix != null)
              Align(
                alignment: Alignment.centerLeft,
                child: TextButton.icon(
                  onPressed: () => _setHsv(_fromColor(fix)),
                  icon: Container(width: 16, height: 16, decoration: BoxDecoration(shape: BoxShape.circle, color: fix, border: Border.all(color: cs.onErrorContainer))),
                  label: Text('Взять ближайший читаемый ${colorToHex(fix)}'),
                ),
              ),
          ]),
        ),
      ],
    ]);
  }
}

/// Круг: угол — оттенок, расстояние от центра — насыщенность. Палец, мышь и стрелки (←→ оттенок, ↑↓ насыщенность, Shift — крупнее шаг).
/// На ТВ стрелки пульта нужны для обхода экрана, поэтому круг забирает их, только пока включён «режим правки»: Select/Enter включает и выключает,
/// уход фокуса выключает. Иначе круг был бы ловушкой фокуса.
class _Wheel extends StatefulWidget {
  const _Wheel({required this.hsv, required this.onChanged});
  final HSVColor hsv;
  final ValueChanged<HSVColor> onChanged;

  @override
  State<_Wheel> createState() => _WheelState();
}

class _WheelState extends State<_Wheel> {
  bool _editing = false;

  HSVColor get hsv => widget.hsv;

  void _at(Offset p, Size size) {
    final d = p - size.center(Offset.zero);
    final r = size.shortestSide / 2;
    var hue = math.atan2(d.dy, d.dx) * 180 / math.pi;
    if (hue < 0) hue += 360;
    widget.onChanged(hsv.withHue(hue % 360).withSaturation((d.distance / r).clamp(0.0, 1.0)));
  }

  KeyEventResult _key(FocusNode n, KeyEvent e) {
    final k = e.logicalKey;
    final tv = TvMode.enabled;
    if (tv && (k == LogicalKeyboardKey.select || k == LogicalKeyboardKey.enter || k == LogicalKeyboardKey.numpadEnter || k == LogicalKeyboardKey.gameButtonA)) {
      if (e is KeyDownEvent) setState(() => _editing = !_editing);
      return KeyEventResult.handled;
    }
    if (tv && !_editing) return KeyEventResult.ignored; // не в режиме правки стрелки идут на обход экрана
    if (e is KeyUpEvent) return KeyEventResult.ignored;
    final big = HardwareKeyboard.instance.isShiftPressed;
    final dh = big ? 10.0 : 2.0, ds = big ? 0.1 : 0.02;
    if (k == LogicalKeyboardKey.arrowRight) {
      widget.onChanged(hsv.withHue((hsv.hue + dh) % 360));
    } else if (k == LogicalKeyboardKey.arrowLeft) {
      widget.onChanged(hsv.withHue((hsv.hue - dh + 360) % 360));
    } else if (k == LogicalKeyboardKey.arrowUp) {
      widget.onChanged(hsv.withSaturation((hsv.saturation + ds).clamp(0.0, 1.0)));
    } else if (k == LogicalKeyboardKey.arrowDown) {
      widget.onChanged(hsv.withSaturation((hsv.saturation - ds).clamp(0.0, 1.0)));
    } else {
      return KeyEventResult.ignored;
    }
    return KeyEventResult.handled;
  }

  @override
  Widget build(BuildContext context) {
    final cs = Theme.of(context).colorScheme;
    return Semantics(
      label: 'Цветовой круг: оттенок ${hsv.hue.round()} градусов, насыщенность ${(hsv.saturation * 100).round()} процентов. Стрелки меняют цвет',
      child: Focus(
        onKeyEvent: _key,
        onFocusChange: (f) {
          if (!f && _editing) setState(() => _editing = false);
        },
        child: Builder(builder: (ctx) {
          final focused = Focus.of(ctx).hasFocus;
          return LayoutBuilder(builder: (ctx, bc) {
            final size = Size(bc.maxWidth, bc.maxHeight);
            return GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTapDown: (d) {
                Focus.of(ctx).requestFocus();
                _at(d.localPosition, size);
              },
              onPanStart: (d) => _at(d.localPosition, size),
              onPanUpdate: (d) => _at(d.localPosition, size),
              child: MouseRegion(
                cursor: SystemMouseCursors.precise,
                child: Stack(alignment: Alignment.bottomCenter, children: [
                  Positioned.fill(child: CustomPaint(size: size, painter: _WheelPainter(hsv, focused ? (_editing ? cs.tertiary : cs.primary) : cs.outlineVariant, focused))),
                  if (TvMode.enabled && focused)
                    Container(
                      key: const Key('wheel-tv-hint'),
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                      decoration: BoxDecoration(color: cs.surface.withValues(alpha: 0.85), borderRadius: BorderRadius.circular(8)),
                      child: Text(_editing ? 'OK — закончить правку' : 'OK — менять цвет стрелками', style: Theme.of(ctx).textTheme.labelMedium),
                    ),
                ]),
              ),
            );
          });
        }),
      ),
    );
  }
}

class _WheelPainter extends CustomPainter {
  _WheelPainter(this.hsv, this.ringColor, this.focused);
  final HSVColor hsv;
  final Color ringColor;
  final bool focused;

  @override
  void paint(Canvas canvas, Size size) {
    final c = size.center(Offset.zero);
    final r = size.shortestSide / 2 - 2;
    final rect = Rect.fromCircle(center: c, radius: r);
    canvas.drawCircle(c, r, Paint()..shader = SweepGradient(colors: [for (var i = 0; i <= 360; i += 30) HSVColor.fromAHSV(1, i.toDouble(), 1, 1).toColor()]).createShader(rect));
    canvas.drawCircle(c, r, Paint()..shader = const RadialGradient(colors: [Colors.white, Color(0x00FFFFFF)]).createShader(rect));
    canvas.drawCircle(c, r, Paint()..color = Colors.black.withValues(alpha: 1 - hsv.value)); // яркость затемняет весь круг
    canvas.drawCircle(c, r, Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = focused ? 3 : 1
      ..color = ringColor);
    final a = hsv.hue * math.pi / 180;
    final m = c + Offset(math.cos(a), math.sin(a)) * (hsv.saturation * r);
    canvas.drawCircle(m, 10, Paint()..color = hsv.toColor());
    canvas.drawCircle(m, 10, Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = 3
      ..color = Colors.white);
    canvas.drawCircle(m, 11.5, Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1
      ..color = Colors.black54);
  }

  @override
  bool shouldRepaint(_WheelPainter o) => o.hsv != hsv || o.ringColor != ringColor || o.focused != focused;
}

/// Окно «Свой цвет». Возвращает выбранный цвет или null (отмена).
Future<Color?> showColorPickerDialog(BuildContext context, {required Color initial}) {
  Color? current = initial;
  return showDialog<Color>(
    context: context,
    builder: (ctx) => StatefulBuilder(
      builder: (ctx, setS) => AlertDialog(
        title: const Text('Свой цвет'),
        content: SizedBox(width: 320, child: SingleChildScrollView(child: ColorPickerPanel(initial: initial, onChanged: (c) => setS(() => current = c)))),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Отмена')),
          FilledButton(onPressed: current == null ? null : () => Navigator.pop(ctx, current), child: const Text('Применить')),
        ],
      ),
    ),
  );
}
