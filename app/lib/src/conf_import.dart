import 'dart:convert';
import 'dart:io';

import 'package:file_picker/file_picker.dart';

/// Предел размера файла конфига: настоящий .conf весит сотни байт, мегабайт с запасом.
const kConfMaxBytes = 1024 * 1024;

/// Понятная пользователю причина, по которой файл не годится. Текст файла в сообщения не попадает (там приватные ключи).
class ConfFileException implements Exception {
  const ConfFileException(this.message);
  final String message;
  @override
  String toString() => message;
}

/// Прочитанный файл конфига.
typedef ConfFile = ({String name, String text});

String _baseName(String path) {
  final i = path.lastIndexOf(RegExp(r'[\\/]'));
  return i < 0 ? path : path.substring(i + 1);
}

/// Приводит байты файла к тексту: проверяет размер, снимает метку порядка байт, читает UTF-8 и UTF-16 (так сохраняют «Блокнот» и PowerShell).
/// Бросает [ConfFileException] для пустого, слишком большого и нетекстового файла.
String decodeConfBytes(List<int> raw, {String name = 'файл'}) {
  if (raw.length > kConfMaxBytes) throw ConfFileException('$name: файл больше ${kConfMaxBytes ~/ 1024} КБ, это не конфиг');
  String text;
  try {
    if (raw.length >= 2 && ((raw[0] == 0xFF && raw[1] == 0xFE) || (raw[0] == 0xFE && raw[1] == 0xFF))) {
      final le = raw[0] == 0xFF;
      final units = <int>[
        for (var i = 2; i + 1 < raw.length; i += 2) le ? raw[i] | (raw[i + 1] << 8) : raw[i + 1] | (raw[i] << 8),
      ];
      text = String.fromCharCodes(units);
    } else if (raw.length >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF) {
      text = utf8.decode(raw.sublist(3));
    } else {
      text = utf8.decode(raw);
    }
  } on FormatException {
    throw ConfFileException('$name: не текстовый файл (ожидается .conf или .txt в UTF-8)');
  }
  if (text.contains('\u0000')) throw ConfFileException('$name: не текстовый файл (ожидается .conf или .txt в UTF-8)');
  if (text.trim().isEmpty) throw ConfFileException('$name: файл пустой');
  return text;
}

/// Читает файлы по путям; размер проверяется до чтения, чтобы случайный гигабайтный файл не попал в память.
Future<List<ConfFile>> readConfFiles(List<String> paths) async {
  final out = <ConfFile>[];
  for (final p in paths) {
    final name = _baseName(p);
    final f = File(p);
    final int size;
    try {
      size = await f.length();
    } on FileSystemException {
      throw ConfFileException('$name: не удалось открыть файл');
    }
    if (size > kConfMaxBytes) throw ConfFileException('$name: файл больше ${kConfMaxBytes ~/ 1024} КБ, это не конфиг');
    final List<int> bytes;
    try {
      bytes = await f.readAsBytes();
    } on FileSystemException {
      throw ConfFileException('$name: не удалось прочитать файл');
    }
    out.add((name: name, text: decodeConfBytes(bytes, name: name)));
  }
  return out;
}

/// Системное окно выбора файлов (пакет file_picker: на Android системный выбор документов, на Windows окно Проводника, на Linux zenity или
/// kdialog). Возвращает пути (на Android это копия во временном каталоге приложения), пустой список при отмене. Тип файла не ограничивается:
/// на Android у .conf нет известного типа и фильтр по расширению скрыл бы такие файлы; неподходящий файл отклоняет [readConfFiles].
Future<List<String>> pickConfPaths({Future<List<String?>> Function()? pick}) async {
  try {
    final paths = pick != null
        ? await pick()
        : [for (final f in await FilePicker.pickFiles(dialogTitle: 'Файл конфига (.conf, .txt)')) f.path];
    return [for (final p in paths) if (p != null && p.isNotEmpty) p];
  } on Object catch (e) {
    if (e is ConfFileException) rethrow;
    throw const ConfFileException('Не удалось открыть окно выбора файла. Вставьте текст конфига в поле.');
  }
}
