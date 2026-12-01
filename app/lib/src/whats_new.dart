import 'package:flutter/material.dart';

import 'model.dart';
import 'prefs.dart';

/// Числовые части версии «v0.4.8+46», «0.5.0-rc1» → [0, 4, 8]; без числа — пусто.
List<int> _versionParts(String v) {
  var t = v.trim();
  if (t.startsWith('v') || t.startsWith('V')) t = t.substring(1);
  t = t.split(RegExp(r'[+-]')).first;
  final parts = <int>[];
  for (final p in t.split('.')) {
    final n = int.tryParse(p);
    if (n == null) return parts;
    parts.add(n);
  }
  return parts;
}

/// Сравнение версий по числовым частям: <0, 0, >0. Суффиксы сборки и пререлиза не учитываются.
int compareVersions(String a, String b) {
  final x = _versionParts(a), y = _versionParts(b);
  for (var i = 0; i < (x.length > y.length ? x.length : y.length); i++) {
    final d = (i < x.length ? x[i] : 0) - (i < y.length ? y[i] : 0);
    if (d != 0) return d;
  }
  return 0;
}

/// Что показать в окне «Что нового»: версия и заметки (пусто — только «Brod обновлён до X»).
class WhatsNew {
  const WhatsNew(this.version, this.notes);
  final String version;
  final String notes;
}

/// Решение при запуске: показывать ли «Что нового». Версию в Prefs запоминает вызывающий (всегда, даже если окно не нужно).
/// Нет: первый запуск (прошлой версии нет), та же версия, понижение, выключено в настройках, текущая версия неизвестна.
WhatsNew? planWhatsNew({required String last, required String current, required bool enabled, String notesVersion = '', String notes = ''}) {
  if (!enabled || current.isEmpty || last.isEmpty) return null;
  if (compareVersions(current, last) <= 0) return null;
  final have = notesVersion.isNotEmpty && compareVersions(notesVersion, current) == 0;
  return WhatsNew(current, have ? notes.trim() : '');
}

/// Один раз за запуск: сохраняет заметки доступного обновления, сверяет версию с прошлым запуском, запоминает текущую.
/// Возвращает то, что надо показать, или null.
Future<WhatsNew?> checkWhatsNew(AppModel m, Prefs p) async {
  await m.loadUpdate(); // ошибки глотает: старое ядро без обновлений просто не даст заметок
  final u = m.updateInfo;
  final current = m.status?.version.isNotEmpty == true ? m.status!.version : (u?.current ?? '');
  if (current.isEmpty) return null;
  if (u != null && u.available && u.app.isNotEmpty && u.notes.trim().isNotEmpty) p.rememberNotes(u.app, u.notes);
  final plan = planWhatsNew(last: p.lastVersion, current: current, enabled: p.showWhatsNew, notesVersion: p.notesVersion, notes: p.notesText);
  if (p.lastVersion != current) p.update(lastVersion: current);
  return plan;
}

Future<void> showWhatsNewDialog(BuildContext context, WhatsNew w) => showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(w.notes.isEmpty ? 'Brod обновлён' : 'Что нового в ${w.version}'),
        content: SingleChildScrollView(child: SelectableText(w.notes.isEmpty ? 'Brod обновлён до ${w.version}.' : w.notes)),
        actions: [FilledButton(onPressed: () => Navigator.pop(ctx), child: const Text('Понятно'))],
      ),
    );
