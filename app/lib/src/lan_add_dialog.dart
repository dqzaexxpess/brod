import 'dart:async';

import 'package:flutter/material.dart';
import 'package:qr_flutter/qr_flutter.dart';

import 'lan_receive.dart';
import 'model.dart';

/// Подписка — одна строка http(s)://…; всё остальное (ссылки узлов, конфиги, .conf) — свои серверы.
bool looksLikeSubscriptionUrl(String text) {
  final t = text.trim();
  if (t.contains('\n') || t.contains(' ')) return false;
  final u = Uri.tryParse(t);
  return u != null && (u.scheme == 'http' || u.scheme == 'https') && u.host.isNotEmpty;
}

/// Принимает присланный с телефона текст: подписка уходит в источники, остальное — в «Мои серверы» (тот же путь, что вставка вручную).
/// Результат и ошибки показывает обычное сообщение приложения; содержимое в журнал не пишется. false — не принято (телефон может повторить).
Future<bool> importReceived(AppModel m, String text) async {
  if (looksLikeSubscriptionUrl(text)) {
    final u = Uri.parse(text.trim());
    await m.addSource(u.host, text.trim());
    return !m.toastError;
  }
  return m.addOwn(text);
}

/// Диалог «Добавить с телефона»: QR-код и адрес страницы приёма в локальной сети. Закрывается сам после успешной отправки или по истечении срока.
Future<void> showLanAddDialog(BuildContext context, AppModel model, {Duration ttl = const Duration(minutes: 5)}) =>
    showDialog<void>(context: context, builder: (_) => LanAddDialog(model: model, ttl: ttl));

class LanAddDialog extends StatefulWidget {
  const LanAddDialog({super.key, required this.model, this.ttl = const Duration(minutes: 5), this.start});

  final AppModel model;
  final Duration ttl;

  /// Подмена запуска приёма (тесты).
  final Future<LanReceiver> Function(Future<bool> Function(String) onText, Duration ttl)? start;

  @override
  State<LanAddDialog> createState() => _LanAddDialogState();
}

class _LanAddDialogState extends State<LanAddDialog> {
  LanReceiver? _rx;
  String? _error;
  Uri? _url;
  late DateTime _until;
  Timer? _tick;

  @override
  void initState() {
    super.initState();
    _until = DateTime.now().add(widget.ttl);
    _begin();
  }

  Future<void> _begin() async {
    try {
      Future<bool> onText(String t) => importReceived(widget.model, t);
      final rx = await (widget.start ?? ((cb, ttl) => LanReceiver.start(onText: cb, ttl: ttl)))(onText, widget.ttl);
      if (!mounted) {
        unawaited(rx.close());
        return;
      }
      _until = DateTime.now().add(widget.ttl);
      setState(() {
        _rx = rx;
        _url = rx.url;
      });
      _tick = Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted) setState(() {});
      });
      unawaited(rx.done.then((why) {
        if (!mounted || why == LanEnd.closed) return;
        Navigator.of(context).pop();
      }));
    } on LanReceiveException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } catch (_) {
      if (mounted) setState(() => _error = 'Не удалось открыть приём в локальной сети');
    }
  }

  @override
  void dispose() {
    _tick?.cancel();
    unawaited(_rx?.close());
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final cs = Theme.of(context).colorScheme;
    final url = _url;
    final left = _until.difference(DateTime.now());
    final secs = left.isNegative ? 0 : left.inSeconds;
    return AlertDialog(
      title: const Text('Добавить с телефона'),
      content: SizedBox(
        width: 420,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            if (_error != null)
              Text(_error!)
            else if (url == null)
              const Center(child: CircularProgressIndicator())
            else ...[
              const Text('Наведите камеру телефона на код или откройте адрес в браузере телефона (в той же сети). На странице вставьте ссылку, подписку или конфиг.'),
              const SizedBox(height: 12),
              Center(
                // белая подложка нужна и в тёмной теме: камера не читает светлый код на тёмном фоне
                child: Container(
                  key: const Key('lan-qr'),
                  color: Colors.white,
                  padding: const EdgeInsets.all(8),
                  child: QrImageView(data: url.toString(), size: 220, errorCorrectionLevel: QrErrorCorrectLevel.M, backgroundColor: Colors.white),
                ),
              ),
              const SizedBox(height: 12),
              SelectableText(url.toString(), key: const Key('lan-url'), style: const TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 8),
              Text('Приём закроется после первой отправки или через ${secs ~/ 60}:${(secs % 60).toString().padLeft(2, '0')}.', style: TextStyle(color: cs.onSurfaceVariant)),
              const SizedBox(height: 8),
              Text(
                'Страница открывается по HTTP без шифрования: делайте это только в своей домашней сети, не в общедоступной Wi-Fi. Адрес одноразовый, не показывайте его посторонним.',
                key: const Key('lan-warning'),
                style: TextStyle(color: cs.error, fontSize: 13),
              ),
            ],
          ]),
        ),
      ),
      actions: [FilledButton(autofocus: true, onPressed: () => Navigator.of(context).pop(), child: const Text('Закрыть'))],
    );
  }
}
