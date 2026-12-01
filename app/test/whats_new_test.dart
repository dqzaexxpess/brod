import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/prefs.dart';
import 'package:brod/src/whats_new.dart';

class _Api implements DaemonApi {
  _Api(this.version, this.upd);
  final String version;
  UpdateDto upd;

  @override
  Future<UpdateDto> update() async => upd;

  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

AppModel _model(String v, UpdateDto u) {
  final m = AppModel(_Api(v, u), pollEvery: const Duration(hours: 1));
  m.status = DaemonStatus(version: v, nodes: 0, present: 0, degraded: false);
  return m;
}

void main() {
  test('сравнение версий', () {
    expect(compareVersions('0.4.9', '0.4.8') > 0, true);
    expect(compareVersions('0.10.0', '0.9.0') > 0, true);
    expect(compareVersions('v0.4.8+46', '0.4.8'), 0);
    expect(compareVersions('0.5', '0.5.0'), 0);
    expect(compareVersions('0.4.8-rc1', '0.4.8'), 0);
    expect(compareVersions('0.4.7', '0.4.8') < 0, true);
  });

  test('план: первый запуск, та же версия, понижение, выключено — окна нет', () {
    expect(planWhatsNew(last: '', current: '0.4.8', enabled: true), isNull);
    expect(planWhatsNew(last: '0.4.8', current: '0.4.8', enabled: true), isNull);
    expect(planWhatsNew(last: '0.5.0', current: '0.4.8', enabled: true), isNull);
    expect(planWhatsNew(last: '0.4.7', current: '0.4.8', enabled: false), isNull);
    expect(planWhatsNew(last: '0.4.7', current: '', enabled: true), isNull);
  });

  test('план: заметки только для установленной версии', () {
    final a = planWhatsNew(last: '0.4.7', current: '0.4.8', enabled: true, notesVersion: '0.4.8', notes: ' что-то новое \n');
    expect(a!.notes, 'что-то новое');
    final b = planWhatsNew(last: '0.4.7', current: '0.4.8', enabled: true, notesVersion: '0.4.9', notes: 'чужие');
    expect(b, isNotNull);
    expect(b!.notes, isEmpty, reason: 'заметки другой версии не показываем');
  });

  test('checkWhatsNew: сквозной сценарий через Prefs', () async {
    final dir = Directory.systemTemp.createTempSync('wn');
    addTearDown(() => dir.deleteSync(recursive: true));
    final f = File('${dir.path}/app.json');

    // первый запуск: только запоминаем версию
    var p = Prefs.load(f);
    expect(p.showWhatsNew, true, reason: 'по умолчанию включено');
    expect(await checkWhatsNew(_model('0.4.7', const UpdateDto()), p), isNull);
    expect(Prefs.load(f).lastVersion, '0.4.7');

    // обновление стало доступно: заметки сохраняются
    p = Prefs.load(f);
    expect(await checkWhatsNew(_model('0.4.7', const UpdateDto(available: true, app: '0.4.8', notes: 'Новое окно')), p), isNull);
    expect(Prefs.load(f).notesText, 'Новое окно');

    // запуск на новой версии: окно с заметками, один раз
    p = Prefs.load(f);
    final w = await checkWhatsNew(_model('0.4.8', const UpdateDto(current: '0.4.8')), p);
    expect(w!.version, '0.4.8');
    expect(w.notes, 'Новое окно');
    expect(await checkWhatsNew(_model('0.4.8', const UpdateDto()), Prefs.load(f)), isNull, reason: 'повторно не показывается');

    // понижение: тихо, версия запоминается
    p = Prefs.load(f);
    expect(await checkWhatsNew(_model('0.4.5', const UpdateDto()), p), isNull);
    expect(Prefs.load(f).lastVersion, '0.4.5');

    // выключено: окна нет, версия запоминается
    p = Prefs.load(f)..update(showWhatsNew: false);
    expect(await checkWhatsNew(_model('0.5.0', const UpdateDto()), p), isNull);
    expect(Prefs.load(f).lastVersion, '0.5.0');
    expect(Prefs.load(f).showWhatsNew, false);

    // без заметок: краткая форма
    p = Prefs.load(f)..update(showWhatsNew: true);
    final w2 = await checkWhatsNew(_model('0.5.1', const UpdateDto()), p);
    expect(w2!.notes, isEmpty);
    expect(w2.version, '0.5.1');
  });
}
