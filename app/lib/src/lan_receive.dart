import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';
import 'dart:typed_data';

/// Приём текста с другого устройства по локальной сети («Добавить с телефона» на ТВ: на пульте вводить ссылки неудобно).
///
/// Сервер на dart:io, а не в демоне: он живёт только в процессе приложения и только пока открыт диалог (нет постоянного маршрута в API демона,
/// не нужна пересборка ядра), а привязан к адресу одного локального интерфейса, а не ко всем сразу. Защита:
///  - слушает только адрес частной сети (10/8, 172.16/12, 192.168/16) и принимает только соединения с таких же адресов;
///  - адрес содержит одноразовый случайный токен (128 бит); чужой запрос с неверным токеном получает 404 без пояснений;
///  - после первой успешной отправки и по истечении срока сервер закрывается (порт освобождается);
///  - тело ограничено [maxBody], чтение с таймаутом; содержимое (там ключи) нигде не пишется в журнал и не попадает в ответы;
///  - HTTP без TLS: это допустимо только внутри домашней сети, о чём предупреждает диалог.
class LanReceiver {
  LanReceiver._(this._server, this._token, this.address, this._onText, this._ttl, this._maxBody)
      : url = Uri(scheme: 'http', host: address.address, port: _server.port, queryParameters: {'t': _token}) {
    _expiry = Timer(_ttl, () => _finish(LanEnd.expired));
    _sub = _server.listen(_handle, onError: (_) {}, cancelOnError: false);
  }

  /// Адрес для телефона: http://IP:порт/?t=токен.
  final Uri url; // порт запоминаем при создании: после закрытия сервер его уже не отдаёт

  /// Завершается, когда приём закрылся: принято, истёк срок или закрыли вручную.
  Future<LanEnd> get done => _done.future;

  final HttpServer _server;
  final String _token;
  final InternetAddress address;
  final Future<bool> Function(String text) _onText;
  final Duration _ttl;
  final int _maxBody;
  final _done = Completer<LanEnd>();
  late final Timer _expiry;
  late final StreamSubscription<HttpRequest> _sub;
  // тело формы закодировано (%XX): JSON-конфиг раздувается до 3 раз, поэтому по проводу читаем втрое больше, а предел maxBody применяем к самому тексту
  int get _maxWire => _maxBody * 3 + 64;
  bool _busy = false; // идёт обработка отправки: вторая одновременная не принимается

  /// Запускает приём. [onText] получает присланный текст и возвращает true, если он принят (тогда приём закрывается); false — телефон видит
  /// ошибку и может отправить снова. [bind] — адрес для привязки (тесты подставляют loopback; по умолчанию адрес частной сети устройства).
  static Future<LanReceiver> start({
    required Future<bool> Function(String text) onText,
    Duration ttl = const Duration(minutes: 5),
    int maxBody = 256 * 1024,
    InternetAddress? bind,
    Random? random,
  }) async {
    final addr = bind ?? await localAddress();
    if (addr == null) throw const LanReceiveException('Нет подключения к локальной сети: подключите ТВ к домашней сети (Wi-Fi или кабель)');
    final r = random ?? Random.secure();
    final token = base64Url.encode([for (var i = 0; i < 16; i++) r.nextInt(256)]).replaceAll('=', '');
    final server = await HttpServer.bind(addr, 0);
    server.idleTimeout = const Duration(seconds: 15);
    return LanReceiver._(server, token, addr, onText, ttl, maxBody);
  }

  /// Закрыть приём вручную (диалог закрыт).
  Future<void> close() => _finish(LanEnd.closed);

  Future<void> _finish(LanEnd why) async {
    if (_done.isCompleted) return;
    _done.complete(why);
    _expiry.cancel();
    await _sub.cancel();
    await _server.close(force: true);
  }

  Future<void> _handle(HttpRequest req) async {
    try {
      final res = req.response;
      res.headers
        ..set('Cache-Control', 'no-store')
        ..set('Referrer-Policy', 'no-referrer')
        ..set('X-Content-Type-Options', 'nosniff')
        ..set('Content-Security-Policy', "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'");
      final peer = req.connectionInfo?.remoteAddress;
      final t = req.uri.queryParameters['t'] ?? '';
      if (peer == null || !isPrivateAddress(peer) || !_tokenOk(t) || req.uri.path != '/') {
        await _reply(res, 404, 'Не найдено');
        return;
      }
      if (req.method == 'GET') {
        await _reply(res, 200, _form(t), html: true);
      } else if (req.method == 'POST') {
        await _post(req, t);
      } else {
        res.headers.set('Allow', 'GET, POST');
        await _reply(res, 405, 'Метод не поддерживается');
      }
    } catch (_) {
      // ошибка соединения или клиент оборвал запрос: сообщение могло бы содержать часть тела, поэтому не пишем ничего
      try {
        await req.response.close();
      } catch (_) {}
    }
  }

  Future<void> _post(HttpRequest req, String token) async {
    final res = req.response;
    if (_busy || _done.isCompleted) {
      await _reply(res, 409, 'Занято, повторите', html: true);
      return;
    }
    if (req.contentLength > _maxWire) {
      await _reply(res, 413, 'Слишком большой текст (не больше ${_maxBody ~/ 1024} КБ)', html: true);
      return;
    }
    _busy = true;
    try {
      final bytes = BytesBuilder(copy: false);
      var over = false;
      await for (final chunk in req.timeout(const Duration(seconds: 15))) {
        bytes.add(chunk);
        if (bytes.length > _maxWire) {
          over = true;
          break;
        }
      }
      if (over) {
        await _reply(res, 413, 'Слишком большой текст (не больше ${_maxBody ~/ 1024} КБ)', html: true);
        return;
      }
      var text = utf8.decode(bytes.takeBytes(), allowMalformed: true);
      final ct = req.headers.contentType?.mimeType ?? '';
      if (ct == 'application/x-www-form-urlencoded') text = Uri.splitQueryString(text, encoding: utf8)['text'] ?? '';
      text = text.trim();
      if (utf8.encode(text).length > _maxBody) {
        await _reply(res, 413, 'Слишком большой текст (не больше ${_maxBody ~/ 1024} КБ)', html: true);
        return;
      }
      if (text.isEmpty) {
        await _reply(res, 400, 'Пустой текст: вставьте ссылку, подписку или конфиг', html: true, token: token);
        return;
      }
      final ok = await _onText(text);
      if (ok) {
        await _reply(res, 200, 'Готово: ТВ принял данные. Эту страницу можно закрыть.', html: true);
        await _finish(LanEnd.received);
      } else {
        await _reply(res, 422, 'ТВ не смог добавить это (подробности на экране ТВ). Проверьте текст и отправьте снова.', html: true, token: token);
      }
    } on TimeoutException {
      await _reply(res, 408, 'Слишком долго', html: true);
    } finally {
      _busy = false;
    }
  }

  bool _tokenOk(String given) {
    // сравнение за постоянное время: по времени ответа токен не подобрать
    final a = utf8.encode(given), b = utf8.encode(_token);
    var d = a.length ^ b.length;
    for (var i = 0; i < b.length; i++) {
      d |= (i < a.length ? a[i] : 0) ^ b[i];
    }
    return d == 0;
  }

  Future<void> _reply(HttpResponse res, int code, String text, {bool html = false, String? token}) async {
    res.statusCode = code;
    res.headers.contentType = ContentType.html; // text/html; charset=utf-8
    final body = html ? (text.startsWith('<') ? text : _page('<p>${_esc(text)}</p>${token != null ? _formBody(token) : ''}')) : _page('<p>${_esc(text)}</p>');
    res.add(utf8.encode(body));
    await res.close();
  }

  static String _esc(String s) => s.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;');

  static String _form(String token) => _page('<h1>Brod: добавить сервер на ТВ</h1>${_formBody(token)}');

  // токен — только символы base64url, но экранируем и его: в разметку попадает только то, что прошло сравнение с настоящим токеном
  static String _formBody(String token) => '<form method="post" action="/?t=${_esc(token)}">'
      '<textarea name="text" rows="10" autofocus placeholder="vless://… , ссылка подписки https://… или текст конфига (.conf)"></textarea>'
      '<button type="submit">Отправить на ТВ</button></form>';

  static String _page(String body) => '<!doctype html><html lang="ru"><head><meta charset="utf-8">'
      '<meta name="viewport" content="width=device-width,initial-scale=1"><title>Brod</title>'
      '<style>body{font:16px system-ui,sans-serif;margin:16px;max-width:640px}textarea{width:100%;box-sizing:border-box;font:14px monospace}'
      'button{margin-top:12px;padding:12px 20px;font-size:16px}</style></head><body>$body</body></html>';

  /// Адрес этого устройства в частной сети. Предпочтение: проводной интерфейс, затем Wi-Fi; туннели VPN, мобильная сеть и т. п. пропускаются
  /// (их частный адрес телефон всё равно не увидит). null — подходящего нет.
  static Future<InternetAddress?> localAddress() async {
    final list = await NetworkInterface.list(type: InternetAddressType.IPv4);
    InternetAddress? best;
    var bestRank = 99;
    for (final i in list) {
      final rank = interfaceRank(i.name);
      if (rank == null) continue;
      for (final a in i.addresses) {
        if (isPrivateAddress(a) && !a.isLoopback && rank < bestRank) {
          best = a;
          bestRank = rank;
        }
      }
    }
    return best;
  }

  /// Порядок предпочтения интерфейса (меньше — лучше); null — не подходит для приёма.
  static int? interfaceRank(String name) {
    final n = name.toLowerCase();
    if (n.startsWith('eth') || n.startsWith('en')) return 0;
    if (n.startsWith('wlan') || n.startsWith('wl')) return 1;
    if (RegExp(r'^(tun|tap|ppp|wg|utun|rmnet|ccmni|dummy|lo|docker|veth|br-|virbr|p2p|ap)').hasMatch(n)) return null;
    return 5;
  }
}

/// Частный адрес IPv4: 10/8, 172.16/12, 192.168/16 (и loopback для соединений с самого устройства).
bool isPrivateAddress(InternetAddress a) {
  if (a.type != InternetAddressType.IPv4) return a.isLoopback;
  final b = a.rawAddress;
  if (b[0] == 10) return true;
  if (b[0] == 172 && b[1] >= 16 && b[1] <= 31) return true;
  if (b[0] == 192 && b[1] == 168) return true;
  return a.isLoopback;
}

/// Чем закончился приём.
enum LanEnd { received, expired, closed }

class LanReceiveException implements Exception {
  const LanReceiveException(this.message);
  final String message;
  @override
  String toString() => message;
}
