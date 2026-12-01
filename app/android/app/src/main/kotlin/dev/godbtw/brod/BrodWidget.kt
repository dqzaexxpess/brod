package dev.godbtw.brod

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.graphics.Color
import android.net.VpnService
import android.widget.RemoteViews
import io.nekohasekai.androidcore.Androidcore

/**
 * Виджет домашнего экрана: статус VPN и одна кнопка «Включить / Выключить». Те же вызовы, что у плитки быстрых настроек и кнопки
 * «Выключить» в уведомлении (BrodVpnService.ACTION_CONNECT / ACTION_DISCONNECT): ни сети, ни секретов, ни своего состояния виджет не имеет.
 */
class BrodWidget : AppWidgetProvider() {
    companion object {
        /** Просит перерисовать все виджеты (вызывается, когда VPN включается или выключается). */
        fun refresh(ctx: Context) {
            runCatching {
                val mgr = AppWidgetManager.getInstance(ctx)
                val ids = mgr.getAppWidgetIds(ComponentName(ctx, BrodWidget::class.java))
                if (ids.isNotEmpty()) draw(ctx, mgr, ids)
            }
        }

        // как у плитки: ядро не запускаем ради виджета, нет службы — значит выключено
        private fun vpnOn(): Boolean = BrodVpnService.instance != null && runCatching { Androidcore.vpnOn() }.getOrDefault(false)

        private fun draw(ctx: Context, mgr: AppWidgetManager, ids: IntArray) {
            val on = vpnOn()
            val views = RemoteViews(ctx.packageName, R.layout.brod_widget)
            views.setTextViewText(R.id.brod_widget_status, if (on) "VPN включён" else "VPN выключен")
            views.setTextColor(R.id.brod_widget_status, if (on) Color.parseColor("#7FD6A8") else Color.parseColor("#B0B8C0"))
            views.setTextViewText(R.id.brod_widget_button, if (on) "Выключить" else "Включить")
            val flags = PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
            val pi: PendingIntent = if (on) {
                PendingIntent.getService(ctx, 10, Intent(ctx, BrodVpnService::class.java).setAction(BrodVpnService.ACTION_DISCONNECT), flags)
            } else if (VpnService.prepare(ctx) != null) {
                // разрешение на VPN ещё не выдано: запросить его можно только из окна приложения (как делает плитка)
                PendingIntent.getActivity(ctx, 11, Intent(ctx, MainActivity::class.java), flags)
            } else {
                PendingIntent.getForegroundService(ctx, 12, Intent(ctx, BrodVpnService::class.java).setAction(BrodVpnService.ACTION_CONNECT), flags)
            }
            views.setOnClickPendingIntent(R.id.brod_widget_button, pi)
            views.setOnClickPendingIntent(R.id.brod_widget_status, PendingIntent.getActivity(ctx, 13, Intent(ctx, MainActivity::class.java), flags))
            mgr.updateAppWidget(ids, views)
        }
    }

    override fun onUpdate(context: Context, appWidgetManager: AppWidgetManager, appWidgetIds: IntArray) = draw(context, appWidgetManager, appWidgetIds)
}
