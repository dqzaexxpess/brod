import 'package:flutter/material.dart';

import 'api.dart';
import 'candidates_page.dart';
import 'format.dart';
import 'model.dart';

/// Источники подписок: список с состоянием, вкл/выкл, добавление, удаление, обновление сейчас.
class SourcesPage extends StatefulWidget {
  const SourcesPage({super.key, required this.model});

  final AppModel model;

  @override
  State<SourcesPage> createState() => _SourcesPageState();
}

class _SourcesPageState extends State<SourcesPage> {
  // обновление подписок, запущенное с этой страницы: полоска показывается только ему; обновление, которое идёт с вкладки «Узлы», здесь не
  // видно (там у него своя плашка и полоска)
  bool _refreshing = false;

  Future<void> _refresh() async {
    setState(() => _refreshing = true);
    try {
      await widget.model.refreshAndCheck();
    } finally {
      if (mounted) setState(() => _refreshing = false);
    }
  }

  @override
  void initState() {
    super.initState();
    Future.microtask(() async {
      await widget.model.loadSettings();
      await widget.model.loadCandidates();
    });
  }

  Future<void> _addDialog() async {
    final name = TextEditingController();
    final url = TextEditingController();
    final ua = TextEditingController();
    var hwid = false;
    final ok = await showDialog<bool>(
      context: context,
      builder: (c) => StatefulBuilder(
        builder: (c, setD) => AlertDialog(
          title: const Text('Добавить источник'),
          content: SingleChildScrollView(
            child: Column(mainAxisSize: MainAxisSize.min, children: [
              TextField(controller: name, decoration: const InputDecoration(labelText: 'Название (латиница, цифры, - _)')),
              const SizedBox(height: 16), // подпись соседнего поля при фокусе заходит на рамку верхнего
              TextField(controller: url, decoration: const InputDecoration(labelText: 'Ссылка (https://…)'), keyboardType: TextInputType.url),
              ExpansionTile(
                key: const Key('fetchOptsTile'),
                tilePadding: EdgeInsets.zero,
                title: const Text('Параметры загрузки'),
                children: [SourceFetchOptionsFields(userAgent: ua, hwid: hwid, onHwid: (v) => setD(() => hwid = v))],
              ),
            ]),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(c, false), child: const Text('Отмена')),
            FilledButton(onPressed: () => Navigator.pop(c, true), child: const Text('Добавить')),
          ],
        ),
      ),
    );
    if (ok == true && name.text.trim().isNotEmpty && url.text.trim().isNotEmpty) {
      await widget.model.addSource(name.text.trim(), url.text.trim(), userAgent: ua.text.trim(), hwid: hwid);
    }
  }

  @override
  Widget build(BuildContext context) {
    final m = widget.model;
    return ListenableBuilder(
      listenable: m,
      builder: (context, _) => Scaffold(
        appBar: AppBar(
          title: const Text('Источники подписок'),
          actions: [
            IconButton(tooltip: 'Обновить список источников', icon: const Icon(Icons.cloud_sync_outlined), onPressed: m.settingsLoading ? null : m.updateOtaSources),
            IconButton(tooltip: 'Обновить подписки сейчас', icon: const Icon(Icons.refresh), onPressed: m.settingsLoading || m.nodesLoading ? null : _refresh),
          ],
        ),
        floatingActionButton: FloatingActionButton.extended(onPressed: _addDialog, icon: const Icon(Icons.add), label: const Text('Добавить источник')),
        body: Column(children: [
          SizedBox(height: 2, child: (m.settingsLoading || _refreshing) ? const LinearProgressIndicator(minHeight: 2) : null),
          Expanded(
            child: m.sources.isEmpty && !m.settingsLoading && !m.candidatesOk
                ? const Center(child: Text('Источников нет'))
                : ListView(padding: const EdgeInsets.fromLTRB(16, 8, 16, 88), children: [
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      secondary: const Icon(Icons.update), // значок слева, как у плитки «Найденные источники» ниже: обе строки выглядят одинаково
                      title: const Text('Список источников обновляется сам'),
                      subtitle: const Text('Раз в сутки, с проверкой подписи; свои источники не меняются'),
                      value: m.otaAuto,
                      onChanged: m.setOtaAuto,
                    ),
                    ListTile(
                      key: const Key('checkAfterRefresh'),
                      contentPadding: EdgeInsets.zero,
                      leading: const Icon(Icons.network_check),
                      title: const Text('Проверка после обновления'),
                      subtitle: Text(checkAfterRefreshHelp(m.checkAfterRefresh)),
                      trailing: DropdownButton<String>(
                        key: const Key('checkAfterRefreshMenu'),
                        value: m.checkAfterRefresh,
                        onChanged: (v) {
                          if (v != null) m.setCheckAfterRefresh(v);
                        },
                        items: const [
                          DropdownMenuItem(value: 'auto', child: Text('Как обычно')),
                          DropdownMenuItem(value: 'all', child: Text('Всегда')),
                          DropdownMenuItem(value: 'off', child: Text('Не запускать')),
                        ],
                      ),
                    ),
                    if (m.candidatesOk)
                      ListTile(
                        key: const Key('candidatesEntry'),
                        contentPadding: EdgeInsets.zero,
                        leading: const Icon(Icons.travel_explore),
                        title: Text('Найденные источники (${bucketByRepo(m.candidateGroups).length} ${ruPlural(bucketByRepo(m.candidateGroups).length, 'репозиторий', 'репозитория', 'репозиториев')})'),
                        subtitle: const Text('Автопоиск по репозиториям; сами не добавляются'),
                        trailing: const Icon(Icons.chevron_right),
                        onTap: () => Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => CandidatesPage(model: m))),
                      ),
                    if (m.sources.isEmpty && !m.settingsLoading) const Padding(padding: EdgeInsets.symmetric(vertical: 16), child: Center(child: Text('Источников нет'))),
                    for (final s in m.sources) SourceTile(model: m, s: s),
                  ]),
          ),
        ]),
      ),
    );
  }
}

class SourceTile extends StatelessWidget {
  const SourceTile({super.key, required this.model, required this.s});

  final AppModel model;
  final SourceDto s;

  static String ago(DateTime? t) {
    if (t == null) return 'ещё не загружался';
    final d = DateTime.now().difference(t.toLocal());
    if (d.inMinutes < 2) return 'только что';
    if (d.inMinutes < 60) return '${d.inMinutes} мин назад';
    if (d.inHours < 24) return '${d.inHours} ч назад';
    return '${d.inDays} дн назад';
  }

  @override
  Widget build(BuildContext context) {
    final cs = Theme.of(context).colorScheme;
    final sub = s.lastError.isNotEmpty ? 'ошибка: ${s.lastError}' : '${s.lastCount} ссылок · ${ago(s.lastOk)}';
    // рейтинг: сколько проверенных за неделю узлов источника ответило; без единого живого из 50+ проверенных источник обновляется раз в сутки
    final yieldLine = s.checked > 0 ? 'живых за неделю: ${s.alive} из ${s.checked} проверенных${s.rarely ? ' · обновляется редко' : ''}' : null;
    final quota = s.totalBytes > 0
        ? Padding(
            padding: const EdgeInsets.only(top: 6),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              LinearProgressIndicator(value: (s.usedBytes / s.totalBytes).clamp(0, 1).toDouble(), minHeight: 6, borderRadius: BorderRadius.circular(3)),
              const SizedBox(height: 2),
              Text(
                'Осталось ${fmtBytes((s.totalBytes - s.usedBytes).clamp(0, s.totalBytes))} из ${fmtBytes(s.totalBytes)}${s.expire == null ? '' : ' · до ${s.expire!.toLocal().toString().substring(0, 10)}'}',
                style: TextStyle(fontSize: 11, color: cs.onSurfaceVariant),
              ),
            ]),
          )
        : s.expire == null
            ? null
            : Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Text('Подписка действует до ${s.expire!.toLocal().toString().substring(0, 10)}', style: TextStyle(fontSize: 11, color: cs.onSurfaceVariant)),
              );
    return ListTile(
      contentPadding: EdgeInsets.zero,
      title: Text(s.title.isNotEmpty ? '${s.name} · ${s.title}' : s.name, overflow: TextOverflow.ellipsis),
      subtitle: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('${s.host}\n$sub', style: TextStyle(color: s.lastError.isNotEmpty ? cs.error : null)),
        if (s.userAgent.isNotEmpty || s.hwid)
          Text(
            [if (s.userAgent.isNotEmpty) 'свой User-Agent', if (s.hwid) 'HWID устройства отправляется'].join(' · '),
            key: const Key('fetchOptsLine'),
            style: TextStyle(fontSize: 12, color: s.hwid ? cs.tertiary : cs.onSurfaceVariant),
          ),
        if (s.routeProfile.isNotEmpty)
          Text(
            'Профиль маршрутизации: ${model.profiles.where((p) => p.id == s.routeProfile).map((p) => p.name).firstOrNull ?? 'не найден'}',
            key: const Key('routeProfileLine'),
            style: TextStyle(fontSize: 12, color: cs.onSurfaceVariant),
          ),
        if (model.offerFor(s.name) case final offer?)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: Row(children: [
              Icon(Icons.alt_route, size: 16, color: cs.tertiary),
              const SizedBox(width: 6),
              Expanded(child: Text('Подписка предлагает профиль маршрутизации «${offer.name}» (${offer.rules.length} ${ruPlural(offer.rules.length, 'правило', 'правила', 'правил')})', key: const Key('routeOfferLine'), style: TextStyle(fontSize: 12, color: cs.tertiary))),
              TextButton(key: const Key('routeOfferView'), onPressed: () => showRouteOfferDialog(context, model, offer), child: const Text('Посмотреть')),
            ]),
          ),
        if (yieldLine != null) Text(yieldLine, style: TextStyle(fontSize: 12, color: s.rarely ? cs.tertiary : cs.onSurfaceVariant)),
        ?quota,
      ]),
      isThreeLine: true,
      trailing: Row(mainAxisSize: MainAxisSize.min, children: [
        IconButton(key: Key('routeProfileBtn-${s.name}'), tooltip: 'Профиль маршрутизации для узлов этого источника', icon: const Icon(Icons.alt_route), onPressed: () => showSourceRouteProfileDialog(context, model, s)),
        IconButton(tooltip: 'Параметры загрузки: User-Agent и HWID', icon: const Icon(Icons.tune), onPressed: () => showSourceOptionsDialog(context, model, s)),
        if (s.userAdded) IconButton(tooltip: 'Удалить', icon: const Icon(Icons.delete_outline), onPressed: () => model.removeSource(s)),
        Switch(value: s.enabled, onChanged: (v) => model.setSourceEnabled(s, v)),
      ]),
    );
  }
}

/// Короткое пояснение к настройке «проверка узлов после обновления подписок».
String checkAfterRefreshHelp(String v) => switch (v) {
      'all' => 'После любого обновления подписок',
      'off' => 'Не запускать, только обычный проход',
      _ => 'После планового обновления подписок',
    };

/// Предупреждение при включении HWID: идентификатор уходит на сервер подписки.
const hwidWarning = 'Сервер подписки сможет отличать это устройство: к каждому запросу добавятся идентификатор установки (x-hwid) и сведения об устройстве '
    '(система, версия, модель). Включайте, только если подписка этого требует (лимит устройств); идентификатор стабилен для этой установки.';

/// Поля «свой User-Agent» и «отправлять HWID» с предупреждением о приватности; значение HWID не показывается.
class SourceFetchOptionsFields extends StatelessWidget {
  const SourceFetchOptionsFields({super.key, required this.userAgent, required this.hwid, required this.onHwid});

  final TextEditingController userAgent;
  final bool hwid;
  final ValueChanged<bool> onHwid;

  @override
  Widget build(BuildContext context) {
    final cs = Theme.of(context).colorScheme;
    return Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
      TextField(
        key: const Key('sourceUserAgent'),
        controller: userAgent,
        maxLength: 256,
        decoration: const InputDecoration(labelText: 'User-Agent', hintText: 'пусто — как у приложения по умолчанию', helperText: 'Некоторые панели подписок отдают нужный формат только известным клиентам'),
      ),
      SwitchListTile(
        key: const Key('sourceHwid'),
        contentPadding: EdgeInsets.zero,
        title: const Text('Отправлять HWID устройства'),
        subtitle: const Text('Выключено по умолчанию'),
        value: hwid,
        onChanged: onHwid,
      ),
      if (hwid)
        Container(
          key: const Key('hwidWarning'),
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(color: cs.tertiaryContainer, borderRadius: BorderRadius.circular(8)),
          child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Icon(Icons.privacy_tip_outlined, size: 18, color: cs.onTertiaryContainer),
            const SizedBox(width: 8),
            Expanded(child: Text(hwidWarning, style: TextStyle(fontSize: 12, color: cs.onTertiaryContainer))),
          ]),
        ),
    ]);
  }
}

/// Диалог параметров загрузки источника (User-Agent и HWID).
Future<void> showSourceOptionsDialog(BuildContext context, AppModel model, SourceDto s) async {
  final ua = TextEditingController(text: s.userAgent);
  var hwid = s.hwid;
  final ok = await showDialog<bool>(
    context: context,
    builder: (c) => StatefulBuilder(
      builder: (c, setD) => AlertDialog(
        title: Text('Загрузка: ${s.name}'),
        content: SingleChildScrollView(child: SourceFetchOptionsFields(userAgent: ua, hwid: hwid, onHwid: (v) => setD(() => hwid = v))),
        actions: [
          TextButton(onPressed: () => Navigator.pop(c, false), child: const Text('Отмена')),
          FilledButton(onPressed: () => Navigator.pop(c, true), child: const Text('Сохранить')),
        ],
      ),
    ),
  );
  if (ok == true) await model.setSourceOptions(s, ua.text, hwid);
}


/// Диалог выбора профиля маршрутизации источника: при подключении узлом источника профиль включается сам, при переходе на узел без привязки
/// возвращается прежний. Выбор действует со следующего подключения, активный профиль сразу не меняется.
Future<void> showSourceRouteProfileDialog(BuildContext context, AppModel model, SourceDto s) async {
  var sel = model.profiles.any((p) => p.id == s.routeProfile) ? s.routeProfile : '';
  final ok = await showDialog<bool>(
    context: context,
    builder: (c) => StatefulBuilder(
      builder: (c, setD) => AlertDialog(
        title: Text('Профиль маршрутизации: ${s.name}'),
        content: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            const Text('Когда активным станет узел из этого источника, включится выбранный профиль; при переходе на узел без привязки вернётся прежний. Действует со следующего подключения.', style: TextStyle(fontSize: 12)),
            const SizedBox(height: 8),
            RadioGroup<String>(
              groupValue: sel,
              onChanged: (v) => setD(() => sel = v ?? ''),
              child: Column(children: [
                const RadioListTile<String>(key: Key('routeProfileNone'), value: '', title: Text('Не привязан')),
                for (final p in model.profiles) RadioListTile<String>(key: Key('routeProfileOpt-${p.id}'), value: p.id, title: Text(p.name), subtitle: Text('${p.rules} ${ruPlural(p.rules, 'правило', 'правила', 'правил')}')),
              ]),
            ),
          ]),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(c, false), child: const Text('Отмена')),
          FilledButton(key: const Key('routeProfileSave'), onPressed: () => Navigator.pop(c, true), child: const Text('Сохранить')),
        ],
      ),
    ),
  );
  if (ok == true && sel != s.routeProfile) await model.setSourceRouteProfile(s, sel);
}

/// Профиль, присланный подпиской: показываются все правила и что не перенесено; профиль только добавляется (не включается),
/// привязка к источнику — отдельная галочка, по умолчанию выключена.
Future<void> showRouteOfferDialog(BuildContext context, AppModel model, RouteOfferDto o) async {
  var bind = false;
  final res = await showDialog<String>(
    context: context,
    builder: (c) => StatefulBuilder(
      builder: (c, setD) => AlertDialog(
        title: Text('Профиль от подписки ${o.source}'),
        content: SizedBox(
          width: 520,
          child: SingleChildScrollView(
            child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text('«${o.name}»: ${o.rules.length} ${ruPlural(o.rules.length, 'правило', 'правила', 'правил')}. Профиль пришёл от сервера подписки и сам ничего не включает: проверьте правила.', style: const TextStyle(fontSize: 12)),
              const SizedBox(height: 8),
              for (final r in o.rules)
                ListTile(
                  dense: true,
                  contentPadding: EdgeInsets.zero,
                  leading: Text(switch (r.action) { 'direct' => 'напрямую', 'block' => 'блок', _ => 'VPN' }, style: const TextStyle(fontWeight: FontWeight.w600)),
                  title: Text(r.title.isNotEmpty ? r.title : r.match.summary, overflow: TextOverflow.ellipsis),
                  subtitle: Text(r.match.summary, maxLines: 2, overflow: TextOverflow.ellipsis),
                ),
              if (o.notes.isNotEmpty) ...[
                const SizedBox(height: 8),
                const Text('Не перенесено:', style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600)),
                for (final n in o.notes) Text('• $n', style: const TextStyle(fontSize: 12)),
              ],
              CheckboxListTile(
                key: const Key('routeOfferBind'),
                contentPadding: EdgeInsets.zero,
                value: bind,
                onChanged: (v) => setD(() => bind = v == true),
                title: const Text('Привязать к этому источнику', style: TextStyle(fontSize: 13)),
                subtitle: const Text('Профиль будет включаться при подключении узлом этого источника', style: TextStyle(fontSize: 11)),
              ),
            ]),
          ),
        ),
        actions: [
          TextButton(key: const Key('routeOfferDismiss'), onPressed: () => Navigator.pop(c, 'dismiss'), child: const Text('Отклонить')),
          TextButton(onPressed: () => Navigator.pop(c), child: const Text('Позже')),
          FilledButton(key: const Key('routeOfferAccept'), onPressed: () => Navigator.pop(c, 'accept'), child: const Text('Добавить')),
        ],
      ),
    ),
  );
  if (res == 'accept') {
    await model.acceptRouteOffer(o, bind: bind);
    await model.loadSettings();
  } else if (res == 'dismiss') {
    await model.dismissRouteOffer(o);
    await model.loadSettings();
  }
}
