package dev.linker.android.widget

import android.content.Context
import android.net.VpnService
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.glance.GlanceId
import androidx.glance.GlanceModifier
import androidx.glance.GlanceTheme
import androidx.glance.Image
import androidx.glance.ImageProvider
import androidx.glance.action.ActionParameters
import androidx.glance.action.clickable
import androidx.glance.appwidget.GlanceAppWidget
import androidx.glance.appwidget.GlanceAppWidgetReceiver
import androidx.glance.appwidget.action.ActionCallback
import androidx.glance.appwidget.action.actionRunCallback
import androidx.glance.action.actionStartActivity
import androidx.glance.appwidget.cornerRadius
import androidx.glance.appwidget.provideContent
import androidx.glance.background
import androidx.glance.layout.Alignment
import androidx.glance.layout.Box
import androidx.glance.layout.Column
import androidx.glance.layout.Row
import androidx.glance.layout.Spacer
import androidx.glance.layout.fillMaxSize
import androidx.glance.layout.fillMaxWidth
import androidx.glance.layout.height
import androidx.glance.layout.padding
import androidx.glance.layout.size
import androidx.glance.layout.width
import androidx.glance.text.FontWeight
import androidx.glance.text.Text
import androidx.glance.text.TextStyle
import androidx.glance.unit.ColorProvider
import dev.linker.android.MainActivity
import dev.linker.android.QuickActions
import dev.linker.android.R
import dev.linker.android.WidgetState

/**
 * The home screen widget: on or off, the line, and one switch. It shows
 * what the app and the VPN wrote (WidgetState), so drawing it never starts
 * the daemon. A tap elsewhere opens Linker.
 */
class LinkerWidget : GlanceAppWidget() {
    override suspend fun provideGlance(context: Context, id: GlanceId) {
        val s = WidgetState.read(context)
        // The first connection needs the system's VPN dialog: open the app.
        val needsApp = !s.running && VpnService.prepare(context) != null
        val line = when {
            s.mode == "direct" -> context.getString(R.string.mode_direct)
            s.auto -> context.getString(R.string.home_auto)
            s.line.isNotEmpty() -> s.line
            else -> context.getString(R.string.home_no_line)
        }
        provideContent { GlanceTheme { Content(s.running, line, needsApp, context) } }
    }

    @Composable
    private fun Content(running: Boolean, line: String, needsApp: Boolean, context: Context) {
        val on = ColorProvider(Color(0xFF2E7D5B))
        val muted = GlanceTheme.colors.onSurfaceVariant
        Column(
            GlanceModifier.fillMaxSize().background(GlanceTheme.colors.widgetBackground).cornerRadius(20.dp).padding(14.dp)
                .clickable(actionStartActivity<MainActivity>()),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Image(ImageProvider(R.drawable.ic_linker), contentDescription = null, modifier = GlanceModifier.size(18.dp))
                Spacer(GlanceModifier.width(6.dp))
                Text(
                    context.getString(if (running) R.string.connected else R.string.not_connected),
                    style = TextStyle(fontSize = 14.sp, fontWeight = FontWeight.Medium, color = if (running) on else GlanceTheme.colors.onSurface),
                    maxLines = 1,
                )
            }
            Spacer(GlanceModifier.height(4.dp))
            Text(line, style = TextStyle(fontSize = 12.sp, color = muted), maxLines = 1)
            Spacer(GlanceModifier.height(10.dp))
            Box(
                GlanceModifier.fillMaxWidth().height(40.dp).cornerRadius(20.dp)
                    .background(if (running) GlanceTheme.colors.secondaryContainer else GlanceTheme.colors.primary)
                    .clickable(if (needsApp) actionStartActivity<MainActivity>() else actionRunCallback<ToggleAction>()),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    context.getString(if (running) R.string.disconnect else R.string.connect),
                    style = TextStyle(
                        fontSize = 14.sp,
                        fontWeight = FontWeight.Medium,
                        color = if (running) GlanceTheme.colors.onSecondaryContainer else GlanceTheme.colors.onPrimary,
                    ),
                )
            }
        }
    }
}

/** The widget's switch: connect or disconnect through the daemon. */
class ToggleAction : ActionCallback {
    override suspend fun onAction(context: Context, glanceId: GlanceId, parameters: ActionParameters) {
        QuickActions.run(context, QuickActions.TOGGLE)
    }
}

class LinkerWidgetReceiver : GlanceAppWidgetReceiver() {
    override val glanceAppWidget: GlanceAppWidget = LinkerWidget()
}
