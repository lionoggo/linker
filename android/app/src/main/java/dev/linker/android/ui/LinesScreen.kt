package dev.linker.android.ui

import androidx.compose.foundation.clickable
import android.content.Context
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.PlainTooltip
import androidx.compose.material3.TooltipBox
import androidx.compose.material3.TooltipDefaults
import androidx.compose.material3.rememberTooltipState
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.material3.IconButton
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.pluralStringResource
import dev.linker.android.ALL
import dev.linker.android.LineGrouping
import dev.linker.android.LineInfo
import dev.linker.android.MANUAL_SOURCE
import dev.linker.android.UNKNOWN_REGION
import dev.linker.android.activeFilter
import dev.linker.android.arrangeLines
import dev.linker.android.regionChips
import androidx.compose.runtime.snapshotFlow
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.AssistChip
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.linker.android.Delay
import dev.linker.android.Exit
import dev.linker.android.R
import dev.linker.android.Status
import dev.linker.android.countryName
import dev.linker.android.linkerLang
import dev.linker.android.placeOf

/** One line in the list, with what the filters and sections need. */
data class LineRow(
    val name: String,
    val title: String,
    val place: String,
    val flag: String,
    val region: String, // country code, or "?" when unknown
    val regionLabel: String,
    val source: String, // "manual" or "sub:<name>"
    val sourceLabel: String,
    val text: String, // lowercased, for search
) {
    val info get() = LineInfo(name, region, source, text)
}

private const val MANUAL = MANUAL_SOURCE
private const val UNKNOWN = UNKNOWN_REGION

/** The main group's lines (not Auto, built-ins or groups), with their place and source. */
fun lineRows(status: Status, regions: Map<String, Exit>, sources: Map<String, String>, lang: String, manualLabel: String): List<LineRow> {
    val group = status.mainGroup ?: return emptyList()
    val groupNames = status.groups.map { it.name }.toSet()
    return group.members
        .filter { it != status.autoMember && it != "DIRECT" && it != "REJECT" && it !in groupNames }
        .map { m ->
            val exit = regions[m]
            val p = placeOf(m, lang, exit?.country, exit?.city)
            val src = sources[m] ?: "profile"
            val sub = src.removePrefix("subscription:").takeIf { src.startsWith("subscription:") }
            val nick = status.nicknames[m]
            LineRow(
                name = m,
                title = nick ?: p.label,
                place = p.place,
                flag = p.flag,
                region = p.code.ifEmpty { UNKNOWN },
                regionLabel = if (p.code.isNotEmpty()) countryName(p.code, lang) else p.place,
                source = if (sub != null) "sub:$sub" else MANUAL,
                sourceLabel = sub ?: manualLabel,
                text = "$m ${nick ?: ""} ${p.place} ${p.label}".lowercase(),
            )
        }
}

/**
 * A choice the Lines page remembers on this device, under the desktop's
 * localStorage keys (linker.loc.*).
 */
@Composable
private fun rememberLinesPref(key: String, default: String): MutableState<String> {
    val prefs = LocalContext.current.getSharedPreferences("linker", Context.MODE_PRIVATE)
    val state = remember { mutableStateOf(prefs.getString("linker.loc.$key", default) ?: default) }
    LaunchedEffect(state.value) { prefs.edit().putString("linker.loc.$key", state.value).apply() }
    return state
}

/** What the list holds, in order, so the line in use can be found and scrolled to. */
private sealed interface Entry {
    val key: String

    data class Title(val text: String) : Entry {
        override val key get() = "t:$text"
    }

    data class Line(val row: LineRow) : Entry {
        override val key get() = "l:${row.name}"
    }

    /** Two lines side by side in the cards view. */
    data class Cards(val a: LineRow, val b: LineRow?) : Entry {
        override val key get() = "c:${a.name}"
    }
}

/**
 * The main group's lines, as the desktop's Lines page (web/src/pages/
 * Locations.tsx, v0.3.9) and iOS (#92): one row of region chips, search
 * behind an icon, a Filters menu (source, grouping, sort, view), list or
 * cards. The line in use is marked in the list; the locate button scrolls
 * to it, and so does opening the page. Test speed tests the lines shown.
 * Every other policy group follows, under Policy groups.
 */
@Composable
fun LinesScreen(
    status: Status?,
    delays: Map<String, Delay>,
    regions: Map<String, Exit>,
    sources: Map<String, String>,
    testing: Boolean,
    busy: Boolean,
    onSelect: (group: String, member: String) -> Unit,
    onTest: (List<String>) -> Unit,
    onOpenGroup: (String) -> Unit = {},
) {
    val lang = remember { linkerLang() }
    val manual = stringResource(R.string.lines_manual)
    var query by rememberSaveable { mutableStateOf("") }
    var searching by rememberSaveable { mutableStateOf(false) }
    var region by rememberLinesPref("region", ALL)
    var source by rememberLinesPref("source", ALL)
    var grouping by rememberLinesPref("group", LineGrouping.Place.key)
    var sort by rememberLinesPref("sort", "default")
    var view by rememberLinesPref("view", "list")
    var moreRegions by rememberSaveable { mutableStateOf(false) }
    val list = rememberLazyListState()
    var flash by remember { mutableStateOf<String?>(null) }
    var locate by remember { mutableStateOf(false) }
    var opened by rememberSaveable { mutableStateOf(false) }

    val group = status?.mainGroup
    val all = if (status != null) lineRows(status, regions, sources, lang, manual) else emptyList()
    val byInfo = all.associateBy { it.name }
    val bySpeed = sort == "speed"
    val sections = arrangeLines(all, { it.info }, query, region, source, LineGrouping.of(grouping), bySpeed, delays)
    val shown = sections.flatMap { it.lines }
    val regionOn = activeFilter(region, all.map { it.region })
    val sourceOn = activeFilter(source, all.map { it.source })
    val regionCounts = all.groupingBy { it.region }.eachCount()
    val (chips, hidden) = regionChips(regionCounts, regionOn)
    val sourceOptions = all.groupBy { it.source }.entries.map { Triple(it.key, it.value.first().sourceLabel, it.value.size) }

    // What traffic uses now, and how it got there.
    val exit = status?.exitNode?.takeIf { it != "DIRECT" && it != "REJECT" }
    val auto = status?.autoMember
    val direct = group?.selected == "DIRECT"
    val tagFor = @Composable { name: String ->
        when {
            name != exit -> null
            group?.selected == name -> stringResource(R.string.lines_current)
            group?.selected == auto -> stringResource(R.string.lines_auto_using)
            else -> stringResource(R.string.lines_exit_now)
        }
    }

    // The list's rows after the fixed ones at the top.
    val entries = buildList {
        val titled = LineGrouping.of(grouping) != LineGrouping.None && sections.size > 1
        for (s in sections) {
            if (titled) {
                val first = byInfo.getValue(s.lines.first().name)
                add(Entry.Title(if (LineGrouping.of(grouping) == LineGrouping.Place) "${first.flag} ${first.regionLabel} · ${s.lines.size}" else "${first.sourceLabel} · ${s.lines.size}"))
            }
            if (view == "cards") s.lines.chunked(2).forEach { add(Entry.Cards(it[0], it.getOrNull(1))) }
            else s.lines.forEach { add(Entry.Line(it)) }
        }
    }
    val fixed = 1 + (if (direct) 1 else 0) + (if (group != null && auto != null) 1 else 0) + (if (shown.isEmpty() && all.isNotEmpty()) 1 else 0)
    fun indexOfExit(): Int = entries.indexOfFirst {
        (it is Entry.Line && it.row.name == exit) || (it is Entry.Cards && (it.a.name == exit || it.b?.name == exit))
    }

    // Brings a row into view, a third of the way down, unless it is
    // already wholly on screen (so the page does not jump for nothing).
    suspend fun reveal(index: Int, animate: Boolean) {
        snapshotFlow { list.layoutInfo.totalItemsCount }.first { it > index }
        val info = list.layoutInfo
        val item = info.visibleItemsInfo.firstOrNull { it.index == index }
        if (item != null && item.offset >= info.viewportStartOffset && item.offset + item.size <= info.viewportEndOffset) return
        val offset = -(info.viewportEndOffset - info.viewportStartOffset) / 3
        if (animate) list.animateScrollToItem(index, offset) else list.scrollToItem(index, offset)
    }

    // The locate button: scroll to the line in use and light it up, once
    // the list holds it (after clearing the filters that hid it).
    LaunchedEffect(locate, entries.size) {
        if (!locate) return@LaunchedEffect
        val i = indexOfExit()
        if (i >= 0) {
            locate = false
            reveal(fixed + i, animate = true)
            flash = exit
            delay(1500)
            flash = null
        }
    }
    // Opening the page shows the line in use, if the filters show it.
    LaunchedEffect(exit != null && entries.isNotEmpty()) {
        if (!opened && exit != null && entries.isNotEmpty()) {
            opened = true
            val i = indexOfExit()
            if (i >= 0) reveal(fixed + i, animate = false)
        }
    }

    LazyColumn(state = list, contentPadding = PaddingValues(bottom = 24.dp)) {
        item(key = "top") {
            Column(Modifier.padding(horizontal = 20.dp, vertical = 16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text(stringResource(R.string.nav_lines), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)
                        Text(stringResource(R.string.lines_subtitle), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    // Test speed: the lines shown (a count on it when filtered).
                    val testLabel = if (shown.size < all.size) pluralStringResource(R.plurals.loc_test_n, shown.size, shown.size) else stringResource(R.string.lines_test)
                    IconAction(testLabel, enabled = !testing && shown.isNotEmpty(), onClick = { onTest(shown.map { it.name }) }) {
                        if (testing) {
                            CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                        } else {
                            BadgedBox(badge = { if (shown.size < all.size) Badge { Text(shown.size.toString()) } }) {
                                Icon(painterResource(R.drawable.ic_speed), contentDescription = null)
                            }
                        }
                    }
                    if (exit != null) {
                        IconAction(stringResource(R.string.loc_locate_current, status.label(exit)), onClick = {
                            // Clear what hides it, then scroll to it.
                            if (shown.none { it.name == exit }) {
                                query = ""; searching = false; region = ALL; source = ALL
                            }
                            locate = true
                        }) {
                            Icon(painterResource(R.drawable.ic_locate), contentDescription = null)
                        }
                    }
                    SearchButton(stringResource(R.string.lines_search)) { searching = true }
                    FilterMenu(
                        listOfNotNull(
                            if (sourceOptions.size > 1) {
                                MenuSection(
                                    stringResource(R.string.loc_filter_source),
                                    listOf(MenuChoice(stringResource(R.string.all), sourceOn == ALL) { source = ALL }) +
                                        sourceOptions.map { (key, label, n) -> MenuChoice("$label $n", sourceOn == key) { source = key } },
                                )
                            } else {
                                null
                            },
                            MenuSection(
                                stringResource(R.string.loc_group),
                                listOf(
                                    LineGrouping.Place to R.string.loc_by_place,
                                    LineGrouping.Subscription to R.string.loc_by_sub,
                                    LineGrouping.None to R.string.loc_no_group,
                                ).map { (g, label) -> MenuChoice(stringResource(label), LineGrouping.of(grouping) == g) { grouping = g.key } },
                            ),
                            MenuSection(
                                stringResource(R.string.sort),
                                listOf(
                                    MenuChoice(stringResource(R.string.lines_sort_default), !bySpeed) { sort = "default" },
                                    MenuChoice(stringResource(R.string.lines_sort_speed), bySpeed) { sort = "speed" },
                                ),
                            ),
                            MenuSection(
                                stringResource(R.string.loc_view),
                                listOf(
                                    MenuChoice(stringResource(R.string.loc_view_list), view != "cards") { view = "list" },
                                    MenuChoice(stringResource(R.string.loc_view_cards), view == "cards") { view = "cards" },
                                ),
                            ),
                        ),
                        filtered = sourceOn != ALL,
                    )
                }
                if (searching || query.isNotEmpty()) {
                    SearchField(query, { query = it }, stringResource(R.string.lines_search), onClose = { query = ""; searching = false })
                }
                // The whole row for regions; it scrolls, "N more" last.
                if (regionCounts.size > 1) {
                    val names = all.associate { it.region to it.regionLabel }
                    val showing = if (moreRegions) regionCounts.keys.sortedByDescending { regionCounts[it] } else chips
                    LazyRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        item { FilterChip(selected = regionOn == ALL, onClick = { region = ALL }, label = { Text(stringResource(R.string.all)) }) }
                        items(showing, key = { it }) { r ->
                            FilterChip(selected = regionOn == r, onClick = { region = r }, label = { Text("${names[r] ?: r} ${regionCounts[r]}") })
                        }
                        if (hidden > 0 || moreRegions) {
                            item {
                                FilterChip(
                                    selected = false,
                                    onClick = { moreRegions = !moreRegions },
                                    label = { Text(if (moreRegions) stringResource(R.string.loc_fewer) else stringResource(R.string.loc_more_regions, hidden.toString())) },
                                )
                            }
                        }
                    }
                }
            }
        }
        if (direct) {
            item(key = "direct") {
                Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.secondaryContainer), modifier = Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 4.dp)) {
                    Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(stringResource(R.string.loc_direct_now), style = MaterialTheme.typography.titleSmall)
                        Text(stringResource(R.string.loc_direct_now_hint), style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
        }
        if (group != null && auto != null) {
            item(key = "auto") {
                LineItem(
                    flag = "⚡",
                    title = stringResource(R.string.home_auto),
                    // The Auto group's own pick, whether or not it is in use.
                    subtitle = status.groups.firstOrNull { it.name == auto }?.let { it.now ?: it.selected.ifEmpty { null } }
                        ?.let { "${stringResource(R.string.lines_auto_using)} ${status.label(it)}" }
                        ?: stringResource(R.string.lines_auto_body),
                    delay = delays[auto],
                    tag = if (group.selected == auto) stringResource(R.string.lines_current) else null,
                    highlight = false,
                    enabled = !busy,
                    onClick = { onSelect(group.name, auto) },
                )
                HorizontalDivider()
            }
        }
        if (shown.isEmpty() && all.isNotEmpty()) {
            item(key = "none") {
                Column(Modifier.fillMaxWidth().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(stringResource(R.string.lines_no_match))
                    TextButton(onClick = { query = ""; searching = false; region = ALL; source = ALL }) { Text(stringResource(R.string.lines_clear)) }
                }
            }
        }
        items(entries, key = { it.key }) { e ->
            when (e) {
                is Entry.Title -> Text(
                    e.text,
                    style = MaterialTheme.typography.labelLarge,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(start = 20.dp, top = 16.dp, bottom = 4.dp),
                )
                is Entry.Line -> LineItem(
                    flag = e.row.flag,
                    title = e.row.title,
                    subtitle = if (sourceOptions.size > 1) "${e.row.place} · ${e.row.sourceLabel}" else e.row.place,
                    delay = delays[e.row.name],
                    tag = tagFor(e.row.name),
                    highlight = flash == e.row.name,
                    enabled = !busy && group != null,
                    onClick = { group?.let { onSelect(it.name, e.row.name) } },
                )
                is Entry.Cards -> Row(Modifier.padding(horizontal = 16.dp, vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (r in listOfNotNull(e.a, e.b)) {
                        LineCard(
                            r, delays[r.name], tagFor(r.name), highlight = flash == r.name, enabled = !busy && group != null,
                            modifier = Modifier.weight(1f),
                        ) { group?.let { onSelect(it.name, r.name) } }
                    }
                    if (e.b == null) Spacer(Modifier.weight(1f))
                }
            }
        }
        // Advanced: every other policy group, as the desktop's Policies page.
        if (status != null) policyGroupItems(status, onOpenGroup)
    }
}

/** An icon in the title row; a long press shows what it does. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun IconAction(description: String, enabled: Boolean = true, onClick: () -> Unit, icon: @Composable () -> Unit) {
    TooltipBox(
        positionProvider = TooltipDefaults.rememberPlainTooltipPositionProvider(),
        tooltip = { PlainTooltip { Text(description) } },
        state = rememberTooltipState(),
    ) {
        IconButton(onClick = onClick, enabled = enabled, modifier = Modifier.semantics { contentDescription = description }) { icon() }
    }
}

@Composable
private fun LineItem(flag: String, title: String, subtitle: String, delay: Delay?, tag: String?, highlight: Boolean, enabled: Boolean, onClick: () -> Unit) {
    val current = tag != null
    Surface(
        color = when {
            highlight -> MaterialTheme.colorScheme.tertiaryContainer
            current -> MaterialTheme.colorScheme.primaryContainer
            else -> MaterialTheme.colorScheme.surface
        },
        modifier = Modifier.fillMaxWidth().clickable(enabled = enabled, onClick = onClick),
    ) {
        Row(Modifier.padding(horizontal = 20.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(flag, style = MaterialTheme.typography.titleLarge)
            Column(Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(title, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                    if (tag != null) AssistChip(onClick = onClick, label = { Text(tag, style = MaterialTheme.typography.labelSmall) }, modifier = Modifier.padding(0.dp))
                }
                Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            DelayText(delay)
        }
    }
}

/** A line in the cards view: flag and latency, name, place, the current tag. */
@Composable
private fun LineCard(r: LineRow, delay: Delay?, tag: String?, highlight: Boolean, enabled: Boolean, modifier: Modifier, onClick: () -> Unit) {
    Card(
        colors = CardDefaults.cardColors(
            containerColor = when {
                highlight -> MaterialTheme.colorScheme.tertiaryContainer
                tag != null -> MaterialTheme.colorScheme.primaryContainer
                else -> MaterialTheme.colorScheme.surfaceContainer
            },
        ),
        modifier = modifier.clickable(enabled = enabled, onClick = onClick),
    ) {
        Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(r.flag, style = MaterialTheme.typography.titleLarge, modifier = Modifier.weight(1f))
                DelayText(delay)
            }
            Text(r.title, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(r.place, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (tag != null) Tag(tag, MaterialTheme.colorScheme.primary)
        }
    }
}

/** A line's latency at the end of its row, in the desktop's colours. */
@Composable
internal fun DelayText(d: Delay?) {
    val tones = LocalTones.current
    when {
        d == null -> Text(stringResource(R.string.lines_not_tested), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        d.error != null -> Text(stringResource(R.string.quality_down), style = MaterialTheme.typography.bodySmall, color = tones.bad)
        d.ms != null -> Text(
            stringResource(R.string.latency_ms, d.ms.toString()),
            style = MaterialTheme.typography.bodyMedium,
            color = when { d.ms < 200 -> tones.good; d.ms < 500 -> tones.warn; else -> tones.bad },
        )
    }
}
