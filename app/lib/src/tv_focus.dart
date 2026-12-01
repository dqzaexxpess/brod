import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'tv_mode.dart';

/// Общий слой фокуса для режима ТВ (пульт, D-Pad). Вместо правки каждого диалога и экрана:
///  1. следит за стеком маршрутов (диалоги, меню, нижние листы, страницы) и после открытия ставит фокус на первое действие;
///  2. возвращает фокус, если он «потерялся» (элемент исчез при пересборке списка, закрылся диалог без запомненного элемента);
///  3. рисует поверх всего приложения рамку вокруг элемента в фокусе (для любого виджета: переключатель, плитка, поле, свой InkWell);
///  4. «Назад» с геймпада и Esc на USB-клавиатуре ведёт себя как системное «Назад» (закрывает диалог или страницу).
/// Системная кнопка «Назад» пульта идёт обычным путём (pop маршрута), Enter/Select — стандартными Shortcuts Flutter (ActivateIntent).
/// В режиме телефона и компьютера не подключается.
class TvFocus {
  TvFocus._();

  /// Единственный наблюдатель: приложение одно, у MaterialApp один Navigator.
  static final TvFocusObserver observer = TvFocusObserver();
}

/// Следит за стеком маршрутов, чтобы знать верхний: с него начинается обход пультом.
class TvFocusObserver extends NavigatorObserver {
  final List<Route<dynamic>> _stack = [];

  @override
  void didPush(Route<dynamic> route, Route<dynamic>? previousRoute) {
    if (previousRoute == null) _stack.clear(); // первый маршрут нового Navigator: остатки прежнего (тесты, перезапуск) не нужны
    _stack.add(route);
  }

  @override
  void didPop(Route<dynamic> route, Route<dynamic>? previousRoute) => _stack.remove(route);

  @override
  void didRemove(Route<dynamic> route, Route<dynamic>? previousRoute) => _stack.remove(route);

  @override
  void didReplace({Route<dynamic>? newRoute, Route<dynamic>? oldRoute}) {
    final i = oldRoute == null ? -1 : _stack.indexOf(oldRoute);
    if (i >= 0) {
      _stack.removeAt(i);
      if (newRoute != null) _stack.insert(i, newRoute);
    } else if (newRoute != null) {
      _stack.add(newRoute);
    }
  }

  /// Верхний активный маршрут с областью фокуса.
  ModalRoute<dynamic>? get topRoute {
    for (final r in _stack.reversed) {
      if (r is ModalRoute && r.isActive) return r;
    }
    return null;
  }

  /// Узел-область верхнего маршрута, если он уже построен.
  FocusScopeNode? get topScope {
    final c = topRoute?.subtreeContext; // внутри маршрута: ближайшая область фокуса — его собственная
    if (c == null || !c.mounted) return null;
    return FocusScope.of(c);
  }

  @visibleForTesting
  void reset() => _stack.clear();
}

/// Есть ли у приложения настоящий фокус (на виджете), а не только на области маршрута.
bool _hasRealFocus() {
  final n = FocusManager.instance.primaryFocus;
  return n != null && n is! FocusScopeNode && n.context != null && n.context!.mounted;
}

// Поле ввода: узел фокуса лежит внутри EditableText (виджет у узла — служебный Focus, поэтому ищем предка).
EditableTextState? _editable(FocusNode n) => n.context?.findAncestorStateOfType<EditableTextState>();

bool _isTextInput(FocusNode n) => _editable(n) != null;

bool _inAppBar(FocusNode n) => n.context?.findAncestorWidgetOfExactType<AppBar>() != null;

/// Первый элемент для фокуса в области: пропускает кнопку «назад» в AppBar (на пульте есть системное «Назад») и поля ввода (иначе при
/// возврате на экран сразу поднималась бы экранная клавиатура). Если больше ничего нет, берёт поле или AppBar.
FocusNode? tvFirstFocus(FocusScopeNode scope) {
  FocusNode? text, bar;
  for (final n in scope.traversalDescendants) {
    if (!n.canRequestFocus || n.skipTraversal || n.context == null) continue;
    if (_isTextInput(n)) {
      text ??= n;
    } else if (_inAppBar(n)) {
      bar ??= n;
    } else {
      return n;
    }
  }
  return text ?? bar;
}

class _TvBackIntent extends Intent {
  const _TvBackIntent();
}

/// Оборачивает приложение (в MaterialApp.builder): ловит потерю фокуса и рисует рамку.
class TvFocusLayer extends StatefulWidget {
  const TvFocusLayer({super.key, required this.child});

  final Widget child;

  @override
  State<TvFocusLayer> createState() => _TvFocusLayerState();
}

class _TvFocusLayerState extends State<TvFocusLayer> {
  final _stack = GlobalKey();
  Rect? _ring; // в координатах этого слоя
  int _lost = 0; // подряд кадров без настоящего фокуса после потери
  bool _hadReal = false; // фокус на виджете уже бывал: его потеря — повод вернуть
  bool _pending = false; // потеря или смена маршрута замечены, ждём пару кадров
  Route<dynamic>? _lastTop;

  @override
  void initState() {
    super.initState();
    // обработчик клавиатуры системы срабатывает раньше обхода по дереву: собственные Shortcuts у Slider ближе к виджету в фокусе, чем этот слой
    HardwareKeyboard.instance.addHandler(_verticalArrows);
    _arm();
  }

  @override
  void dispose() {
    HardwareKeyboard.instance.removeHandler(_verticalArrows);
    super.dispose();
  }

  // Проверка после каждого кадра (обратный вызов после кадра сам кадр не заказывает: без анимаций и ввода цикл не крутится вхолостую).
  void _arm() => WidgetsBinding.instance.addPostFrameCallback(_tick);

  void _tick(Duration _) {
    if (!mounted) return;
    _rescue();
    final r = _focusRect();
    if (r != _ring) setState(() => _ring = r);
    _arm();
  }

  // Возвращаем фокус только после потери (элемент исчез) или смены верхнего маршрута (диалог, меню, возврат). Первый фокус экрана не трогаем: его ставит
  // сам экран через autofocus, а чужой фокус, поставленный раньше времени, этот autofocus отменил бы.
  void _rescue() {
    final top = TvFocus.observer.topRoute;
    final changed = _lastTop != null && top != _lastTop;
    _lastTop = top;
    if (_hasRealFocus()) {
      _hadReal = true;
      _pending = false;
      _lost = 0;
      return;
    }
    if (_hadReal || changed) _pending = true;
    _hadReal = false;
    if (!_pending) return;
    // фокус часто ставится в этот же кадр (autofocus виджетов нового маршрута): первый кадр без него ждём, действуем на втором
    if (++_lost < 2) {
      WidgetsBinding.instance.ensureVisualUpdate();
      return;
    }
    _lost = 0;
    _pending = false;
    final scope = TvFocus.observer.topScope;
    if (scope == null) return;
    tvFirstFocus(scope)?.requestFocus();
  }

  Rect? _focusRect() {
    if (!_hasRealFocus()) return null;
    final box = _stack.currentContext?.findRenderObject();
    if (box is! RenderBox || !box.hasSize) return null;
    try {
      final g = FocusManager.instance.primaryFocus!.rect;
      final a = box.globalToLocal(g.topLeft), b = box.globalToLocal(g.bottomRight);
      final r = Rect.fromPoints(a, b);
      if (r.isEmpty || r.width * r.height > box.size.width * box.size.height * 0.9) return null; // сам экран рамкой не обводим
      return r.inflate(3);
    } catch (_) {
      return null; // узел ушёл из дерева между проверкой и чтением
    }
  }

  @override
  Widget build(BuildContext context) {
    final color = Theme.of(context).colorScheme.tertiary;
    return Shortcuts(
      shortcuts: const {
        SingleActivator(LogicalKeyboardKey.escape): _TvBackIntent(),
        SingleActivator(LogicalKeyboardKey.gameButtonB): _TvBackIntent(),
      },
      child: Actions(
        actions: {_TvBackIntent: CallbackAction<_TvBackIntent>(onInvoke: (_) => TvFocus.observer.navigator?.maybePop())},
        child: Stack(key: _stack, children: [
          Positioned.fill(child: widget.child),
          if (_ring != null)
            Positioned.fromRect(
              rect: _ring!,
              child: IgnorePointer(
                child: DecoratedBox(
                  key: const Key('tv-focus-layer-ring'),
                  decoration: BoxDecoration(borderRadius: BorderRadius.circular(12), border: Border.all(color: color, width: 3)),
                ),
              ),
            ),
        ]),
      ),
    );
  }

  // Стрелки вверх и вниз Flutter отдаёт полю ввода (курсор) и ползунку (значение), и фокус D-Pad'ом не уйти: ловушка. Однострочное поле и ползунок
  // отдают их на обход (ползунок меняют влево и вправо); многострочное поле — только когда курсор уже в начале (вверх) или в конце текста (вниз).
  bool _verticalArrows(KeyEvent e) {
    if (e is KeyUpEvent || !mounted) return false;
    final up = e.logicalKey == LogicalKeyboardKey.arrowUp, down = e.logicalKey == LogicalKeyboardKey.arrowDown;
    if (!up && !down) return false;
    final f = FocusManager.instance.primaryFocus;
    final c = f?.context;
    if (f == null || c == null || !c.mounted) return false;
    final ed = _editable(f);
    if (ed != null) {
      if (ed.widget.maxLines != 1) {
        final sel = ed.widget.controller.selection;
        final at = sel.isValid && sel.isCollapsed ? sel.baseOffset : -1;
        if (!(up && at == 0) && !(down && at == ed.widget.controller.text.length)) return false;
      }
    } else if (c.findAncestorWidgetOfExactType<Slider>() == null && c.findAncestorWidgetOfExactType<RangeSlider>() == null) {
      return false;
    }
    f.focusInDirection(up ? TraversalDirection.up : TraversalDirection.down);
    return true;
  }
}

/// Подключает слой в режиме ТВ; иначе возвращает приложение как есть.
Widget tvWrap(Widget child) => TvMode.enabled ? TvFocusLayer(child: child) : child;
