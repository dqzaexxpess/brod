import 'dart:io';
import 'package:flutter_test/flutter_test.dart';
import 'package:brod/src/prefs.dart';

void main() {
  test('ссылка из буфера: после перезапуска (новый Prefs из того же файла) снова не предлагается', () {
    final dir = Directory.systemTemp.createTempSync('brod-clip');
    addTearDown(() => dir.deleteSync(recursive: true));
    final f = File('${dir.path}/prefs.json');
    const link = 'vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls#x';
    final a = Prefs(file: f);
    expect(a.clipWasOffered(link), isFalse);
    a.markClipOffered(link);
    expect(a.clipWasOffered(link), isTrue);
    final b = Prefs.load(f);
    expect(b.clipWasOffered(link), isTrue, reason: 'иначе диалог возвращается после каждого перезапуска приложения');
    expect(b.clipWasOffered('$link-другая'), isFalse);
    expect(f.readAsStringSync(), isNot(contains('example.com')), reason: 'сама ссылка с ключами в файл не пишется');
  });

  test('память о ссылках из буфера ограничена 50 последними', () {
    final p = Prefs();
    for (var i = 0; i < 60; i++) {
      p.markClipOffered('vless://u$i@h:1');
    }
    expect(p.clipSeen.length, 50);
    expect(p.clipWasOffered('vless://u59@h:1'), isTrue);
    expect(p.clipWasOffered('vless://u0@h:1'), isFalse);
  });
}
