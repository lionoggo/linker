package dev.linker.android.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.linker.android.Delay
import dev.linker.android.Exit
import dev.linker.android.R
import dev.linker.android.Status
import dev.linker.android.Traffic
import dev.linker.android.linkerLang
import dev.linker.android.placeOf

/**
 * Home, as the phone Home of docs/design/ui-standard.md §5.4 (the desktop's
 * web/src/pages/Home.tsx, stacked): the status card (dot, state, a small
 * Turn on / Turn off button, what traffic uses, speeds and a sparkline),
 * the line, how Linker works, and the fastest lines in the room left. It
 * fits one screen; only at large font sizes does it scroll. With no lines
 * yet it is the welcome state.
 */
@Composable
fun HomeScreen(
    status: Status?,
    traffic: Traffic?,
    delays: Map<String, Delay>,
    regions: Map<String, Exit> = emptyMap(),
    busy: Boolean,
    error: String?,
    onToggle: () -> Unit,
    onMode: (String) -> Unit,
    onChangeLine: () -> Unit,
    onAddLines: (AddLines) -> Unit = {},
    testing: Boolean = false,
    onTest: () -> Unit = {},
) {
    if (status != null && status.nodes == 0) {
        Welcome(onAddLines)
        return
    }
    // Large text may not fit: then the page scrolls, in the same order.
    val scrolls = LocalDensity.current.fontScale > 1.3f
    Column(
        Modifier.fillMaxSize()
            .then(if (scrolls) Modifier.verticalScroll(rememberScrollState()) else Modifier)
            .padding(horizontal = PageGutter).padding(top = 12.dp, bottom = 12.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        StatusCard(status, traffic, regions, busy, error, onToggle)
        LineCard(status, delays, regions, onChangeLine)
        ModeCard(status?.mode ?: "rule", enabled = status != null && !busy, onMode)
        // The rest of the screen: the fastest lines, so Home's lower part is
        // never empty (ui-standard §5.4).
        FastestCard(status, delays, regions, testing, onChangeLine, onTest, Modifier.then(if (scrolls) Modifier else Modifier.weight(1f)))
    }
}

/** No lines yet: the desktop's welcome text and the ways to add lines. */
@Composable
private fun Welcome(onAddLines: (AddLines) -> Unit) {
    val c = linkerColors
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 32.dp, vertical = 24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        IconBadge(R.drawable.lc_power, size = 64.dp)
        Spacer(Modifier.height(20.dp))
        Text(stringResource(R.string.home_welcome), style = MaterialTheme.typography.headlineSmall, textAlign = TextAlign.Center, modifier = Modifier.semantics { heading() })
        Spacer(Modifier.height(8.dp))
        Text(stringResource(R.string.home_welcome_body), style = MaterialTheme.typography.bodyMedium, color = c.muted, textAlign = TextAlign.Center)
        Spacer(Modifier.height(24.dp))
        // One primary action, the others as ghosts, one width, stacked so
        // no label is cut at 360 dp.
        Column(Modifier.widthIn(max = 320.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            PrimaryButton(stringResource(R.string.paste_links), { onAddLines(AddLines.Paste) }, Modifier.fillMaxWidth(), icon = R.drawable.lc_clipboard_paste, large = true)
            GhostButton(stringResource(R.string.add_subscription), { onAddLines(AddLines.Sub()) }, Modifier.fillMaxWidth(), icon = R.drawable.lc_rss)
            GhostButton(stringResource(R.string.scan_qr), { onAddLines(AddLines.Scan) }, Modifier.fillMaxWidth(), icon = R.drawable.lc_scan_line)
        }
        Spacer(Modifier.height(20.dp))
        Text(stringResource(R.string.home_welcome_hint), style = MaterialTheme.typography.bodySmall, color = c.muted, textAlign = TextAlign.Center)
    }
}

/**
 * The status card: dot and state with a small Turn on (primary) or Turn
 * off (ghost) button, never a big switch; one muted line (where traffic
 * goes, or why starting failed); speeds on one line with the session total;
 * the last minute as a sparkline.
 */
@Composable
private fun StatusCard(status: Status?, traffic: Traffic?, regions: Map<String, Exit>, busy: Boolean, error: String?, onToggle: () -> Unit) {
    val c = linkerColors
    val lang = remember { linkerLang() }
    val running = status?.running == true
    val direct = running && status?.mode == "direct"
    val exit = status?.exitNode
    val title = stringResource(
        when {
            direct -> R.string.home_paused
            running -> R.string.connected
            else -> R.string.not_connected
        },
    )
    // Off, the Turn on button beside the title says what to do, so no
    // sentence repeats it ("Tap the button to connect"); the line card below
    // says which line Linker will use.
    val using = when {
        !running -> null
        direct -> stringResource(R.string.home_using_direct)
        exit != null && exit != "DIRECT" -> {
            val p = placeOf(exit, lang, regions[exit]?.country, regions[exit]?.city)
            val line = status.nicknames[exit] ?: p.label
            val auto = status.mainGroup?.selected == status.autoMember
            val place = listOf(p.place, line).filter { it.isNotEmpty() }.distinct().joinToString(" · ")
            stringResource(R.string.home_using, if (auto) stringResource(R.string.home_auto_place, place) else place)
        }
        else -> stringResource(R.string.home_using_unknown)
    }
    LinkerCard(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(start = 16.dp, end = 12.dp, top = 6.dp, bottom = 14.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                // The status line reads as one sentence: state, then where traffic goes.
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    modifier = Modifier.weight(1f).semantics(mergeDescendants = true) {
                        liveRegion = LiveRegionMode.Polite
                        heading()
                        contentDescription = listOfNotNull(title, error ?: using).joinToString(". ")
                    },
                ) {
                    StatusDot(
                        color = when {
                            direct -> c.warn
                            running -> c.good
                            else -> c.fg.copy(alpha = 0.25f)
                        },
                        pulse = running && !direct,
                    )
                    Text(
                        title,
                        style = MaterialTheme.typography.headlineSmall.copy(fontSize = 22.sp, lineHeight = 28.sp),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Spacer(Modifier.width(8.dp))
                val haptic = rememberHaptic()
                val toggle = { haptic(); onToggle() }
                if (running) {
                    GhostButton(stringResource(R.string.home_turn_off), toggle, enabled = status != null, busy = busy, icon = R.drawable.lc_power)
                } else {
                    PrimaryButton(stringResource(R.string.home_turn_on), toggle, enabled = status != null, busy = busy, icon = R.drawable.lc_power)
                }
            }
            // A failed start says so here, in place of where traffic goes.
            if (error != null) {
                Text(stringResource(R.string.start_failed, error), style = MaterialTheme.typography.bodySmall, color = c.bad, maxLines = 2, overflow = TextOverflow.Ellipsis)
            } else if (using != null) {
                Text(using, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            Spacer(Modifier.height(12.dp))
            Speeds(running, traffic)
            Spacer(Modifier.height(8.dp))
            Sparkline(if (running) traffic?.history.orEmpty() else emptyList(), Modifier.fillMaxWidth().height(36.dp))
        }
    }
}

/** ↑ and ↓ speed in tabular figures on one line, the session's total on the right. */
@Composable
private fun Speeds(running: Boolean, t: Traffic?) {
    val c = linkerColors
    val on = running && t != null
    val number = MaterialTheme.typography.titleMedium.merge(Numeric).copy(fontSize = 17.sp, fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace)
    val up = stringResource(R.string.upload)
    val down = stringResource(R.string.download)
    Row(
        verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier.semantics(mergeDescendants = true) {
            contentDescription = "$up ${if (on) rate(t!!.upBps) else "—"}, $down ${if (on) rate(t!!.downBps) else "—"}"
        },
    ) {
        Icon(painterResource(R.drawable.lc_arrow_up), contentDescription = null, tint = c.muted, modifier = Modifier.size(14.dp))
        Text(if (on) rate(t!!.upBps) else "—", style = number, maxLines = 1, modifier = Modifier.padding(start = 2.dp).widthIn(min = 92.dp))
        Spacer(Modifier.width(10.dp))
        Icon(painterResource(R.drawable.lc_arrow_down), contentDescription = null, tint = c.muted, modifier = Modifier.size(14.dp))
        Text(if (on) rate(t!!.downBps) else "—", style = number, maxLines = 1, modifier = Modifier.padding(start = 2.dp))
        Spacer(Modifier.weight(1f))
        if (t != null && t.upTotal + t.downTotal > 0) {
            Text(bytes(t.upTotal + t.downTotal), style = MaterialTheme.typography.labelSmall.merge(Numeric), color = c.muted, maxLines = 1)
        }
    }
}

/** The last minute of traffic, as the desktop's Spark: download filled, upload dashed; flat and dashed when off. */
@Composable
private fun Sparkline(history: List<Pair<Long, Long>>, modifier: Modifier) {
    val c = linkerColors
    Canvas(modifier.clearAndSetSemantics {}) {
        val n = 60
        val pts = List(n) { i -> history.getOrNull(history.size - n + i) ?: (0L to 0L) }
        val max = maxOf(1024L, pts.maxOf { maxOf(it.first, it.second) }).toFloat()
        val w = size.width
        val h = size.height
        fun x(i: Int) = i / (n - 1f) * w
        fun y(v: Long) = h - v / max * (h - 2f) - 1f
        if (history.isEmpty()) {
            drawLine(c.line, Offset(0f, h - 1f), Offset(w, h - 1f), 1.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(6f, 6f)))
            return@Canvas
        }
        val down = Path().apply { pts.forEachIndexed { i, p -> if (i == 0) moveTo(x(i), y(p.second)) else lineTo(x(i), y(p.second)) } }
        val fill = Path().apply { addPath(down); lineTo(w, h); lineTo(0f, h); close() }
        drawPath(fill, Brush.verticalGradient(listOf(c.accent.copy(alpha = 0.28f), c.accent.copy(alpha = 0f))))
        drawPath(down, c.accent, style = Stroke(1.5.dp.toPx()))
        val up = Path().apply { pts.forEachIndexed { i, p -> if (i == 0) moveTo(x(i), y(p.first)) else lineTo(x(i), y(p.first)) } }
        drawPath(up, c.accent2, style = Stroke(1.2.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(3.dp.toPx(), 3.dp.toPx()))))
    }
}

/** The line (the desktop's Line card): flag, place, the line's name; bars and latency. Change opens Lines. */
@Composable
private fun LineCard(status: Status?, delays: Map<String, Delay>, regions: Map<String, Exit>, onChangeLine: () -> Unit) {
    val c = linkerColors
    val lang = remember { linkerLang() }
    val group = status?.mainGroup
    val exit = status?.exitNode
    val auto = group != null && group.selected == status.autoMember
    LinkerCard(Modifier.fillMaxWidth(), onClick = if (group != null) onChangeLine else null) {
        Column(Modifier.padding(start = 16.dp, end = 6.dp, top = 2.dp, bottom = 12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(stringResource(R.string.home_line), style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.weight(1f))
                if (group != null) LinkButton(stringResource(R.string.home_change), onChangeLine, chevron = true)
            }
            if (exit == null || exit == "DIRECT") {
                Text(stringResource(R.string.home_no_line), style = MaterialTheme.typography.titleMedium)
                Text(stringResource(R.string.home_no_line_hint), style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2)
            } else {
                val p = placeOf(exit, lang, regions[exit]?.country, regions[exit]?.city)
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp), modifier = Modifier.padding(end = 10.dp)) {
                    Flag(p.flag.ifEmpty { "🌐" }, 26.sp)
                    Column(Modifier.weight(1f)) {
                        Text(
                            if (auto) stringResource(R.string.home_auto) else p.place.ifEmpty { status.label(exit) },
                            style = MaterialTheme.typography.titleMedium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        // Two lines keep the card compact; a longer name loses its
                        // middle, not the end that tells similar lines apart.
                        MiddleCutText(status.nicknames[exit] ?: p.label, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2)
                        DelayCause(delays[exit])
                    }
                    // The bars carry the quality colour; the number stays neutral.
                    SignalBars(delays[exit])
                    DelayText(delays[exit], colored = false)
                }
            }
        }
    }
}

/** How Linker works (the desktop's mode card): Rule, Global, Direct, and what the choice means. */
@Composable
private fun ModeCard(mode: String, enabled: Boolean, onMode: (String) -> Unit) {
    val c = linkerColors
    val modes = listOf(
        "rule" to stringResource(R.string.mode_rule),
        "global" to stringResource(R.string.mode_global),
        "direct" to stringResource(R.string.mode_direct),
    )
    LinkerCard(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(stringResource(R.string.home_how), style = MaterialTheme.typography.bodySmall, color = c.muted)
            Segmented(modes, mode, onMode, enabled = enabled)
            Text(
                stringResource(
                    when (mode) {
                        "global" -> R.string.mode_global_body
                        "direct" -> R.string.mode_direct_body
                        else -> R.string.mode_rule_body
                    },
                ),
                style = MaterialTheme.typography.bodySmall,
                color = c.muted,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

/**
 * The fastest lines right now, as many rows as fit (the desktop's Fastest
 * card). Display only: the card and All open Lines, so a stray tap here
 * cannot change the line. Hidden until a line has been tested.
 */
@Composable
private fun FastestCard(
    status: Status?,
    delays: Map<String, Delay>,
    regions: Map<String, Exit>,
    testing: Boolean,
    onOpen: () -> Unit,
    onTest: () -> Unit,
    modifier: Modifier,
) {
    val c = linkerColors
    val lang = remember { linkerLang() }
    val group = status?.mainGroup ?: return
    val groups = status.groups.map { it.name }.toSet()
    val fastest = group.members
        .filter { it !in groups && it != "DIRECT" && it != "REJECT" }
        .filter { delays[it]?.ms != null && delays[it]?.error == null }
        .sortedBy { delays[it]?.ms }
        .take(10)
    val current = status.exitNode
    LinkerCard(modifier.fillMaxWidth(), onClick = onOpen) {
        Column(Modifier.padding(start = 16.dp, end = 6.dp, top = 2.dp, bottom = 8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(stringResource(R.string.home_fastest), style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.weight(1f))
                LinkButton(stringResource(R.string.all), onOpen, chevron = true)
            }
            if (fastest.isEmpty()) {
                // Nothing measured yet (or every test failed): say how to
                // get the list, with the test right here.
                // Centred in the room the card has, as the desktop's Empty.
                // Where the room is short (a narrow phone, a two-line name in
                // the line card above), the icon gives way so the test
                // button still shows.
                androidx.compose.foundation.layout.BoxWithConstraints(Modifier.fillMaxSize().padding(end = 10.dp, bottom = 8.dp)) {
                    val roomy = maxHeight >= 140.dp
                    Column(
                        Modifier.fillMaxSize(),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(10.dp, Alignment.CenterVertically),
                    ) {
                        if (roomy) Icon(painterResource(R.drawable.lc_gauge), contentDescription = null, tint = c.muted, modifier = Modifier.size(28.dp))
                        Text(stringResource(R.string.home_fastest_empty), style = MaterialTheme.typography.bodySmall, color = c.muted, textAlign = TextAlign.Center)
                        GhostButton(stringResource(R.string.lines_test), onTest, busy = testing, icon = R.drawable.lc_gauge)
                    }
                }
                return@Column
            }
            FitRows(Modifier.padding(end = 10.dp)) {
                for (m in fastest) {
                    val p = placeOf(m, lang, regions[m]?.country, regions[m]?.city)
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 40.dp)
                            .background(if (m == current) c.soft.copy(alpha = 0.2f) else androidx.compose.ui.graphics.Color.Transparent, RoundedCornerShape(8.dp))
                            .padding(horizontal = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Flag(p.flag.ifEmpty { "🌐" }, 18.sp)
                        MiddleCutText(status.nicknames[m] ?: p.label, MaterialTheme.typography.bodyMedium, c.fg, maxLines = 1, modifier = Modifier.weight(1f))
                        Text(p.place, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1)
                        Text(
                            stringResource(R.string.latency_ms, delays[m]?.ms.toString()),
                            style = MaterialTheme.typography.bodySmall.merge(Numeric).copy(fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace),
                            color = c.muted,
                            textAlign = TextAlign.End,
                            modifier = Modifier.widthIn(min = 56.dp),
                        )
                    }
                }
            }
        }
    }
}

/** Places its rows top to bottom while they fit the height it is given (the desktop's useFit); the rest are left out. */
@Composable
private fun FitRows(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    Layout(content, modifier) { measurables, constraints ->
        val loose = constraints.copy(minHeight = 0)
        val placeables = mutableListOf<androidx.compose.ui.layout.Placeable>()
        var height = 0
        for (m in measurables) {
            val p = m.measure(loose.copy(maxHeight = androidx.compose.ui.unit.Constraints.Infinity))
            if (constraints.hasBoundedHeight && height + p.height > constraints.maxHeight) break
            placeables += p
            height += p.height
        }
        layout(constraints.maxWidth, height) {
            var y = 0
            for (p in placeables) {
                p.place(0, y)
                y += p.height
            }
        }
    }
}

/** Bytes per second as people read it: 820 B/s, 12.3 KB/s, 1.4 MB/s. */
fun rate(bps: Long): String = when {
    bps < 1000 -> "$bps B/s"
    bps < 1_000_000 -> "%.1f KB/s".format(bps / 1000.0)
    else -> "%.1f MB/s".format(bps / 1_000_000.0)
}
