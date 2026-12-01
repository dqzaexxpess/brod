// Остановленную вручную службу приложение само не поднимает (находка приёмки Windows: Stop-Service срывался автоподъёмом за 8 с).
import 'dart:io';

import 'package:brod/src/api.dart';
import 'package:brod/src/daemon.dart';
import 'package:brod/src/model.dart';
import 'package:brod/src/ui.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'app_test.dart' show FakeApi;

class _DownApi extends FakeApi {
  bool up = false;
  @override
  Future<DaemonStatus> status() async {
    if (!up) throw const SocketException('refused', osError: OSError('refused', 10061));
    return super.status();
  }
}

class _Runner extends DaemonRunner {
  _Runner(super.api, {required this.stopped});
  bool stopped;
  int serviceChecks = 0;
  int restarts = 0;
  @override
  Future<bool> serviceStoppedCleanly() async {
    serviceChecks++;
    return stopped;
  }

  @override
  Future<bool> restartService() async {
    restarts++;
    (api as _DownApi).up = true;
    return true;
  }

  @override
  Future<String?> ensureRunning() async => null;
}

void main() {
  const stoppedOk = 'SERVICE_NAME: Brod\n        STATE              : 1  STOPPED\n        WIN32_EXIT_CODE    : 0  (0x0)\n';
  const crashed = 'SERVICE_NAME: Brod\n        STATE              : 1  STOPPED\n        WIN32_EXIT_CODE    : 1067  (0x42b)\n';
  const running = 'SERVICE_NAME: Brod\n        STATE              : 4  RUNNING\n        WIN32_EXIT_CODE    : 0  (0x0)\n';

  test('разбор sc query: штатная остановка отличается от падения и от работающей службы', () {
    expect(DaemonRunner.parseStoppedCleanly(stoppedOk), isTrue);
    expect(DaemonRunner.parseStoppedCleanly(crashed), isFalse);
    expect(DaemonRunner.parseStoppedCleanly(running), isFalse);
    expect(DaemonRunner.parseStoppedCleanly(''), isFalse);
  });

  test('остановленная администратором служба не перезапускается сама', () async {
    final api = _DownApi();
    final r = _Runner(api, stopped: true);
    final m = AppModel(api, runner: r, pollEvery: const Duration(hours: 1));
    await m.refresh();
    await Future<void>.delayed(const Duration(milliseconds: 50));
    expect(r.serviceChecks, 1);
    expect(r.restarts, 0);
    expect(m.serviceStopped, isTrue);
    await m.refresh(); // повторные опросы службу не трогают и не опрашивают заново
    await Future<void>.delayed(const Duration(milliseconds: 50));
    expect(r.serviceChecks, 1);
    expect(r.restarts, 0);
    m.dispose();
  });

  test('упавший демон (не штатная остановка) по-прежнему поднимается автоматически', () async {
    final api = _DownApi();
    final r = _Runner(api, stopped: false);
    final m = AppModel(api, runner: r, pollEvery: const Duration(hours: 1));
    await m.refresh();
    await Future<void>.delayed(const Duration(milliseconds: 50));
    expect(r.restarts, 1);
    expect(m.serviceStopped, isFalse);
    m.dispose();
  });

  testWidgets('плашка «Служба Brod остановлена» с кнопкой запуска', (tester) async {
    final api = _DownApi();
    final r = _Runner(api, stopped: true);
    final m = AppModel(api, runner: r, pollEvery: const Duration(hours: 1));
    await tester.pumpWidget(VpnApp(model: m));
    await tester.runAsync(() async {
      await m.refresh();
      await Future<void>.delayed(const Duration(milliseconds: 50));
    });
    await tester.pump();
    expect(find.text('Служба Brod остановлена. Запустить её?'), findsOneWidget);
    expect(r.restarts, 0);
    await tester.tap(find.byKey(const Key('start-service')));
    await tester.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 100)));
    await tester.pump();
    expect(r.restarts, 1);
    expect(m.serviceStopped, isFalse);
    m.dispose();
    await tester.pumpWidget(const SizedBox());
  });
}
