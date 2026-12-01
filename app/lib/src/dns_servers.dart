import 'package:flutter/material.dart';

/// Настройка dns.servers: серверы, через которые резолвятся домены внутри туннеля. Несколько серверов опрашиваются параллельно (первый ответ).
/// Проверка здесь зеркалит демон (core/dnsservers.go) и нужна, чтобы показать ошибку до отправки; решающая проверка всё равно на стороне демона.
const int maxDnsServers = 8;

final _sep = RegExp(r'[,;\s]+');
final _hostRe = RegExp(r'^[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?)*\.?$');
final _ipv4Re = RegExp(r'^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$');

/// Разбивает текст на записи (запятая, точка с запятой, пробел, перевод строки).
List<String> splitDnsServers(String v) => v.split(_sep).where((s) => s.isNotEmpty).toList();

/// Возвращает текст ошибки или null, если список допустим (пустой список допустим: «как по умолчанию»).
String? validateDnsServers(String v) {
  final items = splitDnsServers(v);
  final unique = <String>{};
  for (final it in items) {
    final e = _checkOne(it);
    if (e != null) return '«$it»: $e';
    unique.add(it.toLowerCase());
  }
  if (unique.length > maxDnsServers) return 'Не больше $maxDnsServers серверов';
  return null;
}

String? _checkOne(String raw) {
  var rest = raw;
  var scheme = 'https';
  final i = raw.indexOf('://');
  if (i >= 0) {
    scheme = raw.substring(0, i).toLowerCase();
    rest = raw.substring(i + 3);
    if (!const {'https', 'tls', 'tcp', 'udp'}.contains(scheme)) return 'схема: https, tls, tcp или udp';
  }
  final p = rest.indexOf(RegExp(r'[/?#]'));
  var hostport = rest;
  if (p >= 0) {
    hostport = rest.substring(0, p);
    if (scheme != 'https') return 'путь только у https';
    if (rest.substring(p).contains(RegExp(r'[?#]'))) return 'недопустимый путь';
  }
  if (hostport.isEmpty || hostport.contains('@')) return 'нужен адрес сервера';
  String host = hostport;
  String? port;
  if (hostport.startsWith('[')) {
    final end = hostport.indexOf(']');
    if (end < 0) return 'не закрыта скобка IPv6';
    host = hostport.substring(1, end);
    final tail = hostport.substring(end + 1);
    if (tail.isNotEmpty) {
      if (!tail.startsWith(':')) return 'после ] нужен :порт';
      port = tail.substring(1);
    }
    if (!host.contains(':')) return 'в скобках нужен IPv6';
  } else if (hostport.split(':').length > 2) {
    host = hostport; // голый IPv6
  } else if (hostport.contains(':')) {
    final k = hostport.lastIndexOf(':');
    host = hostport.substring(0, k);
    port = hostport.substring(k + 1);
  }
  if (port != null) {
    final n = int.tryParse(port);
    if (n == null || n < 1 || n > 65535) return 'порт 1–65535';
  }
  if (host.contains(':')) {
    return RegExp(r'^[0-9A-Fa-f:.]+$').hasMatch(host) && host != '::' ? null : 'недопустимый адрес';
  }
  final m = _ipv4Re.firstMatch(host);
  if (m != null) {
    final parts = [for (var k = 1; k <= 4; k++) int.parse(m.group(k)!)];
    if (parts.any((x) => x > 255) || parts.every((x) => x == 0)) return 'недопустимый адрес';
    return null;
  }
  if (host.length > 253 || !_hostRe.hasMatch(host)) return 'недопустимое имя сервера';
  return null;
}

/// Краткое описание для строки настройки.
String dnsServersSummary(String v) {
  final n = splitDnsServers(v).length;
  if (n == 0) return 'По умолчанию: DoH 1.1.1.1';
  if (n == 1) return splitDnsServers(v).first;
  return '$n серверов параллельно, берётся первый ответ';
}

/// Окно списка серверов; возвращает новый текст или null при отмене.
/// Страница «DNS-серверы через туннель» (как «QUIC Opener»: пункт в «Маршрутизации» ведёт на отдельную страницу). Возвращает
/// список через запятую после «Сохранить», null при выходе без сохранения.
Future<String?> openDnsServersPage(BuildContext context, String current) {
  return Navigator.of(context).push<String>(MaterialPageRoute(builder: (_) => _DnsServersPage(current: current)));
}

class _DnsServersPage extends StatefulWidget {
  const _DnsServersPage({required this.current});
  final String current;
  @override
  State<_DnsServersPage> createState() => _DnsServersPageState();
}

class _DnsServersPageState extends State<_DnsServersPage> {
  late final _c = TextEditingController(text: splitDnsServers(widget.current).join('\n'));

  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final err = validateDnsServers(_c.text);
    return Scaffold(
      appBar: AppBar(title: const Text('DNS-серверы через туннель')),
      body: ListView(padding: const EdgeInsets.all(16), children: [
        Text('По одному в строке. Если серверов несколько, запрос уходит ко всем сразу, берётся первый ответ. '
            'Пусто: DoH 1.1.1.1. Нужен перезапуск VPN (делается сам).', style: Theme.of(context).textTheme.bodyMedium),
        const SizedBox(height: 8),
        Text('Формат: 1.1.1.1, dns.google, https://адрес/путь, tls://9.9.9.9:853, udp://8.8.8.8.', style: Theme.of(context).textTheme.bodySmall),
        const SizedBox(height: 16),
        TextField(
          key: const Key('dns-servers-field'),
          controller: _c,
          minLines: 3,
          maxLines: 8,
          autocorrect: false,
          enableSuggestions: false,
          keyboardType: TextInputType.multiline,
          decoration: InputDecoration(border: const OutlineInputBorder(), errorText: err, errorMaxLines: 3),
          onChanged: (_) => setState(() {}),
        ),
        const SizedBox(height: 16),
        Align(
          alignment: Alignment.centerRight,
          child: FilledButton(
            key: const Key('dns-servers-save'),
            onPressed: err == null ? () => Navigator.pop(context, splitDnsServers(_c.text).join(',')) : null,
            child: const Text('Сохранить'),
          ),
        ),
      ]),
    );
  }
}
