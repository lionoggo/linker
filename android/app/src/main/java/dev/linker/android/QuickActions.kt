package dev.linker.android

import android.appwidget.AppWidgetManager
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.net.VpnService
import android.util.Log
import androidx.core.content.pm.ShortcutInfoCompat
import androidx.core.content.pm.ShortcutManagerCompat
import androidx.core.graphics.drawable.IconCompat
import dev.linker.android.widget.LinkerWidgetReceiver
import org.json.JSONObject
import java.io.File

/**
 * What Linker can do without its screen: connect, disconnect, switch the
 * mode. The launcher's shortcuts (ShortcutActivity) and the home screen
 * widget use these; they go through the daemon like the app does.
 */
object QuickActions {
    const val TOGGLE = "toggle"
    const val CONNECT = "connect"
    const val DISCONNECT = "disconnect"
    const val MODE = "mode:" // + rule, global or direct

    /**
     * Runs an action. False when the app has to open instead: connecting
     * the first time needs the system's VPN dialog, which only an
     * activity can show.
     */
    suspend fun run(context: Context, action: String): Boolean {
        val app = context.applicationContext as LinkerApplication
        val api = LinkerApi(app.manager.await())
        val running = runCatching { api.status().running }.getOrDefault(false)
        val connect = action == CONNECT || (action == TOGGLE && !running)
        if (connect && !running && VpnService.prepare(context) != null) return false
        runCatching {
            when {
                action.startsWith(MODE) -> api.setMode(action.removePrefix(MODE))
                connect -> if (!running) api.start()
                action == DISCONNECT || action == TOGGLE -> if (running) api.stop()
            }
        }.onFailure { Log.w(TAG, "$action: ${it.message}") }
        runCatching { api.status() }.onSuccess { WidgetState.save(context, it) }
        return true
    }

    private const val TAG = "LinkerQuick"
}

/**
 * What the widget and the Connect/Disconnect shortcut show, in a small file
 * (filesDir/widget.json, no secrets): the app writes it as the status
 * changes, the VPN process when the VPN starts or stops. Drawing the
 * widget then never needs the daemon.
 */
object WidgetState {
    data class State(val running: Boolean, val line: String, val auto: Boolean, val mode: String)

    private fun file(context: Context) = File(context.filesDir, "widget.json")

    fun read(context: Context): State = runCatching {
        val o = JSONObject(file(context).readText())
        State(o.optBoolean("running"), o.optString("line"), o.optBoolean("auto"), o.optString("mode", "rule"))
    }.getOrDefault(State(false, "", false, "rule"))

    /** The line Home shows: the exit when on, else the chosen one ("auto" for the fastest). */
    fun of(s: Status): State {
        val g = s.mainGroup
        val auto = g != null && g.selected == s.autoMember && !s.running
        val line = when {
            auto -> ""
            s.running -> s.exitNode?.let { s.label(it) } ?: ""
            else -> g?.selected?.let { s.label(it) } ?: ""
        }
        return State(s.running, line, auto, s.mode)
    }

    /** From the app: the status changed. */
    fun save(context: Context, s: Status) = write(context, of(s))

    /** From the VPN process: on or off, the rest as last written. */
    fun setRunning(context: Context, running: Boolean) = write(context, read(context).copy(running = running))

    private fun write(context: Context, s: State) {
        if (file(context).exists() && read(context) == s) return
        runCatching {
            file(context).writeText(
                JSONObject().put("running", s.running).put("line", s.line).put("auto", s.auto).put("mode", s.mode).toString(),
            )
        }
        changed(context, s)
    }

    /** Redraws the widgets and relabels the Connect/Disconnect shortcut. */
    private fun changed(context: Context, s: State) {
        val widgets = AppWidgetManager.getInstance(context)
        val component = ComponentName(context, LinkerWidgetReceiver::class.java)
        val ids = widgets.getAppWidgetIds(component)
        if (ids.isNotEmpty()) {
            context.sendBroadcast(
                Intent(AppWidgetManager.ACTION_APPWIDGET_UPDATE).setComponent(component).putExtra(AppWidgetManager.EXTRA_APPWIDGET_IDS, ids),
            )
        }
        val label = context.getString(if (s.running) R.string.disconnect else R.string.connect)
        runCatching {
            ShortcutManagerCompat.pushDynamicShortcut(
                context,
                ShortcutInfoCompat.Builder(context, QuickActions.TOGGLE)
                    .setShortLabel(label)
                    .setIcon(IconCompat.createWithResource(context, R.drawable.ic_linker))
                    .setIntent(ShortcutActivity.intent(context, QuickActions.TOGGLE))
                    .setRank(0)
                    .build(),
            )
        }
    }
}
