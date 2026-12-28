package dev.linker.android.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.linker.android.AppLabels
import dev.linker.android.AppState
import dev.linker.android.Bytes
import dev.linker.android.R
import dev.linker.android.SeriesItem
import dev.linker.android.Usage
import dev.linker.android.UsageSeries
import dev.linker.android.bucketLabel
import dev.linker.android.linkerLang
import dev.linker.android.placeOf
import kotlinx.coroutines.delay
import java.time.LocalDate

/**
 * Data usage, as the desktop's page (web/src/pages/Stats.tsx) on a phone:
 * the range, three totals (the range, today or yesterday, this month), a
 * chart per hour or day, the apps or lines largest first (a tap shows one
 * in the chart), and the months. Settings → Advanced opens it. Devices are
 * left out: a phone shares no connection over the LAN.
 */
@Composable
fun UsageScreen(state: AppState, labels: AppLabels, onBack: () -> Unit) {
    val c = linkerColors
    var range by rememberSaveable { mutableStateOf("7d") }
    var by by rememberSaveable { mutableStateOf("app") }
    var picked by rememberSaveable(range, by) { mutableStateOf<String?>(null) }
    var usage by remember { mutableStateOf<Usage?>(null) }
    var series by remember { mutableStateOf<UsageSeries?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    var attempt by remember { mutableIntStateOf(0) }
    var refreshing by remember { mutableStateOf(false) }

    // Read now, then every 30 s while the page shows (the desktop polls the same).
    LaunchedEffect(range, by, attempt) {
        while (true) {
            state.usage().onSuccess { usage = it; failed = null }.onFailure { failed = it.message ?: it.toString() }
            state.usageSeries(by, range).onSuccess { series = it }
            refreshing = false
            delay(30_000)
        }
    }

    Refreshable(refreshing, { refreshing = true; attempt++ }) {
        LazyColumn(contentPadding = PaddingValues(bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            item {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    PageHeader(stringResource(R.string.stats_title), onBack = onBack)
                    Segmented(
                        listOf(
                            "today" to stringResource(R.string.stats_today),
                            "7d" to pluralStringResource(R.plurals.stats_days, 7, 7),
                            "30d" to pluralStringResource(R.plurals.stats_days, 30, 30),
                        ),
                        range,
                        { range = it },
                        Modifier.padding(horizontal = PageGutter),
                    )
                }
            }
            val u = usage
            when {
                u == null && failed == null -> item {
                    Text(stringResource(R.string.page_loading), style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(horizontal = PageGutter + 4.dp))
                }
                u == null -> item {
                    LinkerCard(Modifier.fillMaxWidth().padding(horizontal = PageGutter)) {
                        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            Text(stringResource(R.string.page_load_failed, failed.orEmpty()), style = MaterialTheme.typography.bodyMedium)
                            GhostButton(stringResource(R.string.page_retry), { attempt++ })
                        }
                    }
                }
                u.months.isEmpty() -> item {
                    EmptyState(
                        R.drawable.lc_bar_chart,
                        stringResource(R.string.stats_empty),
                        Modifier.padding(horizontal = PageGutter),
                        body = stringResource(R.string.stats_empty_hint),
                    )
                }
                else -> {
                    item { Tiles(u, range) }
                    item {
                        Segmented(
                            listOf("app" to stringResource(R.string.stats_by_app), "line" to stringResource(R.string.stats_by_line)),
                            by,
                            { by = it },
                            Modifier.padding(horizontal = PageGutter),
                        )
                    }
                    val s = series?.takeIf { it.by == by && it.range == range }
                    if (s == null) {
                        item {
                            Text(stringResource(R.string.page_loading), style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(horizontal = PageGutter + 4.dp))
                        }
                    } else if (s.items.isEmpty()) {
                        item { EmptyState(R.drawable.lc_bar_chart, stringResource(R.string.stats_none), Modifier.padding(horizontal = PageGutter)) }
                    } else {
                        val item = s.items.firstOrNull { it.name == picked }
                        item {
                            Chart(
                                title = item?.let { nameOf(it, by, labels) } ?: stringResource(R.string.stats_all),
                                sub = stringResource(if (s.hourly) R.string.stats_per_hour else R.string.stats_per_day),
                                buckets = s.buckets,
                                points = item?.series ?: s.total,
                                onClear = if (item != null) ({ picked = null }) else null,
                            )
                        }
                        item { Ranking(s, by, labels, picked) { picked = if (picked == it) null else it } }
                    }
                    item { Months(u) }
                }
            }
        }
    }
}

/** How the page names an item: an app by its label, a line by its name, the rest as Other. */
@Composable
private fun nameOf(it: SeriesItem, by: String, labels: AppLabels): String = when {
    it.other -> stringResource(R.string.stats_other)
    by == "app" -> labels.label(it.name) ?: it.name
    else -> it.name
}

/** The range's total, today (or yesterday when the range is today) and this month. */
@Composable
private fun Tiles(u: Usage, range: String) {
    val today = LocalDate.now()
    val n = when (range) { "today" -> 1; "7d" -> 7; else -> 30 }
    Row(Modifier.fillMaxWidth().padding(horizontal = PageGutter), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Tile(
            if (range == "today") stringResource(R.string.stats_today) else pluralStringResource(R.plurals.stats_in_range, n, n),
            u.lastDays(n, today), Modifier.weight(1f),
        )
        Tile(
            stringResource(if (range == "today") R.string.stats_yesterday else R.string.stats_today),
            u.day(if (range == "today") today.minusDays(1) else today), Modifier.weight(1f),
        )
        Tile(stringResource(R.string.stats_this_month), u.thisMonth, Modifier.weight(1f))
    }
}

@Composable
private fun Tile(label: String, v: Bytes, modifier: Modifier) {
    val c = linkerColors
    val downUp = stringResource(R.string.stats_down_up)
    LinkerCard(modifier.semantics(mergeDescendants = true) { contentDescription = "$label: ${bytes(v.total)}; $downUp ${bytes(v.down)}, ${bytes(v.up)}" }) {
        Column(Modifier.padding(horizontal = 12.dp, vertical = 12.dp)) {
            Text(label, style = MaterialTheme.typography.labelMedium, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Spacer(Modifier.height(4.dp))
            Text(bytes(v.total), style = MaterialTheme.typography.titleMedium.merge(Numeric).copy(fontFamily = FontFamily.Monospace, fontSize = 17.sp), maxLines = 1)
            Text("↓ ${bytes(v.down)}", style = MaterialTheme.typography.labelSmall.merge(Numeric), color = c.muted, maxLines = 1)
            Text("↑ ${bytes(v.up)}", style = MaterialTheme.typography.labelSmall.merge(Numeric), color = c.muted, maxLines = 1)
        }
    }
}

/** One bar per hour or day: download (accent) under upload (grey), as the desktop's chart. */
@Composable
private fun Chart(title: String, sub: String, buckets: List<String>, points: List<Bytes>, onClear: (() -> Unit)?) {
    val c = linkerColors
    LinkerCard(Modifier.fillMaxWidth().padding(horizontal = PageGutter)) {
        Column(Modifier.padding(start = 16.dp, end = 10.dp, top = 6.dp, bottom = 12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.heightIn(min = 40.dp)) {
                Text(title, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                Text(" · $sub", style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1)
                Spacer(Modifier.weight(1f))
                onClear?.let { LinkButton(stringResource(R.string.stats_show_all), it) }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp), modifier = Modifier.padding(bottom = 8.dp)) {
                Legend(c.accent, stringResource(R.string.download))
                Legend(c.fg.copy(alpha = 0.3f), stringResource(R.string.upload))
            }
            val max = (points.maxOfOrNull { it.total } ?: 0L).coerceAtLeast(1L).toFloat()
            Canvas(Modifier.fillMaxWidth().padding(end = 6.dp).height(130.dp).semantics { contentDescription = "$title, $sub" }) {
                val n = points.size.coerceAtLeast(1)
                val gap = 2.dp.toPx()
                val w = (size.width - gap * (n - 1)) / n
                val r = CornerRadius(minOf(3.dp.toPx(), w / 2))
                points.forEachIndexed { i, p ->
                    val x = i * (w + gap)
                    val dh = p.down / max * size.height
                    val uh = p.up / max * size.height
                    if (dh >= 1f) drawRoundRect(c.accent, Offset(x, size.height - dh), Size(w, dh), if (uh >= 1f) CornerRadius.Zero else r)
                    if (uh >= 1f) drawRoundRect(c.fg.copy(alpha = 0.3f), Offset(x, size.height - dh - uh - (if (dh >= 1f) gap else 0f)), Size(w, uh), r)
                }
            }
            Box(Modifier.fillMaxWidth().padding(end = 6.dp, top = 4.dp).height(1.dp).background(c.line))
            val label = MaterialTheme.typography.labelSmall.merge(Numeric).copy(fontFamily = FontFamily.Monospace)
            Row(Modifier.fillMaxWidth().padding(end = 6.dp, top = 4.dp), horizontalArrangement = Arrangement.SpaceBetween) {
                if (buckets.firstOrNull()?.contains('T') == true) {
                    for (h in listOf("00:00", "06:00", "12:00", "18:00", "23:00")) Text(h, style = label, color = c.muted)
                } else if (buckets.isNotEmpty()) {
                    Text(bucketLabel(buckets.first()), style = label, color = c.muted)
                    Text(bucketLabel(buckets.last()), style = label, color = c.muted)
                }
            }
        }
    }
}

@Composable
private fun Legend(color: Color, label: String) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        Box(Modifier.size(8.dp).background(color, RoundedCornerShape(2.dp)))
        Text(label, style = MaterialTheme.typography.labelMedium, color = linkerColors.muted)
    }
}

/** The apps or lines largest first, Other last: icon or flag, name, share bar, bytes. A tap shows one in the chart. */
@Composable
private fun Ranking(s: UsageSeries, by: String, labels: AppLabels, picked: String?, onPick: (String) -> Unit) {
    val c = linkerColors
    val lang = remember { linkerLang() }
    val all = s.bytes.total.coerceAtLeast(1L).toFloat()
    val top = (s.items.maxOfOrNull { it.bytes.total } ?: 0L).coerceAtLeast(1L).toFloat()
    LinkerCard(Modifier.fillMaxWidth().padding(horizontal = PageGutter)) {
        Column(Modifier.padding(6.dp)) {
            for (it in s.items) {
                val on = it.name == picked
                val name = nameOf(it, by, labels)
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(RoundedCornerShape(10.dp))
                        .background(if (on) c.accent.copy(alpha = 0.12f) else Color.Transparent)
                        .selectable(selected = on, role = Role.Button) { onPick(it.name) }
                        .padding(horizontal = 10.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    when {
                        it.other -> Box(Modifier.size(24.dp))
                        by == "app" -> AppIconImage(it.name, name, labels, 24.dp)
                        else -> Flag(placeOf(it.name, lang).flag.ifEmpty { "🌐" }, 18.sp)
                    }
                    Column(Modifier.weight(1f)) {
                        Text(name, style = MaterialTheme.typography.bodyMedium, color = if (it.other) c.muted else c.fg, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Spacer(Modifier.height(4.dp))
                        // The share of the largest, and its percent of all.
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Box(Modifier.weight(1f).height(4.dp).background(c.fg.copy(alpha = 0.06f), CircleShape)) {
                                Box(
                                    Modifier.fillMaxWidth((it.bytes.total / top).coerceIn(0.01f, 1f)).height(4.dp)
                                        .background(if (it.other) c.fg.copy(alpha = 0.3f) else c.accent, CircleShape),
                                )
                            }
                            val share = it.bytes.total / all * 100
                            Text(if (share < 1) "<1%" else "${share.toInt()}%", style = MaterialTheme.typography.labelSmall.merge(Numeric), color = c.muted, modifier = Modifier.widthIn(min = 32.dp))
                        }
                    }
                    Text(
                        bytes(it.bytes.total),
                        style = MaterialTheme.typography.bodySmall.merge(Numeric).copy(fontFamily = FontFamily.Monospace),
                        modifier = Modifier.widthIn(min = 64.dp),
                        textAlign = androidx.compose.ui.text.style.TextAlign.End,
                    )
                }
            }
        }
    }
}

/** Every month kept, newest first: download, upload, total. */
@Composable
private fun Months(u: Usage) {
    val c = linkerColors
    val mono = MaterialTheme.typography.bodySmall.merge(Numeric).copy(fontFamily = FontFamily.Monospace)
    Column(Modifier.padding(horizontal = PageGutter), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        SectionLabel(stringResource(R.string.stats_per_month), Modifier.padding(start = 4.dp, top = 8.dp))
        LinkerCard(Modifier.fillMaxWidth()) {
            Column {
                Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp)) {
                    for ((label, w) in listOf(R.string.stats_month to 1.2f, R.string.download to 1f, R.string.upload to 1f, R.string.stats_total to 1f)) {
                        Text(
                            stringResource(label), style = MaterialTheme.typography.labelSmall, color = c.muted, maxLines = 1,
                            textAlign = if (label == R.string.stats_month) null else androidx.compose.ui.text.style.TextAlign.End,
                            modifier = Modifier.weight(w),
                        )
                    }
                }
                u.months.asReversed().forEachIndexed { i, m ->
                    RowDivider(0.dp)
                    Row(Modifier.fillMaxWidth().heightIn(min = 40.dp).padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(m.date, style = mono, modifier = Modifier.weight(1.2f))
                        Text(bytes(m.bytes.down), style = mono, color = c.muted, textAlign = androidx.compose.ui.text.style.TextAlign.End, modifier = Modifier.weight(1f))
                        Text(bytes(m.bytes.up), style = mono, color = c.muted, textAlign = androidx.compose.ui.text.style.TextAlign.End, modifier = Modifier.weight(1f))
                        Text(bytes(m.bytes.total), style = mono.copy(fontWeight = FontWeight.Medium), textAlign = androidx.compose.ui.text.style.TextAlign.End, modifier = Modifier.weight(1f))
                    }
                }
            }
        }
    }
}
