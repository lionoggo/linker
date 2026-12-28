package dev.linker.android.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

// The desktop's toasts (web/src/components/ui.tsx, ToastProvider) on a
// phone: a panel card above the bottom bar that confirms what just
// happened. Success: one line, 2.5 s. Error: a red title, the hint, a red
// edge, 6 s. With an action (Undo): 12 s. Lasting state belongs in the
// status line or a notice, not here (docs/design/ui-standard.md, Toasts).

/** One toast. */
data class ToastMessage(
    val id: Long,
    val text: String,
    val error: Boolean = false,
    val hint: String? = null,
    val action: Pair<String, () -> Unit>? = null,
)

/** The toasts on screen; anything in the app may show one. */
object Toasts {
    internal val items = mutableStateListOf<ToastMessage>()
    private var seq = 0L

    /** Says an action worked: "Telegram now goes direct". */
    fun ok(text: String, action: Pair<String, () -> Unit>? = null) = push(ToastMessage(++seq, text, action = action))

    /** Says an action failed, and what to do. */
    fun fail(text: String, hint: String? = null) = push(ToastMessage(++seq, text, error = true, hint = hint))

    private fun push(t: ToastMessage) {
        // One of each text at a time; at most three stacked.
        items.removeAll { it.text == t.text }
        items.add(t)
        while (items.size > 3) items.removeAt(0)
    }

    internal fun dismiss(id: Long) {
        items.removeAll { it.id == id }
    }
}

/** Where toasts show: at the bottom of the content, above the bottom bar. */
@Composable
fun ToastHost(modifier: Modifier = Modifier) {
    val c = linkerColors
    Column(
        modifier.fillMaxWidth().padding(horizontal = PageGutter, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        for (t in Toasts.items) {
            LaunchedEffect(t.id) {
                delay(
                    when {
                        t.action != null -> 12_000L
                        t.error -> 6_000L
                        else -> 2_500L
                    },
                )
                Toasts.dismiss(t.id)
            }
            AnimatedVisibility(visible = true, enter = fadeIn(), exit = fadeOut()) {
                LinkerCard(
                    Modifier.widthIn(max = 420.dp).fillMaxWidth()
                        .shadow(10.dp, RoundedCornerShape(16.dp), clip = false)
                        .semantics { liveRegion = if (t.error) LiveRegionMode.Assertive else LiveRegionMode.Polite },
                    onClick = { Toasts.dismiss(t.id) },
                ) {
                    Row(
                        Modifier.then(if (t.error) Modifier.drawBehind { drawRect(c.bad, size = Size(3.dp.toPx(), size.height)) } else Modifier)
                            .padding(start = 16.dp, end = 8.dp, top = 12.dp, bottom = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                t.text,
                                style = MaterialTheme.typography.bodyMedium,
                                fontWeight = if (t.error) FontWeight.Medium else FontWeight.Normal,
                                color = if (t.error) c.bad else c.fg,
                            )
                            t.hint?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted) }
                        }
                        t.action?.let { (label, run) ->
                            GhostButton(label, {
                                Toasts.dismiss(t.id)
                                run()
                            })
                        }
                    }
                }
            }
        }
    }
}
