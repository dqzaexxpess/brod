// импорт файла .conf (WireGuard / AmneziaWG) в «Мои серверы»: разбор байтов файла, ограничение размера, понятные ошибки без содержимого
// (там приватные ключи), чтение по путям, окно выбора на ПК и кнопка «Выбрать файл» на странице.
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/api.dart';
import 'package:brod/src/conf_import.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/own_page.dart';

const _secret = 'PrivateKey = SECRETKEYSECRETKEYSECRETKEYSECRETKEYSECRE=';
const _conf = '[Interface]\n$_secret\nAddress = 10.0.0.2/32\n\n[Peer]\nPublicKey = abc=\nEndpoint = 203.0.113.7:51820\n';

class _Api implements DaemonApi {
  final calls = <String>[];
  final failFor = <String>{};

  @override
  Future<String> addOwn(String text) async {
    calls.add(text);
    if (failFor.any(text.contains)) throw ApiException(400, 'нет ссылок для добавления');
    return 'Добавлено: 1';
  }

  @override
  Future<List<NodeDto>> nodes({bool alive = false, bool favorites = false, int limit = 300, String source = ''}) async => [];

  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError('${invocation.memberName}');
}

List<int> _utf16(String s, {required bool le, bool bom = true}) {
  final out = <int>[if (bom) ...(le ? [0xFF, 0xFE] : [0xFE, 0xFF])];
  for (final u in s.codeUnits) {
    out.addAll(le ? [u & 0xff, u >> 8] : [u >> 8, u & 0xff]);
  }
  return out;
}

void main() {
  group('decodeConfBytes', () {
    test('обычный UTF-8 и метка порядка байт снимается', () {
      expect(decodeConfBytes(utf8.encode(_conf)), _conf);
      expect(decodeConfBytes([0xEF, 0xBB, 0xBF, ...utf8.encode(_conf)]), _conf);
    });

    test('UTF-16 (Блокнот, PowerShell): LE и BE', () {
      expect(decodeConfBytes(_utf16(_conf, le: true)), _conf);
      expect(decodeConfBytes(_utf16(_conf, le: false)), _conf);
    });

    test('пустой и из одних пробелов файл — понятная ошибка с именем файла', () {
      for (final raw in [<int>[], utf8.encode('  \n\t\n'), [0xEF, 0xBB, 0xBF]]) {
        expect(
          () => decodeConfBytes(raw, name: 'wg0.conf'),
          throwsA(isA<ConfFileException>().having((e) => e.message, 'message', 'wg0.conf: файл пустой')),
        );
      }
    });

    test('больше 1 МБ — ошибка, ровно 1 МБ проходит', () {
      expect(
        () => decodeConfBytes(List.filled(kConfMaxBytes + 1, 0x61), name: 'big.conf'),
        throwsA(isA<ConfFileException>().having((e) => e.message, 'message', contains('больше 1024 КБ'))),
      );
      expect(decodeConfBytes(List.filled(kConfMaxBytes, 0x61)).length, kConfMaxBytes);
    });

    test('бинарный файл и невалидный UTF-8 отклоняются, содержимое в сообщение не попадает', () {
      for (final raw in [
        [0x50, 0x4B, 0x03, 0x04, 0x00, 0x00, ...utf8.encode(_secret)], // как zip: есть нулевые байты
        [...utf8.encode(_secret), 0xFF, 0xC3, 0x28], // битый UTF-8
      ]) {
        try {
          decodeConfBytes(raw, name: 'x.bin');
          fail('должно было бросить');
        } on ConfFileException catch (e) {
          expect(e.message, startsWith('x.bin: не текстовый файл'));
          expect(e.message, isNot(contains('SECRET')));
          expect('$e', isNot(contains('SECRET')));
        }
      }
    });
  });

  group('readConfFiles', () {
    late Directory dir;
    setUp(() => dir = Directory.systemTemp.createTempSync('brod-conf-test'));
    tearDown(() => dir.deleteSync(recursive: true));

    test('читает несколько файлов, имя без каталога', () async {
      final a = File('${dir.path}/a.conf')..writeAsStringSync(_conf);
      final b = File('${dir.path}/b.txt')..writeAsBytesSync([0xEF, 0xBB, 0xBF, ...utf8.encode(_conf)]);
      final r = await readConfFiles([a.path, b.path]);
      expect([for (final f in r) f.name], ['a.conf', 'b.txt']);
      expect([for (final f in r) f.text], [_conf, _conf]);
    });

    test('слишком большой, пустой и несуществующий файл', () async {
      final big = File('${dir.path}/big.conf')..writeAsBytesSync(List.filled(kConfMaxBytes + 1, 0x61));
      final empty = File('${dir.path}/empty.conf')..writeAsStringSync('');
      expect(readConfFiles([big.path]), throwsA(isA<ConfFileException>().having((e) => e.message, 'm', startsWith('big.conf: файл больше'))));
      expect(readConfFiles([empty.path]), throwsA(isA<ConfFileException>().having((e) => e.message, 'm', 'empty.conf: файл пустой')));
      expect(readConfFiles(['${dir.path}/нет.conf']), throwsA(isA<ConfFileException>().having((e) => e.message, 'm', 'нет.conf: не удалось открыть файл')));
    });
  });

  group('окно выбора файла', () {
    test('пути из окна: пустые отбрасываются, отмена даёт пустой список', () async {
      expect(await pickConfPaths(pick: () async => ['/a.conf', null, '', '/b y.conf']), ['/a.conf', '/b y.conf']);
      expect(await pickConfPaths(pick: () async => const []), isEmpty);
    });

    test('сбой окна выбора: понятная ошибка без деталей платформы', () async {
      await expectLater(
        pickConfPaths(pick: () async => throw StateError('нет плагина')),
        throwsA(isA<ConfFileException>().having((e) => e.message, 'm', contains('Вставьте текст'))),
      );
    });
  });

  group('кнопка «Выбрать файл»', () {
    Future<(AppModel, _Api)> open(WidgetTester tester, Future<List<ConfFile>> Function() pick) async {
      final api = _Api();
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      await tester.binding.setSurfaceSize(const Size(900, 1600));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(MaterialApp(home: OwnPage(model: m, pickFiles: pick)));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Добавить сервер'));
      await tester.pumpAndSettle();
      expect(find.text('Выбрать файл (.conf, .txt)'), findsOneWidget);
      await tester.tap(find.text('Выбрать файл (.conf, .txt)'));
      await tester.pumpAndSettle();
      return (m, api);
    }

    testWidgets('содержимое файла уходит в API тем же путём, что вставленный текст', (tester) async {
      final (m, api) = await open(tester, () async => [(name: 'wg0.conf', text: _conf)]);
      expect(api.calls, [_conf]);
      final t = m.takeToast();
      expect(t?.$1, 'Добавлено: 1');
      expect(t?.$2, isFalse);
    });

    testWidgets('несколько файлов: по запросу на файл, итог с именами файлов', (tester) async {
      final (m, api) = await open(tester, () async => [
            (name: 'a.conf', text: _conf),
            (name: 'b.conf', text: '$_conf# b'),
            (name: 'c.conf', text: '$_conf# c'),
          ]);
      expect(api.calls.length, 3);
      expect(m.takeToast()?.$1, 'a.conf: Добавлено: 1\nb.conf: Добавлено: 1\nc.conf: Добавлено: 1');
    });

    testWidgets('отмена выбора ничего не делает', (tester) async {
      final (m, api) = await open(tester, () async => const []);
      expect(api.calls, isEmpty);
      expect(m.takeToast(), isNull);
    });

    testWidgets('ошибка чтения файла показывается как ошибка, в API ничего не уходит', (tester) async {
      final (m, api) = await open(tester, () async => throw const ConfFileException('wg0.conf: файл пустой'));
      expect(api.calls, isEmpty);
      final t = m.takeToast();
      expect(t?.$1, 'wg0.conf: файл пустой');
      expect(t?.$2, isTrue);
    });
  });

  group('AppModel.addOwnFiles', () {
    test('отказ API по одному файлу: остальные добавлены, сообщение с именем файла без содержимого', () async {
      final api = _Api()..failFor.add('BAD');
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      final ok = await m.addOwnFiles([(name: 'a.conf', text: _conf), (name: 'bad.conf', text: 'BAD $_secret')]);
      expect(ok, isTrue);
      final t = m.takeToast()!;
      expect(t.$1, 'a.conf: Добавлено: 1\nbad.conf: нет ссылок для добавления');
      expect(t.$1, isNot(contains('SECRET')));
    });

    test('все файлы отклонены — ошибка, false', () async {
      final api = _Api()..failFor.add('BAD');
      final m = AppModel(api, pollEvery: const Duration(hours: 1));
      expect(await m.addOwnFiles([(name: 'bad.conf', text: 'BAD')]), isFalse);
      final t = m.takeToast()!;
      expect(t.$1, 'bad.conf: нет ссылок для добавления');
      expect(t.$2, isTrue);
    });

    test('сбой системного выбора файла (Android): слишком большой файл — понятная ошибка с именем', () async {
      final m = AppModel(_Api(), pollEvery: const Duration(hours: 1));
      expect(await m.importOwnFromFiles(pick: () async => throw PlatformException(code: 'toobig', message: 'big.conf')), isFalse);
      expect(m.takeToast()?.$1, 'big.conf: файл больше 1024 КБ, это не конфиг');
    });
  });
}
