import 'package:flutter/material.dart';

/// Предупреждение: на Windows демон запущен обычным процессом (Brod.exe из распакованного zip без установки), а не службой.
/// Без службы брандмауэр Windows мог заблокировать brodd.exe, и туннель поднимется, но трафик не пойдёт.
/// true — «Подключить всё равно», false — «Понятно» (не подключаться).
Future<bool> showNoServiceDialog(BuildContext context) async {
  final r = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      key: const Key('no-service-dialog'),
      title: const Text('Brod запущен без установки'),
      content: const Text(
        'Для работы VPN установите Brod через setup.exe (он скачивается со страницы релиза). '
        'Архив .zip нужен только для автообновления, вручную его запускать не нужно.\n\n'
        'Без установки служба Windows не создана, брандмауэр может блокировать демон, и тогда туннель поднимется, а трафик не пойдёт.',
      ),
      actions: [
        TextButton(key: const Key('no-service-anyway'), onPressed: () => Navigator.pop(ctx, true), child: const Text('Подключить всё равно')),
        FilledButton(key: const Key('no-service-ok'), onPressed: () => Navigator.pop(ctx, false), child: const Text('Понятно')),
      ],
    ),
  );
  return r == true;
}
